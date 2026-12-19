// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"encoding/binary"
	"testing"
)

func TestClearEmails(t *testing.T) {
	s, f, _ := newServer(t, 3)
	f.slots[0] = fakeRecEmail("alice", 100, "a@x.trash.example")
	f.slots[1] = fakeRecEmail("bob", 200, "b@real.example")
	f.slots[2] = fakeRec("carol", 300)
	if err := s.Import(); err != nil {
		t.Fatal(err)
	}
	out, err := s.ClearEmails([]string{"trash.example"}, true)
	if err != nil || string(out) != "1 alice a@x.trash.example\n" || f.reg[1].Email != nil {
		t.Fatalf("dry %q %v %+v", out, err, f.reg)
	}
	if out, err = s.ClearEmails([]string{"trash.example"}, false); err != nil || len(out) == 0 {
		t.Fatalf("clear %q %v", out, err)
	}
	if r, ok := f.reg[1]; !ok || len(r.Email) != 0 {
		t.Fatalf("alice %+v", f.reg)
	}
	if _, ok := f.reg[2]; ok {
		t.Fatal("bob changed")
	}
}

func TestRestoreSkipsDisposable(t *testing.T) {
	s, f, _ := newServer(t, 1)
	f.slots[0] = fakeRec("alice", 100)
	if err := s.Import(); err != nil {
		t.Fatal(err)
	}
	s.Disposable = func(e string) bool { return e == "a@trash.example" }
	out, err := s.RestoreEmails([]byte("1 a@trash.example\n"), false)
	if err != nil || out != "restored 0 none 1 taken 0 skipped 0\n" {
		t.Fatalf("%q %v", out, err)
	}
	if out, _ = s.RestoreEmails([]byte("1 a@real.example\n"), false); out != "restored 1 none 0 taken 0 skipped 0\n" {
		t.Fatalf("%q", out)
	}
}

func TestRestoreSkipsUnregistered(t *testing.T) {
	s, f, _ := newServer(t, 1)
	f.slots[0] = fakeRec("back", 100)
	binary.LittleEndian.PutUint32(f.slots[0][24:], 1|permNoRegCode)
	if err := s.Import(); err != nil {
		t.Fatal(err)
	}
	if out, _ := s.RestoreEmails([]byte("1 a@real.example\n"), false); out != "restored 0 none 0 taken 0 skipped 1\n" {
		t.Fatalf("%q", out)
	}
}
