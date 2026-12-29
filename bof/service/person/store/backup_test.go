// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"path/filepath"
	"testing"
)

func TestVerifyBackup(t *testing.T) {
	s := open(t)
	a, err := s.CreateAccountFull(&Account{Name: "Alice", Published: 100, Userlevel: 7}, "", true)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateAccountFull(&Account{Name: "bob", Published: 200, Userlevel: 7}, "", true)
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
	rep, err := VerifyBackup(cp, noTable)
	if err != nil || !rep.OK() {
		t.Fatalf("verify: %+v %v", rep, err)
	}
	if rep.Persons != 4 || rep.Accounts != 2 || rep.Anonymous != 1 || rep.Legacy != 1 ||
		rep.Deleted != 2 || rep.Records != 1 || rep.Names != 1 || rep.NextID != 5 || rep.Slots != -1 {
		t.Errorf("report %+v", rep)
	}

	if rep, err := VerifyBackup(cp, tableOf(a.ID, 0, b.ID)); err != nil || !rep.OK() || rep.Slots != 3 {
		t.Fatalf("with slots: %+v %v", rep, err)
	}
	if rep, err := VerifyBackup(cp, tableOf(anon, 99)); err != nil || rep.NProblems != 2 {
		t.Fatalf("bad slots: %+v %v", rep, err)
	}
	if _, err := VerifyBackup(t.TempDir(), noTable); err == nil {
		t.Error("not a database: want an error")
	}
}

// testTable has the persons of the slots from 1.
type testTable []uint32

func (t testTable) Len() int                         { return len(t) }
func (t testTable) PersonIn(slot int) (uint32, bool) { return t[slot-1], t[slot-1] != 0 }

func tableOf(ids ...uint32) func(string) (SlotTable, error) {
	return func(string) (SlotTable, error) { return testTable(ids), nil }
}

func noTable(string) (SlotTable, error) { return nil, nil }
