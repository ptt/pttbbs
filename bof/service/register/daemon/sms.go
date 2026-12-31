// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

// Registering by a mobile phone (SMS), as register_sms.cc did: a code is
// given to the site's SMS service (an HTTP POST), the person types it, and
// the phone is recorded as verified (person.svc VERIFY_SET, method 2).
// One phone verifies one account, ever; a person tries once every
// SMSCooldown, a code is good for SMSCodeTTL. The state of each person is a
// file in db/register.db/sms/, as it must last days. BBS-only.
//
//	SMS_STATUS  person_id          -> state (none, pending or expired), and
//	                                  session, url and expires_at if pending,
//	                                  days and retry_at if expired
//	SMS_SEND    person_id ip phone -> as SMS_STATUS
//	SMS_CHECK   person_id code     -> phone (E.164)
//
// With no_sms (a test site) SMS_SEND asks no SMS service, nor needs one, and
// SMS_STATUS gives the code of such a try. It is never given for one sent.
//
// A right code stays good until it expires: who asks may fail to accept the
// account after it, and has to be able to try again.

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// SMS errors, by their names on the wire.
var (
	ErrBadPhone   = errors.New("bbs_bad_phone")
	ErrPhoneUsed  = errors.New("bbs_phone_used")
	ErrSMSPending = errors.New("bbs_sms_pending")
	ErrSMSFailed  = errors.New("bbs_sms_failed")
	ErrNoSMS      = errors.New("bbs_sms_disabled")
)

const (
	smsCodePrefix = "ptt"
	smsTries      = 10
)

// SMS is what the SMS steps need.
type SMS struct {
	URL        string                                       // where people get their code, with ?id=session ("": it is sent to them)
	Terms      func() bool                                  // the site has terms to agree to; without them there is no SMS
	Dir        string                                       // the state files
	CodeTTL    time.Duration                                // a code is good for
	Cooldown   time.Duration                                // one try per person each
	Insert     func(phone, ip, code string) (string, error) // gives the code to the SMS service; the session
	Used       func(phone string) (bool, error)             // any account verified it
	Record     func(person uint32, phone string) error      // the account verified it
	WrongDelay func()                                       // nil: 5 seconds, to slow guessing
}

type smsState struct {
	Phone   string `json:"phone"`
	Code    string `json:"code"`
	Session string `json:"session"`
	Time    int64  `json:"time"`
	Wrong   int    `json:"wrong"`
	Checked bool   `json:"checked,omitempty"` // Phone is recorded
}

// SMSStatus is where a person is: "none" (may start), "pending" (a code is
// good) or "expired" (may start again at RetryAt).
type SMSStatus struct {
	State     string
	Session   string // pending
	URL       string // pending; "" if the code is sent to the phone
	ExpiresAt int64  // pending
	Days      int64  // expired: since the try
	RetryAt   int64  // expired
	Code      string // pending, with no_sms
}

// ValidatePhone turns a Taiwan mobile number (09 and 8 digits) into
// E.164 without the plus (886...).
func ValidatePhone(p string) (string, bool) {
	if len(p) != 10 || !strings.HasPrefix(p, "09") {
		return "", false
	}
	for _, c := range p {
		if c < '0' || c > '9' {
			return "", false
		}
	}
	return "886" + p[1:], true
}

func newSMSCode() string {
	n, _ := rand.Int(rand.Reader, big.NewInt(100000000))
	return fmt.Sprintf("%s%08d", smsCodePrefix, n.Int64())
}

func (s *Server) smsPath(person uint32) string {
	return filepath.Join(s.SMS.Dir, strconv.FormatUint(uint64(person), 10)+".json")
}

func (s *Server) smsLoad(person uint32) (*smsState, error) {
	b, err := os.ReadFile(s.smsPath(person))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var st smsState
	if json.Unmarshal(b, &st) != nil {
		return nil, nil
	}
	return &st, nil
}

func (s *Server) smsSave(person uint32, st *smsState) error {
	if err := os.MkdirAll(s.SMS.Dir, 0755); err != nil {
		return err
	}
	b, _ := json.Marshal(st)
	tmp := s.smsPath(person) + ".tmp"
	if err := os.WriteFile(tmp, b, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, s.smsPath(person))
}

// smsCurrent is the state of person, nil once its cooldown is over.
func (s *Server) smsCurrent(person uint32) (*smsState, error) {
	st, err := s.smsLoad(person)
	if err != nil || st == nil {
		return nil, err
	}
	if s.Now().Unix()-st.Time > int64(s.SMS.Cooldown/time.Second) {
		return nil, nil
	}
	return st, nil
}

func (s *Server) smsPending(st *smsState) SMSStatus {
	out := SMSStatus{State: "pending", Session: st.Session, ExpiresAt: st.Time + int64(s.SMS.CodeTTL/time.Second)}
	if s.SMS.URL != "" && st.Session != "" {
		out.URL = s.SMS.URL + "?id=" + url.QueryEscape(st.Session)
	}
	return out
}

// SMSStatus takes no lock: a send may hold it for long.
func (s *Server) SMSStatus(person uint32, noSMS bool) (SMSStatus, error) {
	if s.SMS.Insert == nil && !noSMS {
		return SMSStatus{}, ErrNoSMS
	}
	st, err := s.smsCurrent(person)
	if err != nil {
		return SMSStatus{}, err
	}
	if st == nil {
		return SMSStatus{State: "none"}, nil
	}
	if out := s.smsPending(st); st.Wrong < smsTries && s.Now().Unix() <= out.ExpiresAt {
		if noSMS && st.Session == "" {
			out.Code = st.Code
		}
		return out, nil
	}
	return SMSStatus{State: "expired", Days: (s.Now().Unix() - st.Time) / 86400,
		RetryAt: st.Time + int64(s.SMS.Cooldown/time.Second) + 1}, nil
}

// SMSSend starts a try for person with phone.
func (s *Server) SMSSend(person uint32, ip, phone string, noSMS bool) (SMSStatus, error) {
	if s.SMS.Insert == nil && !noSMS {
		return SMSStatus{}, ErrNoSMS
	}
	e164, ok := ValidatePhone(strings.TrimSpace(phone))
	if !ok || person == 0 {
		return SMSStatus{}, ErrBadPhone
	}
	s.smsMu.Lock()
	defer s.smsMu.Unlock()
	if st, err := s.smsCurrent(person); err != nil {
		return SMSStatus{}, err
	} else if st != nil {
		return SMSStatus{}, ErrSMSPending
	}
	if used, err := s.SMS.Used(e164); err != nil {
		return SMSStatus{}, err
	} else if used {
		log.Printf("[register.svc] SMS_SEND #%d %s: used", person, e164)
		return SMSStatus{}, ErrPhoneUsed
	}
	st := &smsState{Phone: e164, Code: newSMSCode(), Time: s.Now().Unix()}
	if !noSMS {
		session, err := s.SMS.Insert(e164, ip, st.Code)
		if err != nil || session == "" {
			log.Printf("[register.svc] SMS_SEND #%d %s: %v", person, e164, err)
			return SMSStatus{}, ErrSMSFailed
		}
		st.Session = session
	}
	if err := s.smsSave(person, st); err != nil {
		return SMSStatus{}, err
	}
	s.mu.Lock()
	s.stats["send_sms"]++
	s.mu.Unlock()
	log.Printf("[register.svc] SMS_SEND #%d %s from %s: session %q", person, e164, ip, st.Session)
	out := s.smsPending(st)
	if noSMS {
		out.Code = st.Code
	}
	return out, nil
}

// SMSCheck checks code for person (with or without the prefix); right, it
// records the phone and returns it.
func (s *Server) SMSCheck(person uint32, code string) (string, error) {
	phone, err := s.smsCheck(person, code)
	// Not under the lock, or guesses would block everyone.
	if errors.Is(err, ErrWrongCode) || errors.Is(err, ErrTooManyTry) {
		if s.SMS.WrongDelay != nil {
			s.SMS.WrongDelay()
		} else {
			time.Sleep(5 * time.Second)
		}
	}
	return phone, err
}

func (s *Server) smsCheck(person uint32, code string) (string, error) {
	s.smsMu.Lock()
	defer s.smsMu.Unlock()
	st, err := s.smsCurrent(person)
	if err != nil {
		return "", err
	}
	if st == nil && s.SMS.Insert == nil {
		return "", ErrNoSMS
	}
	if st == nil || st.Wrong >= smsTries || s.Now().Unix()-st.Time > int64(s.SMS.CodeTTL/time.Second) {
		return "", ErrExpired
	}
	code = strings.ToLower(strings.TrimSpace(code))
	if code != st.Code && smsCodePrefix+code != st.Code {
		st.Wrong++
		// A guess that is not counted must not go on.
		if err := s.smsSave(person, st); err != nil {
			return "", err
		}
		s.mu.Lock()
		s.stats["wrong_code"]++
		s.mu.Unlock()
		log.Printf("[register.svc] SMS_CHECK #%d: wrong code %d", person, st.Wrong)
		if st.Wrong >= smsTries {
			return "", ErrTooManyTry
		}
		return "", ErrWrongCode
	}
	if st.Checked {
		return st.Phone, nil
	}
	if used, err := s.SMS.Used(st.Phone); err != nil {
		return "", err
	} else if used {
		return "", ErrPhoneUsed
	}
	if err := s.SMS.Record(person, st.Phone); err != nil {
		log.Printf("[register.svc] SMS_CHECK #%d %s: record: %v", person, st.Phone, err)
		return "", err
	}
	st.Checked = true
	if err := s.smsSave(person, st); err != nil {
		log.Printf("[register.svc] SMS_CHECK #%d: %v", person, err)
	}
	s.mu.Lock()
	s.stats["checked_sms"]++
	s.mu.Unlock()
	log.Printf("[register.svc] SMS_CHECK #%d %s: verified", person, st.Phone)
	return st.Phone, nil
}
