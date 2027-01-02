// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package daemon is register.svc: the steps of registering and getting an
// account back that need a code sent out (email for now), so that every
// client (mbbsd, the web) shares one set of limits.
//
// The commands, by package svcrpc, and their fields. ip may be left out,
// and all those without one share a limit:
//
//	EMAIL_SEND    purpose person_id ip email [no_mail] -> ticket [code]
//	EMAIL_RESEND  ticket                     -> sends
//	EMAIL_CHECK   ticket code [keep]         -> purpose person_id email
//	METHODS                                  -> methods (see methods.go)
//	EMAIL_POLICY  email                      -> contact auto_approve
//	RECOVER_SEND, FORGOT_ID: see recover.go; SMS_*: see sms.go
//
// A ticket holds one code for one email, for CodeTTL; it is dropped once
// checked, or after Tries wrong codes. A check with keep leaves it for one
// more, with a new CodeTTL the first time: a form may follow. Codes live in
// memory only: a restart asks for a new one.
//
// With no_mail (a test site) nothing is mailed, and the reply has the code.
// The recovery of accounts has no such way: it would give away any account.
package daemon

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/service/register/protocol"
)

// SocketPath is where register.svc listens.
func SocketPath(bbsHome string) string {
	return filepath.Join(bbsHome, "run", "register.svc.sock")
}

// Purposes of a code: they differ only in the mail sent.
var Purposes = map[string]bool{
	"register": true, // a new account
	"contact":  true, // changing the contact email
	"verify":   true, // approving an account by its email
	"unlock":   true, // an inactive account, to its contact email
	"confirm":  true, // the contact email now, before a new one (no 2FA)
}

// Errors, by their names on the wire.
var (
	ErrBadRequest  = errors.New("bad_request")
	ErrRateLimited = errors.New("bbs_rate_limited")
	ErrExpired     = errors.New("bbs_code_expired")
	ErrWrongCode   = errors.New("bbs_wrong_code")
	ErrTooManyTry  = errors.New("bbs_too_many_tries")
	ErrMailFailed  = errors.New("bbs_mail_failed")
	ErrDisposable  = errors.New("bbs_email_disposable")
	ErrNoMX        = errors.New("bbs_email_no_mx")
	ErrNotAllowed  = errors.New("bbs_email_not_allowed")
)

// Mail is what is mailed: a code for Purpose, or the names of the accounts
// of Email (purpose "forgot_id").
type Mail struct {
	Purpose, Email, Code, IP string
	Names                    []string
	TTL                      time.Duration // how long Code is still good
}

// Mailer sends m.
type Mailer func(m Mail) error

// Server keeps the tickets and the limits.
type Server struct {
	*svcrpc.Server
	CodeTTL     time.Duration // how long a code is good
	Sends       int           // mails at most for a ticket
	Tries       int           // wrong codes at most for a ticket
	EmailHourly int           // mails an hour to one email (0: no limit)
	IPHourly    int           // mails an hour asked from one IP (0: no limit)
	Methods     []string      // open to accept accounts, see OpenMethods
	Mail        Mailer
	CheckText   func(purpose string) error                     // can the mail for purpose be made (nil: yes)
	Accounts    func(email string) ([]Account, error)          // person.svc
	SMS         SMS                                            // Insert nil: no SMS
	Disposable  func(email string) bool                        // a throwaway email (nil: none)
	MX          func(email string) bool                        // its domain takes mail (nil: not checked)
	Lists       func(email string) (contact, autoApprove bool) // etc/email/ (nil: yes, no)
	Delay       func()                                         // nil: 5 to 10 seconds
	Now         func() time.Time

	mu      sync.Mutex
	smsMu   sync.Mutex // the SMS state files
	tickets map[string]*ticket
	byEmail map[string][]time.Time
	byIP    map[string][]time.Time
	stats   map[string]int
	started time.Time
}

type ticket struct {
	purpose string
	person  uint32
	email   string
	ip      string
	code    string
	expires time.Time
	sends   int
	wrong   int
	kept    bool // checked with keep
	noMail  bool
	fake    bool // recover: no such account and email; never right
}

// NewServer makes a server with the defaults.
func NewServer(mail Mailer) *Server {
	s := &Server{CodeTTL: time.Hour, Sends: 5, Tries: 10, EmailHourly: 6, IPHourly: 30,
		Mail: mail, Now: time.Now, tickets: map[string]*ticket{},
		byEmail: map[string][]time.Time{}, byIP: map[string][]time.Time{},
		stats: map[string]int{}, started: time.Now()}
	s.Server = &svcrpc.Server{Name: "register.svc", MaxRequest: 8 << 10, Handle: s.handle,
		Status: func() (string, svcmsg.Msg) { return s.Metrics(), nil }}
	return s
}

// codeChars leave out o, O, l and I, as random_text_code() did.
const codeChars = "qwertyuipasdfghjkzxcvbnmoQWERTYUPASDFGHJKLZXCVBNM"

// NewCode is "v6" and 11 random letters (13 in all, as before).
func NewCode() string {
	b := make([]byte, 11)
	rand.Read(b)
	for i := range b {
		b[i] = codeChars[int(b[i])%len(codeChars)]
	}
	return "v6" + string(b)
}

func newTicketID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// allow tells whether one more event fits in the last hour of times (as
// max), dropping the older ones; it adds now if so.
func allow(m map[string][]time.Time, key string, max int, now time.Time) bool {
	if max <= 0 || key == "" {
		return true
	}
	ts := m[key]
	i := 0
	for i < len(ts) && now.Sub(ts[i]) >= time.Hour {
		i++
	}
	ts = ts[i:]
	if len(ts) >= max {
		m[key] = ts
		return false
	}
	m[key] = append(ts, now)
	return true
}

func normEmail(e string) string { return strings.ToLower(strings.TrimSpace(e)) }

// rateOK checks and counts one mail to email asked from ip; s.mu is held.
func (s *Server) rateOK(email, ip string, now time.Time) bool {
	e := normEmail(email)
	if !allow(s.byEmail, e, s.EmailHourly, now) {
		return false
	}
	if !allow(s.byIP, ip, s.IPHourly, now) {
		// Give back the one counted for the email.
		if ts := s.byEmail[e]; len(ts) > 0 {
			s.byEmail[e] = ts[:len(ts)-1]
		}
		return false
	}
	return true
}

func validEmail(e string) bool {
	at := strings.LastIndexByte(e, '@')
	return at > 0 && at < len(e)-1 && strings.IndexByte(e, '@') == at &&
		!strings.ContainsAny(e, " \t\r\n") && len(e) < 128
}

// checkText is ErrTemplate if the text for purpose cannot be mailed. It is
// asked before anything else is done, so that nobody waits for a mail, or
// learns of an account by it.
func (s *Server) checkText(purpose string) error {
	if s.CheckText == nil {
		return nil
	}
	err := s.CheckText(purpose)
	if err != nil {
		log.Printf("[register.svc] not mailed: %v", err)
		s.mu.Lock()
		s.stats["bad_template"]++
		s.mu.Unlock()
	}
	return err
}

// CheckTexts logs every text that cannot be mailed, for who started this.
func (s *Server) CheckTexts() {
	if s.CheckText == nil {
		return
	}
	for _, p := range append(slices.Sorted(maps.Keys(Purposes)), "forgot_id") {
		if err := s.CheckText(p); err != nil {
			log.Printf("[register.svc] WARNING: no mails for %s: %v", p, err)
		}
	}
}

// Send makes a ticket for purpose and mails its code to email.
func (s *Server) Send(purpose string, person uint32, ip, email string) (string, error) {
	id, _, err := s.send(purpose, person, ip, email, false)
	return id, err
}

func (s *Server) send(purpose string, person uint32, ip, email string, noMail bool) (id, code string, err error) {
	email = strings.TrimSpace(email)
	if !Purposes[purpose] || !validEmail(email) {
		return "", "", ErrBadRequest
	}
	// No code goes to a throwaway email, nor to a domain taking no mail: a
	// new one is refused, and one an account has counts as none (the
	// client tells).
	if s.Disposable != nil && s.Disposable(email) {
		s.mu.Lock()
		s.stats["disposable"]++
		s.mu.Unlock()
		return "", "", ErrDisposable
	}
	if s.MX != nil && !s.MX(email) {
		s.mu.Lock()
		s.stats["no_mx"]++
		s.mu.Unlock()
		return "", "", ErrNoMX
	}
	// A new email (not the account's own) must be one the site takes.
	if newEmail[purpose] && s.Lists != nil {
		if ok, _ := s.Lists(email); !ok {
			s.mu.Lock()
			s.stats["not_allowed"]++
			s.mu.Unlock()
			return "", "", ErrNotAllowed
		}
	}
	if !noMail {
		if err := s.checkText(purpose); err != nil {
			return "", "", err
		}
	}
	now := s.Now()
	t := &ticket{purpose: purpose, person: person, email: email, ip: ip,
		code: NewCode(), expires: now.Add(s.CodeTTL), sends: 1, noMail: noMail}
	s.mu.Lock()
	s.prune(now)
	if !s.rateOK(email, ip, now) {
		s.stats["rate_limited"]++
		s.mu.Unlock()
		return "", "", ErrRateLimited
	}
	id = newTicketID()
	s.tickets[id] = t
	s.stats["send_"+purpose]++
	s.mu.Unlock()
	if noMail {
		log.Printf("[register.svc] EMAIL_SEND %s %s from %s: not mailed (no_mail)", purpose, email, ip)
		return id, t.code, nil
	}
	if err := s.Mail(Mail{Purpose: purpose, Email: email, Code: t.code, IP: ip, TTL: s.CodeTTL}); err != nil {
		log.Printf("[register.svc] EMAIL_SEND %s #%d %s: %v", purpose, person, email, err)
		s.mu.Lock()
		delete(s.tickets, id)
		s.mu.Unlock()
		return "", "", ErrMailFailed
	}
	log.Printf("[register.svc] EMAIL_SEND %s #%d %s from %s", purpose, person, email, ip)
	return id, t.code, nil
}

// Resend mails the code of ticket id again; it returns how many were sent.
func (s *Server) Resend(id string) (int, error) {
	now := s.Now()
	s.mu.Lock()
	s.prune(now)
	t := s.tickets[id]
	if t != nil && !t.noMail {
		s.mu.Unlock()
		if err := s.checkText(t.purpose); err != nil {
			return 0, err
		}
		s.mu.Lock()
	}
	switch {
	case t == nil:
		s.mu.Unlock()
		return 0, ErrExpired
	case t.sends >= s.Sends || !s.rateOK(t.email, t.ip, now):
		s.stats["rate_limited"]++
		s.mu.Unlock()
		return 0, ErrRateLimited
	}
	t.sends++
	n, m := t.sends, Mail{Purpose: t.purpose, Email: t.email, Code: t.code, IP: t.ip, TTL: t.expires.Sub(now)}
	s.mu.Unlock()
	if t.fake || t.noMail {
		return n, nil
	}
	if err := s.Mail(m); err != nil {
		log.Printf("[register.svc] EMAIL_RESEND %s %s: %v", m.Purpose, m.Email, err)
		return 0, ErrMailFailed
	}
	return n, nil
}

// Checked is what a ticket was for, once its code was right.
type Checked struct {
	Purpose string
	Person  uint32
	Email   string
}

// Check checks code for ticket id (not case sensitive, as before).
func (s *Server) Check(id, code string, keep bool) (*Checked, error) {
	now := s.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune(now)
	t := s.tickets[id]
	if t == nil {
		return nil, ErrExpired
	}
	if t.fake || !strings.EqualFold(strings.TrimSpace(code), t.code) {
		t.wrong++
		s.stats["wrong_code"]++
		if t.wrong >= s.tries(t.purpose) {
			delete(s.tickets, id)
			return nil, ErrTooManyTry
		}
		return nil, ErrWrongCode
	}
	c := &Checked{t.purpose, t.person, t.email}
	if keep {
		if !t.kept {
			t.kept, t.expires = true, now.Add(s.CodeTTL)
		}
		return c, nil
	}
	delete(s.tickets, id)
	s.stats["checked_"+t.purpose]++
	return c, nil
}

// prune drops the tickets expired; s.mu is held.
func (s *Server) prune(now time.Time) {
	for id, t := range s.tickets {
		if now.After(t.expires) {
			delete(s.tickets, id)
		}
	}
}

// Metrics is a few lines for people, in STATUS.
func (s *Server) Metrics() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var b strings.Builder
	fmt.Fprintf(&b, "up %s\ntickets %d\n", time.Since(s.started).Round(time.Second), len(s.tickets))
	for _, k := range []string{"send_register", "send_contact", "send_verify", "send_unlock",
		"send_recover", "send_confirm", "checked_register", "checked_contact", "checked_verify",
		"checked_unlock", "checked_recover", "checked_confirm", "forgot_id", "send_sms", "checked_sms",
		"wrong_code", "rate_limited", "disposable", "no_mx", "not_allowed", "bad_template"} {
		fmt.Fprintf(&b, "%s %d\n", k, s.stats[k])
	}
	return b.String()
}

// refused gives err by its name, or that the service cannot tell now.
func refused(err error) error {
	for _, e := range []error{ErrBadRequest, ErrRateLimited, ErrExpired, ErrWrongCode,
		ErrTooManyTry, ErrMailFailed, ErrTemplate, ErrDisposable, ErrNoMX, ErrNotAllowed, ErrBadPhone, ErrPhoneUsed, ErrSMSPending, ErrSMSFailed, ErrNoSMS} {
		if errors.Is(err, e) {
			return e
		}
	}
	return errors.New("bbs_register_unavailable")
}

func (s *Server) handle(cmd string, r *svcrpc.Request) (svcmsg.Msg, error) {
	m, err := s.do(cmd, r)
	if err != nil && err != r.Err() && err != svcrpc.ErrUnknownCommand {
		err = refused(err)
	}
	return m, err
}

func (s *Server) do(cmd string, r *svcrpc.Request) (m svcmsg.Msg, err error) {
	ip := cmp.Or(r.Text("ip"), "-")
	email := r.Text("email")
	// one is a reply of one text.
	one := func(key, v string, err error) (svcmsg.Msg, error) {
		m.Add(key, v)
		return m, err
	}
	var person uint32
	switch cmd {
	case protocol.CmdEmailSend, protocol.CmdSMSStatus, protocol.CmdSMSSend, protocol.CmdSMSCheck:
		r.Need("person_id")
		person = uint32(r.Uint("person_id", 32))
		if err := r.Err(); err != nil {
			return nil, err
		}
	}
	switch cmd {
	case protocol.CmdMethods:
		return one("methods", strings.Join(s.OpenMethods(r.Bool("no_sms")), ","), nil)
	case protocol.CmdEmailSend:
		noMail := r.Bool("no_mail")
		id, code, err := s.send(r.Text("purpose"), person, ip, email, noMail)
		m.Add("ticket", id)
		if noMail {
			m.Add("code", code)
		}
		return m, err
	case protocol.CmdEmailResend:
		n, err := s.Resend(r.Text("ticket"))
		m.AddInt("sends", int64(n))
		return m, err
	case protocol.CmdEmailCheck:
		c, err := s.Check(r.Text("ticket"), r.Text("code"), r.Bool("keep"))
		if err != nil {
			return nil, err
		}
		m.Add("purpose", c.Purpose)
		m.AddInt("person_id", int64(c.Person))
		m.Add("email", c.Email)
		return m, nil
	case protocol.CmdEmailPolicy:
		if !validEmail(strings.TrimSpace(email)) {
			return nil, ErrBadRequest
		}
		contact, approve := s.Policy(email)
		m.AddBool("contact", contact)
		m.AddBool("auto_approve", approve)
		return m, nil
	case protocol.CmdRecoverSend:
		id, err := s.Recover(ip, r.Text("person_name"), email)
		return one("ticket", id, err)
	case protocol.CmdForgotID:
		return nil, s.ForgotID(ip, email)
	case protocol.CmdSMSStatus:
		st, err := s.SMSStatus(person, r.Bool("no_sms"))
		return smsReply(st), err
	case protocol.CmdSMSSend:
		st, err := s.SMSSend(person, ip, r.Text("phone"), r.Bool("no_sms"))
		return smsReply(st), err
	case protocol.CmdSMSCheck:
		phone, err := s.SMSCheck(person, r.Text("code"))
		return one("phone", phone, err)
	}
	return nil, svcrpc.ErrUnknownCommand
}

func smsReply(st SMSStatus) (m svcmsg.Msg) {
	m.Add("state", st.State)
	switch st.State {
	case "pending":
		m.Add("session", st.Session)
		m.Add("url", st.URL)
		m.AddInt("expires_at", st.ExpiresAt)
		if st.Code != "" {
			m.Add("code", st.Code)
		}
	case "expired":
		m.AddInt("days", st.Days)
		m.AddInt("retry_at", st.RetryAt)
	}
	return m
}

// newEmail are the purposes that mail a new email (not the account's own).
var newEmail = map[string]bool{"register": true, "contact": true, "verify": true}

// Policy tells whether email may be a contact email, and whether it
// approves the account (Lists).
func (s *Server) Policy(email string) (contact, autoApprove bool) {
	if s.Lists == nil {
		return true, false
	}
	return s.Lists(strings.TrimSpace(email))
}
