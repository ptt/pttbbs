// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"path/filepath"
	"testing"

	"bof-site/service/person/legacyslots"
)

func TestVerifyBackup(t *testing.T) {
	s := open(t)
	a, err := s.CreateAccount("Alice", 100, []byte("rec-a"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateAccount("bob", 200, []byte("rec-b"))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Purge(b.ID, nil); err != nil {
		t.Fatal(err)
	}
	anon, err := s.Anonymous("nick")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Legacy("Old"); err != nil {
		t.Fatal(err)
	}
	cp := filepath.Join(s.BackupDir(), "daily-1")
	if err := s.Checkpoint(cp); err != nil {
		t.Fatal(err)
	}
	rep, err := VerifyBackup(cp)
	if err != nil || !rep.OK() {
		t.Fatalf("verify: %+v %v", rep, err)
	}
	if rep.Persons != 4 || rep.Accounts != 2 || rep.Anonymous != 1 || rep.Legacy != 1 ||
		rep.Deleted != 2 || rep.Records != 1 || rep.Names != 1 || rep.NextID != 5 || rep.Slots != -1 {
		t.Errorf("report %+v", rep)
	}

	slots := filepath.Join(cp, LegacySlotsFile)
	if err := legacyslots.Write(slots, []legacyslots.Entry{{a.ID, 100}, {}, {b.ID, 200}}); err != nil {
		t.Fatal(err)
	}
	if rep, err := VerifyBackup(cp); err != nil || !rep.OK() || rep.Slots != 3 {
		t.Fatalf("with slots: %+v %v", rep, err)
	}
	if err := legacyslots.Write(slots, []legacyslots.Entry{{anon, 1}, {99, 1}}); err != nil {
		t.Fatal(err)
	}
	if rep, err := VerifyBackup(cp); err != nil || rep.NProblems != 2 {
		t.Fatalf("bad slots: %+v %v", rep, err)
	}
	if _, err := VerifyBackup(t.TempDir()); err == nil {
		t.Error("not a database: want an error")
	}
}
