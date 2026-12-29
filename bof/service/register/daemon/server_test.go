// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"bufio"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
	if _, err := s.Check(id, "v6wrong"); !errors.Is(err, ErrWrongCode) {
		t.Fatalf("wrong: %v", err)
	}
	c, err := s.Check(id, strings.ToUpper(code)+" ")
	if err != nil || c.Purpose != "register" || c.Email != "a@example.com" {
		t.Fatalf("check %+v %v", c, err)
	}
	if _, err := s.Check(id, code); !errors.Is(err, ErrExpired) {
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
		if _, err := s.Check(id, "nope"); !errors.Is(err, ErrWrongCode) {
			t.Fatalf("try %d: %v", i, err)
		}
	}
	if _, err := s.Check(id, "nope"); !errors.Is(err, ErrTooManyTry) {
		t.Fatalf("last try: %v", err)
	}
	if _, err := s.Check(id, (*out)[0].code); !errors.Is(err, ErrExpired) {
		t.Fatalf("after too many: %v", err)
	}
	id, _ = s.Send("contact", 7, "", "a@example.com")
	*now = now.Add(s.CodeTTL + time.Second)
	if _, err := s.Check(id, (*out)[1].code); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired: %v", err)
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
	s, out, _ := testServer()
	sock := filepath.Join(t.TempDir(), "r.sock")
	if err := s.Listen(sock); err != nil {
		t.Fatal(err)
	}
	go s.Serve()
	defer s.Stop()
	call := func(req string) string {
		c, err := net.Dial("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		io.WriteString(c, req)
		b, _ := io.ReadAll(bufio.NewReader(c))
		return string(b)
	}
	r := call("EMAIL_SEND register 0 1.2.3.4 13\na@example.com")
	if !strings.HasPrefix(r, "OK 32\n") {
		t.Fatalf("send %q", r)
	}
	id := r[len("OK 32\n"):]
	if r := call("EMAIL_CHECK " + id + " 2\nxx"); r != "ERR bbs_wrong_code\n" {
		t.Fatalf("wrong %q", r)
	}
	code := (*out)[0].code
	if r := call("EMAIL_CHECK " + id + " 13\n" + code); r != "OK 24\nregister 0 a@example.com" {
		t.Fatalf("check %q", r)
	}
	if r := call("NOPE\n"); r != "ERR bad_request\n" {
		t.Fatalf("bad %q", r)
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
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, "etc", "reg"), 0755)
	os.WriteFile(filepath.Join(home, "etc", "reg", "verification"), []byte("body\n"), 0644)
	if err := MailerSVC(home, sock, "PTT")(Mail{Purpose: "register", Email: "a@example.com", Code: "v6abc"}); err != nil {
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
