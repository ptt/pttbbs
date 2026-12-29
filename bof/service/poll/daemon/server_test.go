// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"bof/service/poll/store"
)

func call(t *testing.T, sock, hdr string, payload string) (string, string) {
	t.Helper()
	c, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	io.WriteString(c, hdr)
	io.WriteString(c, payload)
	r := bufio.NewReader(c)
	line, _ := r.ReadString('\n')
	f := strings.Fields(line)
	if len(f) == 2 && f[0] == "OK" {
		n, _ := strconv.Atoi(f[1])
		buf := make([]byte, n)
		io.ReadFull(r, buf)
		return "OK", string(buf)
	}
	return strings.TrimSpace(line), ""
}

func start(t *testing.T) (string, *Server) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "poll.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(st)
	clock := time.Unix(1000, 0)
	srv.Now = func() time.Time { return clock }
	sock := filepath.Join(dir, "poll.sock")
	if err := srv.Listen(sock); err != nil {
		t.Fatal(err)
	}
	go srv.Serve()
	t.Cleanup(func() { srv.Stop(); st.Close() })
	return sock, srv
}

func withLen(hdr, payload string) string {
	return fmt.Sprintf("%s %d\n", hdr, len(payload))
}

func TestProtocol(t *testing.T) {
	sock, srv := start(t)
	body := "第一行\n第二行\n"
	pl := "board Test\ntitle 投票\ttest\nclose_at 5000\nmax_choices 2\nlog 1 0 0 1\n" +
		"option 甲\noption 乙\noption 丙\n" + fmt.Sprintf("body %d\n", len(body)) + body
	st, id := call(t, sock, withLen("CREATE_POLL 3 77", pl), pl)
	if st != "OK" || id != "1" {
		t.Fatalf("CREATE_POLL = %s %q", st, id)
	}
	if st, _ := call(t, sock, "SET_POLL_POST 1 123\n", ""); st != "OK" {
		t.Fatalf("SET_POLL_POST = %s", st)
	}
	_, out := call(t, sock, "GET_POLLS 3 9\n", "")
	if out != "1\t5000\t2\t-\t123\t投票 test\n" {
		t.Errorf("GET_POLLS = %q", out)
	}
	if _, out := call(t, sock, "HAS_UNVOTED 3 9\n", ""); out != "1" {
		t.Errorf("HAS_UNVOTED = %q", out)
	}
	_, out = call(t, sock, "GET_POLL 1 9\n", "")
	if !strings.Contains(out, "option 2\t乙\n") || !strings.HasSuffix(out, fmt.Sprintf("body %d\n%s", len(body), body)) ||
		!strings.HasPrefix(out, "poll 3 77 open 0 1000 0 Test\n") || !strings.Contains(out, "log 1 0 0 1\n") {
		t.Errorf("GET_POLL = %q", out)
	}

	comment := "建議\n"
	vote := "choice 1\nchoice 3\nip 1.2.3.4\n" + fmt.Sprintf("comment %d\n", len(comment)) + comment
	if st, _ := call(t, sock, withLen("CREATE_POLL_VOTE 1 9", vote), vote); st != "OK" {
		t.Fatalf("CREATE_POLL_VOTE = %s", st)
	}
	if st, _ := call(t, sock, withLen("CREATE_POLL_VOTE 1 9", vote), vote); st != "ERR already_voted" {
		t.Errorf("second vote = %s", st)
	}
	bad := "choice 4\n"
	if st, _ := call(t, sock, withLen("CREATE_POLL_VOTE 1 10", bad), bad); st != "ERR bbs_poll_bad_choice" {
		t.Errorf("bad choice = %s", st)
	}
	if _, out := call(t, sock, "HAS_UNVOTED 3 9\n", ""); out != "0" {
		t.Errorf("HAS_UNVOTED after vote = %q", out)
	}
	if st, _ := call(t, sock, "SKIP_POLL 1 10\n", ""); st != "OK" {
		t.Errorf("SKIP_POLL = %s", st)
	}
	if _, out := call(t, sock, "GET_POLLS 3 10\n", ""); !strings.Contains(out, "\ts\t") {
		t.Errorf("GET_POLLS skipped = %q", out)
	}

	if st, _ := call(t, sock, "CLOSE_POLL 1\n", ""); st != "OK" {
		t.Fatalf("CLOSE_POLL = %s", st)
	}
	if st, _ := call(t, sock, "CLOSE_POLL 1\n", ""); st != "ERR poll_closed" {
		t.Errorf("CLOSE_POLL again = %s", st)
	}
	if st, _ := call(t, sock, "GET_POLL 2 0\n", ""); st != "ERR couldnt_find_poll" {
		t.Errorf("GET_POLL missing = %s", st)
	}
	_, out = call(t, sock, "GET_POLL_RESULTS 1\n", "")
	for _, want := range []string{"option 1\t1\t甲\n", "option 2\t0\t乙\n", "voters 1\n",
		"voter 9\t0\t\t1,3\n", fmt.Sprintf("comment 9 %d\n%s", len(comment), comment)} {
		if !strings.Contains(out, want) {
			t.Errorf("GET_POLL_RESULTS lacks %q in %q", want, out)
		}
	}
	if _, out := call(t, sock, "LIST_DUE_REPORTS\n", ""); out != "1\n" {
		t.Errorf("LIST_DUE_REPORTS = %q", out)
	}
	if st, _ := call(t, sock, "ACK_POLL_REPORT 1 456\n", ""); st != "OK" {
		t.Errorf("ACK_POLL_REPORT = %s", st)
	}
	if _, out := call(t, sock, "LIST_DUE_REPORTS\n", ""); out != "" {
		t.Errorf("LIST_DUE_REPORTS after ack = %q", out)
	}
	pl2 := "title t2\nclose_at 5000\nmax_choices 1\noption a\n"
	if st, _ := call(t, sock, withLen("CREATE_POLL 3 77", pl2), pl2); st != "OK" {
		t.Fatalf("CREATE_POLL = %s", st)
	}
	line1 := "1\t3\tTest\tclosed\t-\t1000\t5000\t1000\t1\t123\t投票 test\n"
	line2 := "2\t3\t-\topen\t-\t1000\t5000\t0\t0\t0\tt2\n"
	if _, out := call(t, sock, "LIST_POLLS open\n", ""); out != line2 {
		t.Errorf("LIST_POLLS open = %q", out)
	}
	if _, out := call(t, sock, "LIST_POLLS all\n", ""); out != line1+line2 {
		t.Errorf("LIST_POLLS all = %q", out)
	}
	if st, _ := call(t, sock, "LIST_POLLS\n", ""); st != "ERR bad_request" {
		t.Errorf("LIST_POLLS without mode = %s", st)
	}
	if _, out := call(t, sock, "REMOVE_COMMUNITY_POLLS 3\n", ""); out != "1" {
		t.Errorf("REMOVE_COMMUNITY_POLLS = %q", out)
	}
	if _, out := call(t, sock, "GET_POLLS 3 0\n", ""); out != "" {
		t.Errorf("GET_POLLS after REMOVE_COMMUNITY_POLLS = %q", out)
	}
	if st, _ := call(t, sock, "BACKUP b1\n", ""); st != "ERR bad_request" {
		t.Errorf("BACKUP without BackupDir = %s", st)
	}
	srv.BackupDir = filepath.Join(t.TempDir(), "backup")
	if st, out := call(t, sock, "BACKUP b1\n", ""); st != "OK" || out != filepath.Join(srv.BackupDir, "b1") {
		t.Errorf("BACKUP = %s %q", st, out)
	} else if _, err := os.Stat(filepath.Join(out, store.FileName)); err != nil {
		t.Error(err)
	}
	for _, name := range []string{"b1", "..", "latest", "a/b"} {
		if st, _ := call(t, sock, "BACKUP "+name+"\n", ""); st == "OK" {
			t.Errorf("BACKUP %s = %s", name, st)
		}
	}
	if st, _ := call(t, sock, "NOPE\n", ""); st != "ERR unknown_command" {
		t.Errorf("unknown = %s", st)
	}
}

func TestCloseDue(t *testing.T) {
	sock, srv := start(t)
	pl := "title t\nclose_at 1001\nmax_choices 1\noption a\n"
	if st, _ := call(t, sock, withLen("CREATE_POLL 3 1", pl), pl); st != "OK" {
		t.Fatal(st)
	}
	srv.Now = func() time.Time { return time.Unix(1001, 0) }
	if _, out := call(t, sock, "GET_POLLS 3 0\n", ""); out != "" {
		t.Errorf("GET_POLLS at close_at = %q", out)
	}
	go srv.CloseDue()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, out := call(t, sock, "LIST_DUE_REPORTS\n", ""); out == "1\n" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error("the poll was not closed")
}

// A poll opened while CloseDue sleeps wakes it, and is closed on time.
func TestCloseDueWakes(t *testing.T) {
	sock, srv := start(t)
	var mu sync.Mutex
	clock := int64(1000)
	srv.Now = func() time.Time { mu.Lock(); defer mu.Unlock(); return time.Unix(clock, 0) }
	go srv.CloseDue()
	time.Sleep(50 * time.Millisecond) // asleep: no polls
	pl := "title t\nclose_at 1001\nmax_choices 1\noption a\n"
	if st, _ := call(t, sock, withLen("CREATE_POLL 3 1", pl), pl); st != "OK" {
		t.Fatal(st)
	}
	mu.Lock()
	clock = 1001
	mu.Unlock()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, out := call(t, sock, "LIST_DUE_REPORTS\n", ""); out == "1\n" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error("the poll was not closed")
}

// Closing a poll runs the report command.
func TestReportRuns(t *testing.T) {
	sock, srv := start(t)
	dir := t.TempDir()
	mark := filepath.Join(dir, "ran")
	script := filepath.Join(dir, "pollreport")
	if err := os.WriteFile(script, []byte("#!/bin/sh\npwd > "+mark+"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	srv.ReportCmd, srv.ReportDir = script, dir
	go srv.Report()
	pl := "title t\nclose_at 5000\nmax_choices 1\noption a\n"
	if st, _ := call(t, sock, withLen("CREATE_POLL 3 1", pl), pl); st != "OK" {
		t.Fatal(st)
	}
	if st, _ := call(t, sock, "CLOSE_POLL 1\n", ""); st != "OK" {
		t.Fatal(st)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(mark); err == nil {
			if got := strings.TrimSpace(string(b)); got != dir {
				t.Errorf("ran in %q, want %q", got, dir)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error("the report command did not run")
}
