// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package rpc

import (
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/service/bof/flow"
)

func start(t testing.TB) (sock string, s *Server) {
	t.Helper()
	sock = filepath.Join(t.TempDir(), "s")
	s = New(&flow.Flows{})
	if err := s.Listen(sock); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { s.Serve(); close(done) }()
	t.Cleanup(func() { s.Stop(); <-done })
	return sock, s
}

func ask(t testing.TB, sock, req string) string {
	t.Helper()
	conn, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	io.WriteString(conn, req)
	conn.(*net.UnixConn).CloseWrite()
	out, _ := io.ReadAll(conn)
	return string(out)
}

// msg makes a message of keys and values.
func msg(head string, kv ...string) string {
	var m svcmsg.Msg
	for i := 0; i < len(kv); i += 2 {
		m.Add(kv[i], kv[i+1])
	}
	return string(svcmsg.Encode(head, m))
}

// with adds a command for a test.
func with(t testing.TB, name string, c command) {
	commands[name] = c
	t.Cleanup(func() { delete(commands, name) })
}

func TestRequests(t *testing.T) {
	sock, _ := start(t)
	var got *request
	with(t, "TEST", func(_ *flow.Flows, r *request) (m svcmsg.Msg, err error) {
		got = r
		switch r.Text("do") {
		case "refuse":
			return nil, &flow.Error{Name: "bbs_not_allowed", Message: "為\n什麼"}
		case "down":
			return nil, fmt.Errorf("bbs_poll_unavailable: dial unix /home/bbs/run")
		case "text":
			return nil, fmt.Errorf("some text")
		case "panic":
			panic("x")
		}
		m.Add("a", "b")
		return m, nil
	})
	invalid, ok := msg("ERR", "error", "invalid_body_field"), msg("OK")
	req := msg("TEST", "user", "abc", "from", "1.2.3.4", "new", "\x00", "choice", "3", "choice", "4")
	if out := ask(t, sock, req+msg("PING")); out != msg("OK", "a", "b")+ok {
		t.Errorf("%q", out)
	}
	if got.Name != "abc" || got.From != "1.2.3.4" || len(got.Texts("choice")) != 2 {
		t.Errorf("%+v", got)
	}
	for req, want := range map[string]string{
		msg("TEST", "user", "a", "do", "refuse") + msg("PING"): msg("ERR", "error", "bbs_not_allowed", "message", "為\n什麼") + ok,
		msg("TEST", "user", "a", "do", "down"):                 msg("ERR", "error", "bbs_poll_unavailable"),
		msg("TEST", "user", "a", "do", "text"):                 msg("ERR", "error", "unknown"),
		msg("TEST", "user", "a", "do", "panic") + msg("PING"):  msg("ERR", "error", "unknown") + ok,
		msg("TEST") + msg("PING"):                              invalid + ok, // by nobody
		msg("NOPE", "user", "a") + msg("PING"):                 "ERR 25\nerror 15\nunknown_command\n" + ok,
		"TEST 3\nabcPING 0\n":                                  invalid + ok,
		"TEST x\nPING 0\n":                                     invalid,
		"TEST 99999999\nPING 0\n":                              invalid,
		msg("CLOSE_POLL", "user", "a", "poll_id", "x"):         msg("ERR", "error", "invalid_body_field", "message", "poll_id"),
		msg("CLOSE_POLL", "user", "a"):                         msg("ERR", "error", "invalid_body_field", "message", "poll_id"),
		msg("BBS_SIGN_PETITION", "user", "a", "post_id", "5"):  msg("ERR", "error", "invalid_body_field", "message", "support"),
		msg("BBS_CREATE_POLL", "user", "a", "private", "yes"):  msg("ERR", "error", "invalid_body_field", "message", "private"),
	} {
		if out := ask(t, sock, req); out != want {
			t.Errorf("%q: %q, want %q", req, out, want)
		}
	}
	if s, err := svcrpc.Status(sock); err != nil || !strings.Contains(s, "TEST ") {
		t.Errorf("%q %v", s, err)
	}
}

func TestStopWaits(t *testing.T) {
	sock, s := start(t)
	in, out := make(chan bool), make(chan string)
	with(t, "TEST", func(*flow.Flows, *request) (svcmsg.Msg, error) {
		in <- true
		time.Sleep(20 * time.Millisecond)
		return nil, nil
	})
	go func() { out <- ask(t, sock, msg("TEST", "user", "a")) }()
	<-in
	s.Stop()
	if got := <-out; got != "OK 0\n" {
		t.Errorf("cut by Stop: %q", got)
	}
}

// What going through a UNIX domain socket costs, connecting each time as
// mbbsd does.
func BenchmarkRequest(b *testing.B) {
	sock, _ := start(b)
	with(b, "TEST", func(*flow.Flows, *request) (svcmsg.Msg, error) { return nil, nil })
	req := msg("TEST", "user", "abc", "from", "1.2.3.4")
	for i := 0; i < b.N; i++ {
		if out := ask(b, sock, req); out != "OK 0\n" {
			b.Fatal(out)
		}
	}
}
