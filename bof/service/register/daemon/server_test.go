// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
)

type sent struct{ purpose, email, code string }

func testServer() (*Server, *[]sent, *time.Time) {
	var out []sent
	now := time.Unix(2000000000, 0)
	s := NewServer(func(m Mail) error {
		out = append(out, sent{m.Purpose, m.Email, m.Code})
		return nil
	})
	s.Now = func() time.Time { return now }
	return s, &out, &now
}

func TestSendCheck(t *testing.T) {
	s, out, _ := testServer()
	id, err := s.Send("register", 0, "1.2.3.4", "a@example.com")
	if err != nil || len(*out) != 1 {
		t.Fatalf("send %v %v", err, *out)
	}
	code := (*out)[0].code
	if len(code) != 13 || !strings.HasPrefix(code, "v6") {
		t.Fatalf("code %q", code)
	}
	if _, err := s.Check(id, "v6wrong", false); !errors.Is(err, ErrWrongCode) {
		t.Fatalf("wrong: %v", err)
	}
	c, err := s.Check(id, strings.ToUpper(code)+" ", false)
	if err != nil || c.Purpose != "register" || c.Email != "a@example.com" {
		t.Fatalf("check %+v %v", c, err)
	}
	if _, err := s.Check(id, code, false); !errors.Is(err, ErrExpired) {
		t.Fatalf("used twice: %v", err)
	}
	for _, bad := range []string{"x", "", "a@b@c", "a b@c"} {
		if _, err := s.Send("register", 0, "", bad); !errors.Is(err, ErrBadRequest) {
			t.Fatalf("%q: %v", bad, err)
		}
	}
	if _, err := s.Send("nothing", 0, "", "a@example.com"); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("purpose: %v", err)
	}
}

func TestTriesAndExpiry(t *testing.T) {
	s, out, now := testServer()
	id, _ := s.Send("contact", 7, "", "a@example.com")
	for i := 1; i < s.Tries; i++ {
		if _, err := s.Check(id, "nope", false); !errors.Is(err, ErrWrongCode) {
			t.Fatalf("try %d: %v", i, err)
		}
	}
	if _, err := s.Check(id, "nope", false); !errors.Is(err, ErrTooManyTry) {
		t.Fatalf("last try: %v", err)
	}
	if _, err := s.Check(id, (*out)[0].code, false); !errors.Is(err, ErrExpired) {
		t.Fatalf("after too many: %v", err)
	}
	id, _ = s.Send("contact", 7, "", "a@example.com")
	*now = now.Add(s.CodeTTL + time.Second)
	if _, err := s.Check(id, (*out)[1].code, false); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired: %v", err)
	}
}

func TestCheckKeeps(t *testing.T) {
	s, out, now := testServer()
	id, _ := s.Send("register", 0, "", "a@example.com")
	for range 2 { // only the first gives more time
		*now = now.Add(s.CodeTTL - time.Minute)
		if c, err := s.Check(id, (*out)[0].code, true); err != nil || c.Email != "a@example.com" {
			t.Fatalf("keep: %+v %v", c, err)
		}
	}
	if _, err := s.Check(id, (*out)[0].code, false); err != nil {
		t.Fatalf("after keep: %v", err)
	}
	if _, err := s.Check(id, (*out)[0].code, true); !errors.Is(err, ErrExpired) {
		t.Fatalf("used: %v", err)
	}
	id, _ = s.Send("register", 0, "", "b@example.com")
	s.Check(id, (*out)[1].code, true)
	*now = now.Add(s.CodeTTL - time.Minute)
	s.Check(id, (*out)[1].code, true)
	*now = now.Add(2 * time.Minute)
	if _, err := s.Check(id, (*out)[1].code, false); !errors.Is(err, ErrExpired) {
		t.Fatalf("kept for too long: %v", err)
	}
}

func TestLimits(t *testing.T) {
	s, out, now := testServer()
	s.EmailHourly, s.IPHourly, s.Sends = 3, 4, 2
	id, _ := s.Send("register", 0, "ip1", "A@example.com")
	if n, err := s.Resend(id); err != nil || n != 2 || (*out)[1].code != (*out)[0].code {
		t.Fatalf("resend %d %v", n, err)
	}
	if _, err := s.Resend(id); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("sends: %v", err)
	}
	if _, err := s.Send("register", 0, "ip2", "a@example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Send("register", 0, "ip2", "a@EXAMPLE.com"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("email: %v", err)
	}
	for _, e := range []string{"b@x.y", "c@x.y"} {
		if _, err := s.Send("register", 0, "ip1", e); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Send("register", 0, "ip1", "d@x.y"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("ip: %v", err)
	}
	if _, err := s.Send("register", 0, "ip3", "d@x.y"); err != nil {
		t.Fatalf("not counted for d@x.y: %v", err)
	}
	*now = now.Add(time.Hour)
	if _, err := s.Send("register", 0, "ip1", "a@example.com"); err != nil {
		t.Fatalf("an hour later: %v", err)
	}
}

func TestProtocol(t *testing.T) {
	s, out, now := testServer()
	sock := filepath.Join(t.TempDir(), "r.sock")
	if err := s.Listen(sock); err != nil {
		t.Fatal(err)
	}
	go s.Serve()
	defer s.Stop()
	call := func(cmd string, kv ...string) string {
		var m svcmsg.Msg
		for i := 0; i < len(kv); i += 2 {
			m.Add(kv[i], kv[i+1])
		}
		out, err := svcrpc.Call(sock, 5*time.Second, cmd, m)
		if err != nil {
			return "ERR " + err.Error()
		}
		var b strings.Builder
		for _, f := range out {
			fmt.Fprintf(&b, "%s=%s ", f.Key, f.Value)
		}
		return strings.TrimSpace(b.String())
	}
	shown := call("EMAIL_SEND", "purpose", "register", "person_id", "0", "email", "dev@example.com", "no_mail", "1")
	if tkt, code, ok := strings.Cut(strings.TrimPrefix(shown, "ticket="), " code="); !ok || len(*out) != 0 ||
		call("EMAIL_RESEND", "ticket", tkt) != "sends=2" || len(*out) != 0 ||
		call("EMAIL_CHECK", "ticket", tkt, "code", code) != "purpose=register person_id=0 email=dev@example.com" {
		t.Fatalf("no_mail: %q, %d mails", shown, len(*out))
	}
	id, ok := strings.CutPrefix(call("EMAIL_SEND", "purpose", "register", "person_id", "0", "ip", "1.2.3.4", "email", "a@example.com"), "ticket=")
	if !ok || len(id) != 32 {
		t.Fatalf("send %q", id)
	}
	code := (*out)[0].code
	for _, c := range []struct {
		want string
		req  []string
	}{
		{"sends=2", []string{"EMAIL_RESEND", "ticket", id}},
		{"ERR bbs_wrong_code", []string{"EMAIL_CHECK", "ticket", id, "code", "xx"}},
		{"purpose=register person_id=0 email=a@example.com", []string{"EMAIL_CHECK", "ticket", id, "code", code}},
		{"ERR bbs_code_expired", []string{"EMAIL_CHECK", "ticket", id, "code", code}},
		{"contact=1 auto_approve=0", []string{"EMAIL_POLICY", "email", "a@example.com"}},
		{"ERR bad_request", []string{"EMAIL_POLICY", "email", "x"}},
		{"ERR bad_request: person_id", []string{"EMAIL_SEND", "purpose", "register", "email", "a@example.com"}},
		{"ERR bad_request: person_id", []string{"SMS_STATUS", "person_id", "4294967296"}},
		{"ERR bbs_sms_disabled", []string{"SMS_STATUS", "person_id", "1"}},
		{"ERR bad_request", []string{"FORGOT_ID", "email", "a@example.com"}}, // no person.svc
		{"ERR unknown_command", []string{"NOPE"}},
	} {
		if r := call(c.req[0], c.req[1:]...); r != c.want {
			t.Errorf("%q: %q, want %q", c.req, r, c.want)
		}
	}
	if st, err := svcrpc.Status(sock); err != nil || !strings.Contains(st, "\nchecked_register 2\n") {
		t.Errorf("status %q %v", st, err)
	}
	s.Accounts = func(string) ([]Account, error) { return nil, errors.New("dial x: down") }
	s.Delay = func() {}
	if r := call("RECOVER_SEND", "person_name", "abc", "email", "a@example.com"); r != "ERR bbs_register_unavailable" {
		t.Errorf("recover without person.svc: %q", r)
	}
	s.SMS.Insert = func(phone, ip, code string) (string, error) { return "s1", nil }
	s.SMS.Used = func(string) (bool, error) { return false, nil }
	s.SMS.Dir, s.SMS.CodeTTL, s.SMS.Cooldown = t.TempDir(), time.Hour, 100*time.Hour
	if r := call("SMS_SEND", "person_id", "7", "phone", "0912345678"); !strings.HasPrefix(r, "state=pending session=s1 url= expires_at=") {
		t.Errorf("SMS_SEND: %q", r)
	}
	if r := call("SMS_STATUS", "person_id", "7"); !strings.HasPrefix(r, "state=pending session=s1 url= expires_at=") {
		t.Errorf("SMS_STATUS: %q", r)
	}
	*now = now.Add(50 * time.Hour)
	if r := call("SMS_STATUS", "person_id", "7"); !strings.HasPrefix(r, "state=expired days=2 retry_at=") {
		t.Errorf("SMS_STATUS later: %q", r)
	}
	if r := call("SMS_STATUS", "person_id", "8"); r != "state=none" {
		t.Errorf("SMS_STATUS of another: %q", r)
	}
}

func TestMailerSend(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "m.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	got := make(chan string, 1)
	go func() {
		c, _ := l.Accept()
		b, _ := io.ReadAll(c)
		got <- string(b)
		io.WriteString(c, "OK\n")
		c.Close()
	}()
	text := func(purpose string) []byte {
		if purpose != "register" {
			return nil
		}
		return []byte("body\n")
	}
	if err := MailerSVC(text, sock, "PTT")(Mail{Purpose: "register", Email: "a@example.com", Code: "v6abc"}); err != nil {
		t.Fatal(err)
	}
	want := "SEND\nRcpt: a@example.com\nFrom: non-exist\nSubject:  PTT - [ v6abc ]\nLength: 5\n\nbody\n"
	if g := <-got; g != want {
		t.Fatalf("got %q", g)
	}
}

func TestDisposable(t *testing.T) {
	s, out, _ := testServer()
	s.Disposable = func(e string) bool { return strings.HasSuffix(e, "@trash.example") }
	for p := range Purposes {
		if _, err := s.Send(p, 1, "", "a@trash.example"); !errors.Is(err, ErrDisposable) {
			t.Fatalf("%s: %v", p, err)
		}
	}
	if _, err := s.Send("register", 1, "", "a@real.example"); err != nil {
		t.Fatal(err)
	}
	if len(*out) != 1 {
		t.Fatalf("mailed %d", len(*out))
	}
}

func TestSendNotAllowed(t *testing.T) {
	s, out, _ := testServer()
	s.Lists = func(e string) (bool, bool) { return e != "a@blocked.example", false }
	if _, err := s.Send("contact", 1, "", "a@blocked.example"); !errors.Is(err, ErrNotAllowed) {
		t.Fatal(err)
	}
	// The account's own email (confirm, unlock) is not checked.
	if _, err := s.Send("confirm", 1, "", "a@blocked.example"); err != nil {
		t.Fatal(err)
	}
	if c, a := s.Policy("a@blocked.example"); c || a {
		t.Fatal("policy")
	}
	if len(*out) != 1 {
		t.Fatalf("mailed %d", len(*out))
	}
}
