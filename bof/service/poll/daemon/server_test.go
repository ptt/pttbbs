// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/service/poll/client"
	"bof/service/poll/store"
)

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

func TestProtocol(t *testing.T) {
	sock, srv := start(t)
	c := &client.Client{SockPath: sock}
	do := func(cmd string, kv ...string) string {
		t.Helper()
		var m svcmsg.Msg
		for i := 0; i < len(kv); i += 2 {
			m.Add(kv[i], kv[i+1])
		}
		out, err := svcrpc.Call(sock, 5*time.Second, cmd, m)
		if err != nil {
			return "ERR " + err.Error()
		}
		s := "OK"
		for _, f := range out {
			s += fmt.Sprintf(" %s=%s", f.Key, f.Value)
		}
		return s
	}
	expect := func(want, cmd string, kv ...string) {
		t.Helper()
		if got := do(cmd, kv...); got != want {
			t.Errorf("%s %q = %q, want %q", cmd, kv, got, want)
		}
	}
	name := func(err error, want string) {
		t.Helper()
		if err == nil || err.Error() != want {
			t.Errorf("error %v, want %s", err, want)
		}
	}

	body := "第一行\n第二行\n"
	id, err := c.Create(client.NewPoll{CommunityID: 3, CreatorID: 77, Board: "Test", Title: "投票\ttest", Body: body,
		CloseAt: 5000, MaxChoices: 2, MaxBadpost: -1, LogVoter: true, LogChoice: true, Options: []string{"甲", "乙", " ", "丙"}})
	if err != nil || id != 1 {
		t.Fatalf("Create = %d %v", id, err)
	}
	if err := c.SetPostID(1, 123); err != nil {
		t.Fatal(err)
	}
	brief := client.Brief{ID: 1, CloseAt: 5000, MaxChoices: 2, PostID: 123, Title: "投票 test"}
	if l, err := c.OpenPolls(3, 9); err != nil || len(l) != 1 || l[0] != brief {
		t.Errorf("OpenPolls = %+v %v", l, err)
	}
	expect("OK unvoted=1", "HAS_UNVOTED", "community_id", "3", "person_id", "9")
	d, err := c.Get(1, 9)
	want := client.Detail{Brief: brief, CommunityID: 3, Board: "Test", CreatorID: 77, Status: "open", Published: 1000,
		MaxBadpost: -1, LogVoter: true, LogChoice: true, Options: []client.Option{{ID: 1, Text: "甲"}, {ID: 2, Text: "乙"}, {ID: 3, Text: "丙"}}, Body: body}
	if err != nil || !reflect.DeepEqual(d, want) {
		t.Errorf("Get = %+v %v, want %+v", d, err, want)
	}

	if err := c.Vote(1, 9, []int64{1, 3}, "1.2.3.4", "建議\n"); err != nil {
		t.Fatal(err)
	}
	name(c.Vote(1, 11, []int64{1}, "1.2.3.4", "\xa4\xa4"), "bad_request")
	if _, err := c.Create(client.NewPoll{CommunityID: 3, CreatorID: 77, Board: "Test", Title: "\xa4\xa4",
		CloseAt: 5000, MaxChoices: 1, Options: []string{"a"}}); err == nil {
		t.Error("Create accepted non-UTF-8 title")
	}
	if _, err := c.Create(client.NewPoll{CommunityID: 3, CreatorID: 77, Board: "Test", Title: "ok",
		CloseAt: 5000, MaxChoices: 1, Options: []string{"\xa4\xa4"}}); err == nil {
		t.Error("Create accepted non-UTF-8 option")
	}
	name(c.Vote(1, 9, []int64{1}, "", ""), "already_voted")
	name(c.Vote(1, 10, []int64{4}, "", ""), "bbs_poll_bad_choice")
	expect("OK unvoted=0", "HAS_UNVOTED", "community_id", "3", "person_id", "9")
	expect("OK", "SKIP_POLL", "poll_id", "1", "person_id", "10")
	if l, _ := c.OpenPolls(3, 10); len(l) != 1 || !l[0].Skipped || l[0].Voted {
		t.Errorf("OpenPolls skipped = %+v", l)
	}
	if d, _ := c.Get(1, 9); !d.Voted || d.Options[0].Votes != 0 || d.VoterList != nil {
		t.Errorf("Get tells of the votes: %+v", d)
	}
	if d, err := c.GetByPost(123, 0); err != nil || d.Options[0].Votes != 1 || d.VoterList != nil {
		t.Errorf("GetByPost = %+v %v", d, err)
	}

	if err := c.Close(1); err != nil {
		t.Fatal(err)
	}
	name(c.Close(1), "poll_closed")
	_, err = c.Get(2, 0)
	name(err, "couldnt_find_poll")
	d, err = c.Results(1)
	if err != nil || d.Status != "closed" || d.Voters != 1 || d.Options[0].Votes != 1 || d.Options[1].Votes != 0 || d.Body != body ||
		!reflect.DeepEqual(d.VoterList, []client.Voter{{PersonID: 9, Choices: []int64{1, 3}, Comment: "建議\n"}}) {
		t.Errorf("Results = %+v %v", d, err)
	}
	expect("OK poll_id=1", "LIST_DUE_REPORTS")
	expect("OK", "ACK_POLL_REPORT", "poll_id", "1", "post_id", "456")
	expect("OK", "LIST_DUE_REPORTS")

	// Who commented is told, but not as who voted, if that is not logged.
	expect("OK poll_id=2", "CREATE_POLL", "community_id", "3", "creator_id", "77", "title", "t2",
		"close_at", "5000", "max_choices", "1", "option", "a")
	if err := c.Vote(2, 9, []int64{4}, "1.2.3.4", "why"); err != nil {
		t.Fatal(err)
	}
	if d, _ := c.Results(2); d.VoterList != nil || len(d.Comments) != 1 || d.Comments[0] != (client.Comment{PersonID: 9, Text: "why"}) {
		t.Errorf("Results without logs = %+v", d)
	}

	list := func(open string) (l []client.Listed) {
		t.Helper()
		r, err := svcrpc.Call(sock, 5*time.Second, "LIST_POLLS", svcmsg.Msg{{Key: "open", Value: []byte(open)}})
		if err == nil {
			err = r.JSON(&l)
		}
		if err != nil {
			t.Error(err)
		}
		return l
	}
	first := client.Listed{ID: 1, CommunityID: 3, Board: "Test", Status: "closed", Published: 1000, CloseAt: 5000, Closed: 1000,
		Voters: 1, PostID: 123, Title: "投票 test"}
	second := client.Listed{ID: 2, CommunityID: 3, Status: "open", Published: 1000, CloseAt: 5000, Voters: 1, Title: "t2"}
	if l := list("1"); !reflect.DeepEqual(l, []client.Listed{second}) {
		t.Errorf("LIST_POLLS open = %+v", l)
	}
	if l := list("0"); !reflect.DeepEqual(l, []client.Listed{first, second}) {
		t.Errorf("LIST_POLLS = %+v", l)
	}
	expect("OK removed=1", "REMOVE_COMMUNITY_POLLS", "community_id", "3")
	if l, err := c.OpenPolls(3, 0); err != nil || l == nil || len(l) != 0 {
		t.Errorf("OpenPolls of none = %+v %v", l, err)
	}

	expect("ERR bad_request", "BACKUP", "name", "b1") // no BackupDir
	srv.BackupDir = filepath.Join(t.TempDir(), "backup")
	expect("OK path="+filepath.Join(srv.BackupDir, "b1"), "BACKUP", "name", "b1")
	if _, err := os.Stat(filepath.Join(srv.BackupDir, "b1", store.FileName)); err != nil {
		t.Error(err)
	}
	for _, name := range []string{"b1", "..", "latest", "a/b", "a b"} {
		if out := do("BACKUP", "name", name); strings.HasPrefix(out, "OK") {
			t.Errorf("BACKUP %s = %s", name, out)
		}
	}
	expect("ERR unknown_command", "NOPE")
	expect("ERR bad_request: person_id", "GET_POLL", "poll_id", "1")
	expect("ERR bad_request: poll_id", "CLOSE_POLL", "poll_id", "x")
	if _, err := (&client.Client{SockPath: sock + "x"}).Get(1, 0); err == nil || !strings.HasPrefix(err.Error(), "bbs_poll_unavailable: ") {
		t.Errorf("no server: %v", err)
	}
}

// open makes a poll with one option, closing at a time.
func open(t *testing.T, sock string, closeAt int64) *client.Client {
	t.Helper()
	c := &client.Client{SockPath: sock}
	if _, err := c.Create(client.NewPoll{CommunityID: 3, CreatorID: 1, Title: "t", CloseAt: closeAt, MaxChoices: 1,
		MaxBadpost: -1, Options: []string{"a"}}); err != nil {
		t.Fatal(err)
	}
	return c
}

func due(sock string) string {
	r, _ := svcrpc.Call(sock, 5*time.Second, "LIST_DUE_REPORTS", nil)
	return strings.Join(r.Texts("poll_id"), " ")
}

func TestCloseDue(t *testing.T) {
	sock, srv := start(t)
	c := open(t, sock, 1001)
	srv.Now = func() time.Time { return time.Unix(1001, 0) }
	if l, err := c.OpenPolls(3, 0); err != nil || len(l) != 0 {
		t.Errorf("OpenPolls at close_at = %+v %v", l, err)
	}
	go srv.CloseDue()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if due(sock) == "1" {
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
	open(t, sock, 1001)
	mu.Lock()
	clock = 1001
	mu.Unlock()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if due(sock) == "1" {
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
	c := open(t, sock, 5000)
	if err := c.Close(1); err != nil {
		t.Fatal(err)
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
