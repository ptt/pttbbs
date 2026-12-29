// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"errors"
	"testing"

	"bof/siteapi/test"
)

func TestLocks(t *testing.T) {
	e := newEnv(t)
	a := e.create(t, "Bob", "a", "x")
	if err := e.s.Lock("Bob", "restoring"); err != nil {
		t.Fatal(err)
	}
	isLocked := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, ErrLocked) {
			t.Errorf("%s: %v, want locked", what, err)
		}
	}
	_, err := e.s.Create(CreateRequest{Mailbox: "bob", Content: []byte("y")})
	isLocked("create", err)
	_, err = e.s.Edit("Bob", a.Filename(), EditRequest{})
	isLocked("edit", err)
	_, err = e.s.MarkRead("Bob", "*", true)
	isLocked("mark", err)
	_, err = e.s.Delete("Bob", "bob", []string{a.Filename()})
	isLocked("delete", err)
	// Others, reads and the admin calls still work.
	e.create(t, "Carol", "c", "z")
	if _, _, err := e.s.Get("Bob", a.Filename()); err != nil {
		t.Errorf("get: %v", err)
	}
	if _, _, err := e.s.Render("Bob"); err != nil {
		t.Errorf("render: %v", err)
	}

	if err := e.s.Lock(AllMailboxes, "import-all"); err != nil {
		t.Fatal(err)
	}
	_, err = e.s.Create(CreateRequest{Mailbox: "Carol", Content: []byte("y")})
	isLocked("create under *", err)
	if ls := e.s.Locks(); len(ls) != 2 || ls[0].Mailbox != AllMailboxes || ls[1].Mailbox != "Bob" ||
		ls[1].Reason != "restoring" || ls[1].Since != e.now.Unix() {
		t.Errorf("locks %+v", ls)
	}
	if err := e.s.Lock("../x", ""); !errors.Is(err, ErrBadRequest) {
		t.Errorf("bad name: %v", err)
	}

	// Kept over a reopen.
	dir := e.s.opts.Dir
	e.s.Close()
	s, err := Open(Options{Codec: sitetest.Big5{}, Dir: dir, Cache: e.cache, NoSync: true})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if ls := s.Locks(); len(ls) != 2 || ls[1].Mailbox != "Bob" || ls[1].Reason != "restoring" {
		t.Errorf("after reopen %+v", ls)
	}
	if ok, err := s.Unlock("*"); !ok || err != nil {
		t.Errorf("unlock *: %v %v", ok, err)
	}
	if ok, _ := s.Unlock("*"); ok {
		t.Error("unlocked twice")
	}
	if ok, err := s.Unlock("BOB"); !ok || err != nil {
		t.Errorf("unlock BOB: %v %v", ok, err)
	}
	if _, err := s.Create(CreateRequest{Mailbox: "Bob", Content: []byte("y")}); err != nil {
		t.Errorf("after unlock: %v", err)
	}
	if rep, err := s.Verify(false); err != nil || !rep.OK {
		t.Errorf("verify: %v %+v", err, rep)
	}
}
