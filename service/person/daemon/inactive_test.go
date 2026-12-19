// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"encoding/binary"
	"errors"
	"testing"

	"pttbbs/person/store"
)

func TestInactivityDays(t *testing.T) {
	in := DefaultInactivity
	f := Fields{}
	if d := in.Days(f); d != 30 {
		t.Fatalf("unregistered %d", d)
	}
	f.Userlevel = permAccepted
	for _, c := range [][2]int64{{0, 180}, {365, 180}, {375, 181}, {2214, 364}, {2215, 365}, {9999, 365}} {
		f.Counters.NumLoginDays = c[0]
		if d := in.Days(f); d != c[1] {
			t.Fatalf("%d login days: %d", c[0], d)
		}
	}
}

func TestInactive(t *testing.T) {
	s, f, now := loginServer(t)
	s.Inactivity = DefaultInactivity
	// Not used since 1970, but no email and not since the upgrade.
	if in, err := s.Inactive(1); err != nil || in {
		t.Fatalf("no email: %v %v", in, err)
	}
	e := store.Text("alice@example.com")
	if _, _, err := s.ChangeRegistration(1, &store.RegistrationChange{Email: &e}, ""); err != nil {
		t.Fatal(err)
	}
	if in, _ := s.Inactive(1); !in {
		t.Fatal("not inactive")
	}
	if _, err := s.Login(Login{UserID: "alice", Password: "pw-alice"}); !errors.Is(err, errInactive) {
		t.Fatalf("web login: %v", err)
	}
	if err := s.Unlock(1, "email"); err != nil {
		t.Fatal(err)
	}
	if in, _ := s.Inactive(1); in {
		t.Fatal("still inactive")
	}
	if _, err := s.Login(Login{UserID: "alice", Password: "pw-alice"}); err != nil {
		t.Fatalf("web login: %v", err)
	}
	*now = now.AddDate(0, 0, 31) // unregistered: 30 days
	if in, _ := s.Inactive(1); !in {
		t.Fatal("31 days")
	}
	binary.LittleEndian.PutUint32(f.recs[1][24:], 1|permAccepted)
	if in, _ := s.Inactive(1); in {
		t.Fatal("registered at 31 days")
	}
	binary.LittleEndian.PutUint32(f.recs[1][24:], 1|permXempt)
	*now = now.AddDate(5, 0, 0)
	if in, _ := s.Inactive(1); in {
		t.Fatal("exempt")
	}
}
