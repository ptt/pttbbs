// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package svcrpc

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bof/lib/svcmsg"
)

func start(t *testing.T, s *Server) string {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "run", "s")
	s.Name = "test.svc"
	if err := s.Listen(sock); err != nil {
		t.Fatal(err)
	}
	done := make(chan bool)
	go func() { s.Serve(); close(done) }()
	t.Cleanup(func() { s.Stop(); <-done })
	return sock
}

func TestCall(t *testing.T) {
	errs := map[string]error{
		"named":  errors.New("couldnt_find_it"),
		"text":   errors.New("open /x: denied"),
		"why":    &Error{"bad", "why: so"},
		"spaces": &Error{Name: "not a name"},
	}
	s := &Server{
		MaxRequest: 1000,
		Status:     func() (string, svcmsg.Msg) { return "more 1\n", svcmsg.Msg{{Key: "json", Value: []byte("[1]")}} },
		Handle: func(cmd string, r *Request) (m svcmsg.Msg, err error) {
			switch cmd {
			case "ERR":
				return nil, errs[r.Text("which")]
			case "READ":
				r.Need("must")
				m.AddInt("int", r.Int("i"))
				m.AddInt("ints", int64(len(r.Ints("is"))))
				m.AddBool("bool", r.Bool("b"))
				m.AddInt("uint", int64(r.Uint("u", 8)))
				m.AddJSON(map[string]int{"a": 1})
				return m, r.Err()
			}
			panic("x")
		},
	}
	sock := start(t, s)
	if err := Ping(sock); err != nil {
		t.Error(err)
	}
	for which, want := range map[string]string{
		"named": "couldnt_find_it", "text": "unknown: open /x: denied", "why": "bad: why: so", "spaces": "unknown",
	} {
		_, err := Call(sock, time.Second, "ERR", svcmsg.Msg{{Key: "which", Value: []byte(which)}})
		var e *Error
		if !errors.As(err, &e) || e.Error() != want {
			t.Errorf("%s: %v", which, err)
		}
	}
	if _, err := Call(sock, time.Second, "PANIC", nil); err == nil || err.Error() != "unknown" {
		t.Error(err)
	}
	var m svcmsg.Msg
	m.Add("must", "")
	m.Add("i", "-3")
	m.Add("is", "1")
	m.Add("is", "2")
	m.Add("b", "1")
	m.Add("u", "255")
	out, err := Call(sock, time.Second, "READ", m)
	var j map[string]int
	if err != nil || out.Int("int") != -3 || out.Int("ints") != 2 || out.Int("bool") != 1 ||
		out.Int("uint") != 255 || out.JSON(&j) != nil || j["a"] != 1 {
		t.Errorf("%q %v", out, err)
	}
	for _, f := range []svcmsg.Field{{Key: "i", Value: []byte("x")}, {Key: "u", Value: []byte("256")},
		{Key: "b", Value: []byte("2")}, {Key: "is", Value: nil}} {
		_, err := Call(sock, time.Second, "READ", svcmsg.Msg{{Key: "must"}, f})
		if err == nil || err.Error() != "bad_request: "+f.Key {
			t.Errorf("%s: %v", f.Key, err)
		}
	}
	if _, err := Call(sock, time.Second, "READ", nil); err == nil || err.Error() != "bad_request: must" {
		t.Error(err)
	}
	if _, err := Call(sock, time.Second, "READ", svcmsg.Msg{{Key: "x", Value: make([]byte, 2000)}}); err == nil {
		t.Error("too large, and taken")
	}
	out, err = Call(sock, time.Second, "STATUS", nil)
	if s := out.Text("text"); err != nil || !strings.Contains(s, "READ ") || !strings.HasSuffix(s, "more 1\n") || out.Text("json") != "[1]" {
		t.Errorf("%q %v", out, err)
	}
	if err := (&Server{Name: "test.svc"}).Listen(sock); err == nil || !strings.Contains(err.Error(), "another test.svc") {
		t.Error(err)
	}
}

func TestMaxConns(t *testing.T) {
	sock := start(t, &Server{MaxConns: 1})
	conn, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	buf := make([]byte, 100)
	c2, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	if n, _ := c2.Read(buf); string(buf[:n]) != "ERR 20\nerror 10\noverloaded\n" {
		t.Errorf("%q", buf[:n])
	}
	conn.Close()
	for i := 0; Ping(sock) != nil; i++ {
		if i > 100 {
			t.Fatal("still overloaded")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestStopBeforeListen(t *testing.T) {
	s := &Server{Name: "test.svc"}
	s.Stop()
	if err := s.Listen(filepath.Join(t.TempDir(), "s")); err != net.ErrClosed {
		t.Error(err)
	}
}

func TestLogUnknown(t *testing.T) {
	var out strings.Builder
	log.SetOutput(&out)
	defer log.SetOutput(os.Stderr)
	sock := filepath.Join(t.TempDir(), "x.sock")
	s := &Server{Name: "x.svc", Handle: func(string, *Request) (svcmsg.Msg, error) { return nil, ErrUnknownCommand }}
	if err := s.Listen(sock); err != nil {
		t.Fatal(err)
	}
	go s.Serve()
	if _, err := Call(sock, time.Second, "old_name", nil); err == nil || err.Error() != "unknown_command" {
		t.Errorf("err = %v", err)
	}
	if c, err := net.Dial("unix", sock); err == nil {
		fmt.Fprintf(c, "{\"password\":\"secret\"}\n")
		io.ReadAll(c)
		c.Close()
	}
	s.Stop()
	if got := out.String(); !strings.Contains(got, `unknown command "old_name"`) || !strings.Contains(got, "not a request") || strings.Contains(got, "secret") {
		t.Errorf("logged %q", got)
	}
}
