// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func smsServer(t *testing.T) (*Server, map[string]string, map[string]uint32, *time.Time) {
	s, _, now := testServer()
	codes := map[string]string{} // phone -> code given to the SMS service
	used := map[string]uint32{}
	s.SMS = SMS{Dir: t.TempDir(), CodeTTL: 15 * time.Minute, Cooldown: 3 * 24 * time.Hour,
		Insert: func(phone, ip, code string) (string, error) {
			codes[phone] = code
			return "sid-" + phone, nil
		},
		Used:       func(phone string) (bool, error) { return used[phone] != 0, nil },
		Record:     func(p uint32, phone string) error { used[phone] = p; return nil },
		WrongDelay: func() {},
	}
	return s, codes, used, now
}

func TestValidatePhone(t *testing.T) {
	for p, want := range map[string]string{"0912345678": "886912345678", "0812345678": "",
		"091234567": "", "09123456789": "", "09123a5678": ""} {
		got, ok := ValidatePhone(p)
		if got != want || ok != (want != "") {
			t.Errorf("%s: %q %v", p, got, ok)
		}
	}
}

func TestSMS(t *testing.T) {
	s, codes, used, now := smsServer(t)
	if st, _ := s.SMSStatus(7, false); st.State != "none" {
		t.Fatalf("status %+v", st)
	}
	if _, err := s.SMSSend(7, "", "0812345678", false); !errors.Is(err, ErrBadPhone) {
		t.Fatalf("bad phone: %v", err)
	}
	s.SMS.URL = "https://x/sms"
	sent, err := s.SMSSend(7, "1.2.3.4", "0912345678", false)
	if err != nil || sent.State != "pending" || sent.URL != "https://x/sms?id=sid-886912345678" ||
		sent.ExpiresAt != now.Add(15*time.Minute).Unix() {
		t.Fatalf("send %+v %v", sent, err)
	}
	code := codes["886912345678"]
	if !strings.HasPrefix(code, "ptt") || len(code) != 11 {
		t.Fatalf("code %q", code)
	}
	if st, _ := s.SMSStatus(7, false); st != sent {
		t.Fatalf("status %+v", st)
	}
	if _, err := s.SMSSend(7, "", "0912345679", false); !errors.Is(err, ErrSMSPending) {
		t.Fatalf("again: %v", err)
	}
	if _, err := s.SMSCheck(7, "ptt00000000"); !errors.Is(err, ErrWrongCode) {
		t.Fatalf("wrong: %v", err)
	}
	// Without the prefix, as some type it.
	phone, err := s.SMSCheck(7, code[3:])
	if err != nil || phone != "886912345678" || used[phone] != 7 {
		t.Fatalf("check %q %v %v", phone, err, used)
	}
	if again, err := s.SMSCheck(7, code); err != nil || again != phone {
		t.Fatalf("check again %q %v", again, err)
	}
	// One phone, one account.
	if _, err := s.SMSSend(8, "", "0912345678", false); !errors.Is(err, ErrPhoneUsed) {
		t.Fatalf("used: %v", err)
	}
	// Expired: once every cooldown.
	s.SMSSend(8, "", "0911111111", false)
	*now = now.Add(16 * time.Minute)
	if _, err := s.SMSCheck(8, codes["886911111111"]); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired: %v", err)
	}
	if st, _ := s.SMSStatus(8, false); st.State != "expired" || st.RetryAt != now.Add(3*24*time.Hour-16*time.Minute).Unix()+1 {
		t.Fatalf("status %+v", st)
	}
	if _, err := s.SMSSend(8, "", "0911111112", false); !errors.Is(err, ErrSMSPending) {
		t.Fatalf("cooldown: %v", err)
	}
	*now = now.Add(3 * 24 * time.Hour)
	if st, _ := s.SMSStatus(8, false); st.State != "none" {
		t.Fatalf("after cooldown %+v", st)
	}
}

func TestSMSTries(t *testing.T) {
	s, codes, _, _ := smsServer(t)
	s.SMSSend(9, "", "0922222222", false)
	for i := 1; i < smsTries; i++ {
		if _, err := s.SMSCheck(9, "nope"); !errors.Is(err, ErrWrongCode) {
			t.Fatalf("%d: %v", i, err)
		}
	}
	if _, err := s.SMSCheck(9, "nope"); !errors.Is(err, ErrTooManyTry) {
		t.Fatalf("last: %v", err)
	}
	if _, err := s.SMSCheck(9, codes["886922222222"]); !errors.Is(err, ErrExpired) {
		t.Fatalf("after too many: %v", err)
	}
}

func TestSMSInsert(t *testing.T) {
	var form string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		form = r.Host + " " + r.URL.Path + " " + r.PostForm.Encode()
		w.Header().Set("X-Aotp-Session-Id", "abc123")
	}))
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "http://")
	sid, err := SMSInsert(addr, "sms.example", "/sms/insert", "s3")("886912345678", "1.2.3.4", "ptt12345678")
	want := "sms.example /sms/insert code=ptt12345678&ip=1.2.3.4&phone=886912345678&secret=s3"
	if err != nil || sid != "abc123" || form != want {
		t.Fatalf("%q %v %q", sid, err, form)
	}
}

func TestNoSMS(t *testing.T) {
	s, codes, used, _ := smsServer(t)
	s.SMS.URL = "https://x/sms"
	s.SMSSend(7, "", "0912345678", false)
	if st, err := s.SMSStatus(7, true); err != nil || st.State != "pending" || st.Code != "" {
		t.Fatalf("a code sent is given: %+v %v", st, err)
	}
	s.SMS.Insert = nil
	if _, err := s.SMSSend(8, "", "0911111111", false); !errors.Is(err, ErrNoSMS) {
		t.Fatalf("send: %v", err)
	}
	st, err := s.SMSSend(8, "", "0911111111", true)
	if err != nil || st.Code == "" || st.URL != "" || len(codes) != 1 {
		t.Fatalf("no_sms: %+v %v", st, err)
	}
	if again, _ := s.SMSStatus(8, true); again != st {
		t.Fatalf("status %+v", again)
	}
	if phone, err := s.SMSCheck(8, st.Code); err != nil || used[phone] != 8 {
		t.Fatalf("check %q %v", phone, err)
	}
}
