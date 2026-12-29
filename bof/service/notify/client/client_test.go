// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package client

import (
	"path/filepath"
	"testing"

	"bof/lib/svcrpc"
	"bof/service/notify/daemon"
	"bof/service/notify/store"
)

// The client against a server.
func TestClient(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "db"), store.Options{MaxPerUser: 10, MaxAgeDays: 90})
	if err != nil {
		t.Fatal(err)
	}
	srv := daemon.New(st)
	sock := filepath.Join(dir, "s")
	if err := srv.Listen(sock); err != nil {
		t.Fatal(err)
	}
	done := make(chan bool)
	go func() { srv.Serve(); close(done) }()
	defer func() { srv.Stop(); <-done; st.Close() }()

	c := New(sock)
	if err := c.Ping(); err != nil {
		t.Fatal(err)
	}
	n, created, err := c.Add(store.Notification{RecipientID: 10, Kind: store.KindReply, TargetKind: store.TargetPost,
		PostID: 100, CreatorName: "bob", Snippet: "a\n\"中文\""})
	if err != nil || !created || n.ID == 0 || n.Snippet != "a\n\"中文\"" {
		t.Fatalf("Add: %+v %v %v", n, created, err)
	}
	if _, _, err := c.Add(store.Notification{}); err == nil || err.Error() != "invalid_notification" {
		t.Errorf("Add of nothing: %v", err)
	}
	if _, _, err := c.Add(store.Notification{RecipientID: 10, Kind: store.KindMention, TargetKind: store.TargetComment, CommentID: 7}); err != nil {
		t.Fatal(err)
	}
	if r, m, err := c.UnreadCount(10); r != 1 || m != 1 || err != nil {
		t.Errorf("UnreadCount: %d %d %v", r, m, err)
	}
	if items, err := c.List(10, store.KindReply, true, 0, 10); err != nil || len(items) != 1 || items[0] != n {
		t.Errorf("List: %+v %v", items, err)
	}
	if items, err := c.List(11, store.KindAll, false, 0, 10); err != nil || len(items) != 0 {
		t.Errorf("List of none: %+v %v", items, err)
	}
	if got, err := c.MarkRead(10, n.ID, true); err != nil || !got.Read {
		t.Errorf("MarkRead: %+v %v", got, err)
	}
	if _, err := c.MarkRead(10, 1<<63+5, true); err == nil || err.Error() != "not_found" {
		t.Errorf("MarkRead of none: %v", err)
	}
	if n, err := c.MarkAllRead(10, store.KindMention); n != 1 || err != nil {
		t.Errorf("MarkAllRead: %d %v", n, err)
	}
	if n, err := c.MarkTargetDeleted(store.TargetPost, 100, true); n != 1 || err != nil {
		t.Errorf("MarkTargetDeleted: %d %v", n, err)
	}
	if n, err := c.Clear(10, store.KindReply); n != 1 || err != nil {
		t.Errorf("Clear: %d %v", n, err)
	}
	if n, err := c.PurgePerson(10); n != 1 || err != nil {
		t.Errorf("PurgePerson: %d %v", n, err)
	}
	if _, err := svcrpc.Call(sock, c.Timeout, "Nope", nil); err == nil || err.Error() != "unknown_command" {
		t.Errorf("unknown: %v", err)
	}
}
