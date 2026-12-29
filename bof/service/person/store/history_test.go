// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"errors"
	"path/filepath"
	"testing"

	"bof/lib/flags"
)

func TestHistorySeparateAndDegraded(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if !st.HasHistory() {
		t.Fatal("expected history/ open")
	}
	p, err := st.CreateVerified("alice", 100, "alice@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SubmitRegForm(p.ID, RegForm{Realname: "Alice", Career: "Eng", Address: "TW"}); err != nil {
		t.Fatal(err)
	}
	if err := st.NoteRegistration(p.ID, 0, flags.PersonAcceptedApplication, "ok", "test"); err != nil {
		t.Fatal(err)
	}
	// Verify all three audit trails live in history/ and verify cleanly.
	if evs, err := st.EmailEvents(p.ID); err != nil || len(evs) != 1 {
		t.Fatalf("EmailEvents: %v, %v", evs, err)
	}
	if evs, err := st.RegFormHistory(p.ID); err != nil || len(evs) != 1 {
		t.Fatalf("RegFormHistory: %v, %v", evs, err)
	}
	if evs, err := st.RegEvents(p.ID); err != nil || len(evs) != 1 {
		t.Fatalf("RegEvents: %v, %v", evs, err)
	}
	ckpt := filepath.Join(dir, "hckpt")
	if err := st.HistoryCheckpoint(ckpt); err != nil {
		t.Fatal(err)
	}
	rep, err := VerifyHistoryBackup(ckpt)
	if err != nil || !rep.OK() || rep.RegForms != 1 || rep.Emails != 1 || rep.Registrations != 1 {
		t.Fatalf("VerifyHistoryBackup: %+v err=%v", rep, err)
	}

	// Degraded mode: history disabled must not block core writes, and history reads return ErrHistoryUnavailable.
	st.DisableHistory()
	p2, err := st.CreateVerified("bob", 200, "bob@example.com")
	if err != nil {
		t.Fatalf("CreateVerified without history: %v", err)
	}
	if _, err := st.SubmitRegForm(p2.ID, RegForm{Realname: "Bob", Career: "Eng", Address: "TW"}); err != nil {
		t.Fatalf("SubmitRegForm without history: %v", err)
	}
	if err := st.NoteRegistration(p2.ID, 0, flags.PersonAcceptedApplication, "ok", "test"); err != nil {
		t.Fatalf("NoteRegistration without history: %v", err)
	}
	if _, err := st.EmailEvents(p2.ID); !errors.Is(err, ErrHistoryUnavailable) {
		t.Fatalf("EmailEvents err=%v, want ErrHistoryUnavailable", err)
	}
	if _, err := st.RegFormHistory(p2.ID); !errors.Is(err, ErrHistoryUnavailable) {
		t.Fatalf("RegFormHistory err=%v, want ErrHistoryUnavailable", err)
	}
	if _, err := st.RegEvents(p2.ID); !errors.Is(err, ErrHistoryUnavailable) {
		t.Fatalf("RegEvents err=%v, want ErrHistoryUnavailable", err)
	}
}
