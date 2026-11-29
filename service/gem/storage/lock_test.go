// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package storage

import (
	"strings"
	"testing"
)

func TestRootLock(t *testing.T) {
	dir := t.TempDir() + "/gem.pebble"
	s, err := Open(Options{Dir: dir, NoSync: true, NoReaper: true, CacheMB: 8})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateRoot("board:Test"); err != nil {
		t.Fatal(err)
	}
	if err := s.LockRoot("board:Nope", "sysop", ""); err == nil {
		t.Error("locked an area that is not there")
	}
	if err := s.LockRoot("board:Test", "sysop", "restoring"); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckUnlocked("board:test"); err == nil || !isCode(err, ErrRootLocked) {
		t.Errorf("CheckUnlocked = %v", err)
	}
	if _, ok := s.RootLocked("trash:board:Test"); !ok {
		t.Error("the trash of a locked area is not locked")
	}
	if err := s.CheckUnlocked("board:Other", "site"); err != nil {
		t.Errorf("other areas locked: %v", err)
	}
	s.Close()

	if s, err = Open(Options{Dir: dir, NoSync: true, NoReaper: true, CacheMB: 8}); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if l, ok := s.RootLocked("board:Test"); !ok || l.By != "sysop" || l.Reason != "restoring" || l.Root != "board:Test" {
		t.Fatalf("lock after reopening = %+v, %v", l, ok)
	}
	if ls := s.RootLocks(); len(ls) != 1 {
		t.Errorf("RootLocks = %+v", ls)
	}
	if was, err := s.UnlockRoot("board:test"); err != nil || !was {
		t.Fatalf("UnlockRoot = %v, %v", was, err)
	}
	if was, _ := s.UnlockRoot("board:Test"); was {
		t.Error("unlocked twice")
	}
	if err := s.CheckUnlocked("board:Test"); err != nil {
		t.Errorf("still locked: %v", err)
	}
}

func TestVerifyProgress(t *testing.T) {
	s := openTest(t, nil)
	if err := s.CreateRoot("board:Test"); err != nil {
		t.Fatal(err)
	}
	var got []string
	VerifyProgress = func(msg string) { got = append(got, msg) }
	defer func() { VerifyProgress = nil }()
	if rep, err := s.Verify(false); err != nil || !rep.OK() {
		t.Fatalf("Verify = %+v, %v", rep, err)
	}
	if len(got) < 3 || !strings.HasPrefix(got[0], "walking the gem areas") || !strings.HasPrefix(got[len(got)-1], "checking the trash") {
		t.Errorf("progress = %q", got)
	}
}
