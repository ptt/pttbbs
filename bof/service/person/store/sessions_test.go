// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"sync"
	"testing"
)

func TestTouchDroppedToken(t *testing.T) {
	s, err := OpenSessions(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	h := []byte("hash")
	tok := &Token{PersonID: 7, LastUsed: 1}
	if err := s.PutToken(h, tok); err != nil {
		t.Fatal(err)
	}
	if n, err := s.DeleteTokens(7); n != 1 || err != nil {
		t.Fatalf("delete %d %v", n, err)
	}
	// A touch after a revoke must not bring the token back.
	tok.LastUsed = 2
	if err := s.TouchToken(h, tok); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetToken(h); got != nil {
		t.Fatalf("token back: %+v", got)
	}
}

func TestAttemptsAtOnce(t *testing.T) {
	s, err := OpenSessions(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var wg sync.WaitGroup
	var mu sync.Mutex
	passed := 0
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, ok, err := s.Attempt(1, 100, 10, 900); ok && err == nil {
				mu.Lock()
				passed++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if passed != 10 {
		t.Fatalf("%d attempts passed, want 10", passed)
	}
	if f, _ := s.GetFailures(1); f.Until != 1000 {
		t.Fatalf("failures %+v", f)
	}
	if _, ok, _ := s.Attempt(1, 1000, 10, 900); !ok {
		t.Fatal("still locked after it ends")
	}
}

func TestMoneyDefaultZero(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if m, err := st.Money(1); err != nil || m != 0 {
		t.Fatalf("initial balance %d %v", m, err)
	}
	if _, err := st.SetMoney(1, 50); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.AddMoney(1, 100, false); err != nil {
		t.Fatal(err)
	}
	if m, err := st.Money(1); err != nil || m != 150 {
		t.Fatalf("balance %d %v", m, err)
	}
}

func TestSessionsEmptyFailuresRecord(t *testing.T) {
	s, err := OpenSessions(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.db.Set(idKey('f', 7), nil, nil); err != nil {
		t.Fatalf("seed empty failure: %v", err)
	}
	if _, ok, err := s.Attempt(7, 100, 5, 60); err != nil || !ok {
		t.Fatalf("Attempt with empty record: ok=%v err=%v", ok, err)
	}
}
