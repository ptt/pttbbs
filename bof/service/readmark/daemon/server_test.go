// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/service/readmark/marks"
	"bof/service/readmark/store"
)

// call sends a command with the fields kv; the first word is OK or an error.
func call(t *testing.T, sock, cmd string, kv ...string) (string, svcmsg.Msg) {
	t.Helper()
	var m svcmsg.Msg
	for i := 0; i < len(kv); i += 2 {
		m.Add(kv[i], kv[i+1])
	}
	r, err := svcrpc.Call(sock, 10*time.Second, cmd, m)
	var e *svcrpc.Error
	if errors.As(err, &e) {
		return e.Name, nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return "OK", r
}

func TestProtocol(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv := NewServer(st)
	sock := filepath.Join(dir, "readmark.svc.sock")
	if err := srv.Listen(sock); err != nil {
		t.Fatal(err)
	}
	go srv.Serve()
	defer srv.Stop()

	if s, _ := call(t, sock, "PING"); s != "OK" {
		t.Fatalf("PING: %s", s)
	}
	now := uint32(time.Now().Unix())
	me := []string{"name", "tester", "published_at", "1"}
	save := func(more ...string) string {
		s, _ := call(t, sock, "BBS_SAVE_READ_MARKS", append(me[:4:4], more...)...)
		return s
	}
	load := func() []marks.Board {
		s, m := call(t, sock, "BBS_GET_READ_MARKS", me...)
		got, _ := m.Get("marks")
		bs, err := marks.Decode(got)
		if s != "OK" || err != nil {
			t.Fatalf("load: %s %v", s, err)
		}
		return bs
	}
	loadBoard := func(bid string) []byte {
		s, m := call(t, sock, "BBS_GET_BOARD_READ_MARKS", append(me[:4:4], "bbs_board_id", bid)...)
		if s != "OK" {
			t.Fatalf("load board: %s", s)
		}
		got, _ := m.Get("marks")
		return got
	}
	if s := save("marks", string(marks.Encode([]marks.Board{{BID: 3, W: now - 5}}))); s != "OK" {
		t.Fatalf("save: %s", s)
	}
	if bs := load(); len(bs) != 1 || bs[0].W != now-5 {
		t.Fatalf("load: %+v", bs)
	}
	if s := save("marks", string(marks.Encode([]marks.Board{{BID: 4, W: now - 5}})), "nosync", "1"); s != "OK" {
		t.Fatalf("save nosync: %s", s)
	}
	if s, _ := call(t, sock, "BBS_SYNC"); s != "OK" {
		t.Fatalf("sync: %s", s)
	}
	if bs := load(); len(bs) != 2 {
		t.Fatalf("load after nosync: %+v", bs)
	}
	if bs, err := marks.Decode(loadBoard("4")); err != nil || len(bs) != 1 || bs[0].BID != 4 {
		t.Fatalf("load board: %+v %v", bs, err)
	}
	if got := loadBoard("99"); len(got) != 0 {
		t.Fatalf("load board none: %v", got)
	}
	// Boards 1..4: none read, no post, read (W), a post since.
	srv.LastPostTimes = func() []uint32 { return []uint32{now - 5, 0, now - 5, now - 1} }
	if s, m := call(t, sock, "BBS_GET_UNREAD_BOARDS", me...); s != "OK" || m.Int("boards") != 4 ||
		m.Int("checked_at") < int64(now) || m.Text("bits") != "\x09" {
		t.Fatalf("unread boards: %s %q", s, m)
	}
	if s, m := call(t, sock, "STATUS"); s != "OK" || !strings.Contains(m.Text("text"), " BBS_GET_UNREAD_BOARDS=1") ||
		!strings.Contains(m.Text("text"), " BBS_SAVE_READ_MARKS=2 ") || !strings.Contains(m.Text("text"), "boards avg=1 max=1") {
		t.Fatalf("STATUS: %s %q", s, m)
	}
	if s := save("marks", "\x01\x02\x03"); s != "malformed" {
		t.Fatalf("malformed: %s", s)
	}
	for _, c := range []struct {
		want string
		req  []string
	}{
		{"bad_request", []string{"BBS_SAVE_READ_MARKS", "name", "tester"}},
		{"unknown_command", []string{"NOPE"}},
		{"OK", []string{"BBS_RENAME_READ_MARKS", "name", "tester", "new_name", "tester2"}},
		{"bad_request", []string{"BBS_RENAME_READ_MARKS", "name", "tester2"}},
		{"OK", []string{"BBS_RENAME_READ_MARKS", "name", "tester2", "new_name", "tester"}},
		{"OK", []string{"BBS_DELETE_READ_MARKS", "name", "tester"}},
	} {
		if s, _ := call(t, sock, c.req[0], c.req[1:]...); s != c.want {
			t.Fatalf("%q: %s", c.req, s)
		}
	}
	if s, m := call(t, sock, "BACKUP", "name", "daily-1"); s != "OK" || m.Text("path") != filepath.Join(dir, "db", "backup", "daily-1") {
		t.Fatalf("BACKUP: %s %q", s, m)
	}
	if s, _ := call(t, sock, "BACKUP", "name", "daily-1"); s != "backup_exists" {
		t.Fatalf("BACKUP again: %s", s)
	}
	if s, _ := call(t, sock, "BACKUP", "name", "../x"); s != "bad_request" {
		t.Fatalf("BACKUP ../x: %s", s)
	}
}

func TestUsec(t *testing.T) {
	if got := usec(1234567 * time.Nanosecond); got != "1.235ms" {
		t.Fatalf("got %q", got)
	}
	if got := usec(8 * time.Microsecond); got != "8us" {
		t.Fatalf("got %q", got)
	}
}
