// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"encoding/binary"
	"os"
	"strings"
	"testing"
)

func TestPruneDrop(t *testing.T) {
	const day = 86400
	now := int64(2000000000)
	p := &Prune{Now: now, UnregDays: 30, Pending: map[string]bool{"waiting": true},
		OldEmail: func(u string, fl uint32) bool { return u == "old" && fl == 7 }}
	acct := func(name string, level uint32, idle, logindays int64, email string) Fields {
		f := Fields{UserID: name, Firstlogin: 7, Userlevel: 1 | level}
		f.Counters.LastLogin = now - idle*day
		f.Counters.NumLoginDays = logindays
		f.Registration.Email = []byte(email)
		return f
	}
	for _, c := range []struct {
		f    Fields
		drop bool
	}{
		{acct("fresh", 0, 10, 1, "a@b.c"), false},
		{acct("stale", 0, 31, 1, "a@b.c"), true},
		{acct("noemail", 0, 1, 1, "x"), true},
		{acct("waiting", 0, 99, 1, ""), false},
		{acct("xempt", permXempt, 9999, 1, ""), false},
		{acct("bad", permViolateLaw, 9999, 1, ""), false},
		{acct("guest", 0, 9999, 1, ""), false},
		{acct("reg", permLoginOK, 9999, 1, "a@b.c"), false},
		{acct("regx", permLoginOK, 120, 1, "x"), false},
		{acct("regx", permLoginOK, 121, 1, "x"), true},
		{acct("old", permLoginOK, 9999, 1, "x"), false},
		{acct("veteran", permLoginOK, 500, 2730, ""), false}, // keeps 520 days
		{acct("veteran", permLoginOK, 521, 2730, ""), true},
		{acct("veteran", permLoginOK, 730, 9999, ""), false},
		{acct("veteran", permLoginOK, 731, 9999, ""), true},
	} {
		if got := p.Drop(c.f) != ""; got != c.drop {
			t.Errorf("%s idle %d: drop %v", c.f.UserID, (now-c.f.Counters.LastLogin)/day, got)
		}
	}
}

func TestImportPrune(t *testing.T) {
	s, f, _ := newServer(t, 3)
	f.slots[0] = fakeRec("keep", 100)
	binary.LittleEndian.PutUint32(f.slots[0][24:], 1|permXempt)
	f.slots[1] = fakeRec("drop", 200)
	f.slots[2] = fakeRec("root", 300)
	binary.LittleEndian.PutUint32(f.slots[2][24:], 1|permSysop)
	s.Prune = &Prune{Now: 2000000000, UnregDays: 30}
	if err := s.Import(); err != nil {
		t.Fatal(err)
	}
	if id, _ := s.store.ByName("drop"); id != 0 {
		t.Fatalf("drop is #%d", id)
	}
	for _, n := range []string{"keep", "root"} {
		if id, _ := s.store.ByName(n); id == 0 {
			t.Fatalf("%s left out", n)
		}
	}
	b, err := os.ReadFile(s.LegacySlots + PrunedSuffix)
	if err != nil || !strings.HasPrefix(string(b), "2 drop unregistered") {
		t.Fatalf("list %q %v", b, err)
	}
}
