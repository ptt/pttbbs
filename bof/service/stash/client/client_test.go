// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package client

import (
	"path/filepath"
	"testing"

	"bof/lib/svcrpc"
	"bof/service/stash/daemon"
	"bof/service/stash/store"
)

// The client against a server.
func TestClient(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "stash.pebble"), store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	srv := daemon.NewServer(st)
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
	const bin = "\x00\xff\n\"x"
	put, err := c.Put("person:1", "a:1", []byte(bin), 60, nil)
	if err != nil || put.Name != "a:1" || put.Size != len(bin) || put.Updated == 0 || put.Expires != put.Updated+60 {
		t.Fatalf("Put: %+v %v", put, err)
	}
	if it, found, err := c.Get("person:1", "a:1"); err != nil || !found || string(it.Value) != bin || it.Expires != put.Expires {
		t.Errorf("Get: %+v %v %v", it, found, err)
	}
	if it, found, err := c.Get("person:1", "none"); err != nil || found || it.Name != "" {
		t.Errorf("Get of none: %+v %v %v", it, found, err)
	}
	stale := put.Updated - 1
	if _, err := c.Put("person:1", "a:1", nil, 0, &stale); err == nil || err.Error() != "conflict" {
		t.Errorf("Put if_updated: %v", err)
	}
	if _, _, err := c.Get("nobody", "a"); err == nil || err.Error() != "invalid_root" {
		t.Errorf("Get of a bad root: %v", err)
	}
	if _, err := c.Put("person:1", "a:2", nil, 0, nil); err != nil {
		t.Fatal(err)
	}
	items, next, err := c.List("person:1", "a:", "", 1, true)
	if err != nil || len(items) != 1 || next != "a:1" || string(items[0].Value) != bin {
		t.Errorf("List: %+v %q %v", items, next, err)
	}
	items, next, err = c.List("person:1", "a:", next, 10, false)
	if err != nil || len(items) != 1 || next != "" || items[0].Name != "a:2" || items[0].Value != nil {
		t.Errorf("List on: %+v %q %v", items, next, err)
	}
	if items, _, err := c.List("person:2", "", "", 10, true); err != nil || len(items) != 0 {
		t.Errorf("List of none: %+v %v", items, err)
	}
	if roots, _, err := c.ListRoots("", "", 10); err != nil || len(roots) != 1 || roots[0].Count != 2 {
		t.Errorf("ListRoots: %+v %v", roots, err)
	}
	if ok, err := c.Delete("person:1", "a:2"); err != nil || !ok {
		t.Errorf("Delete: %v %v", ok, err)
	}
	if ok, err := c.Delete("person:1", "a:2"); err != nil || ok {
		t.Errorf("Delete again: %v %v", ok, err)
	}
	if n, err := c.Purge("person:1"); err != nil || n != 1 {
		t.Errorf("Purge: %d %v", n, err)
	}
	if _, err := svcrpc.Call(sock, c.Timeout, "Nope", nil); err == nil || err.Error() != "unknown_command" {
		t.Errorf("unknown: %v", err)
	}
}
