// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"errors"
	"testing"

	"bof/lib/flags"
	"bof/service/person/store"
)

func TestInactivityDays(t *testing.T) {
	in := DefaultInactivity
	a := &store.Account{}
	if d := in.Days(a); d != 30 {
		t.Fatalf("unregistered %d", d)
	}
	a.Userlevel = flags.PersonAcceptedApplication
	for _, c := range [][2]int64{{0, 180}, {365, 180}, {375, 181}, {2214, 364}, {2215, 365}, {9999, 365}} {
		a.Counters.NumLoginDays = c[0]
		if d := in.Days(a); d != c[1] {
			t.Fatalf("%d login days: %d", c[0], d)
		}
	}
}

// Accounts used only on the web are not inactive, even logged out since.
func TestInactiveWebOnly(t *testing.T) {
	s, _, now := loginServer(t)
	s.Inactivity = DefaultInactivity
	if _, _, err := s.ChangeUserlevel(1, flags.PersonAcceptedApplication, 0, ""); err != nil {
		t.Fatal(err)
	}
	e := store.Text("alice@example.com")
	if _, _, err := s.ChangeRegistration(1, &store.RegistrationChange{Email: &e}, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.Unlock(1, "email"); err != nil {
		t.Fatal(err)
	}
	tok, err := s.Login(Login{UserID: "alice", Password: "pw-alice"})
	if err != nil {
		t.Fatal(err)
	}
	for range 4 {
		*now = now.AddDate(0, 0, 80)
		if _, err := s.Auth(tok); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Logout(tok); err != nil {
		t.Fatal(err)
	}
	*now = now.AddDate(0, 0, 179)
	if in, err := s.Inactive(1); err != nil || in {
		t.Fatalf("used 179 days ago: %v %v", in, err)
	}
	*now = now.AddDate(0, 0, 2)
	if in, _ := s.Inactive(1); !in {
		t.Fatal("used 181 days ago")
	}
}

func TestInactive(t *testing.T) {
	s, _, now := loginServer(t)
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
	if _, _, err := s.ChangeUserlevel(1, flags.PersonAcceptedApplication, 0, ""); err != nil {
		t.Fatal(err)
	}
	if in, _ := s.Inactive(1); in {
		t.Fatal("registered at 31 days")
	}
	if _, _, err := s.ChangeUserlevel(1, flags.PersonBBSNeverExpires, 0, ""); err != nil {
		t.Fatal(err)
	}
	*now = now.AddDate(5, 0, 0)
	if in, _ := s.Inactive(1); in {
		t.Fatal("exempt")
	}
}
