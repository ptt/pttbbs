// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bof/lib/flags"
	"bof/service/person/store"
)

func TestPruneDrop(t *testing.T) {
	const day = 86400
	now := int64(2000000000)
	p := &Prune{Now: now, UnregDays: 30, Pending: map[string]bool{"waiting": true},
		OldEmail: func(u string, fl uint32) bool { return u == "old" && fl == 7 }}
	mk := func(name string, level uint32, idle, logindays int64, email string) *store.Account {
		a := &store.Account{Name: name, Published: 7, Userlevel: 1 | level}
		a.Counters.LastLogin = now - idle*day
		a.Counters.NumLoginDays = logindays
		a.Registration.Email = []byte(email)
		return a
	}
	for _, c := range []struct {
		a    *store.Account
		drop bool
	}{
		{mk("fresh", 0, 10, 1, "a@b.c"), false},
		{mk("stale", 0, 31, 1, "a@b.c"), true},
		{mk("noemail", 0, 1, 1, "x"), true},
		{mk("waiting", 0, 99, 1, ""), false},
		{mk("xempt", flags.PersonBBSNeverExpires, 9999, 1, ""), false},
		{mk("bad", flags.PersonSilenced, 9999, 1, ""), false},
		{mk("guest", 0, 9999, 1, ""), false},
		{mk("reg", flags.PersonAcceptedApplication, 9999, 1, "a@b.c"), false},
		{mk("regx", flags.PersonAcceptedApplication, 120, 1, "x"), false},
		{mk("regx", flags.PersonAcceptedApplication, 121, 1, "x"), true},
		{mk("old", flags.PersonAcceptedApplication, 9999, 1, "x"), false},
		{mk("veteran", flags.PersonAcceptedApplication, 174, 1000, ""), false},
		{mk("veteran", flags.PersonAcceptedApplication, 175, 1000, ""), true},
		{mk("veteran", flags.PersonAcceptedApplication, 365, 9999, ""), false},
		{mk("veteran", flags.PersonAcceptedApplication, 366, 9999, ""), true},
	} {
		if got := p.Drop(c.a, c.a.Userlevel&flags.PersonAcceptedApplication != 0) != ""; got != c.drop {
			t.Errorf("%s idle %d: drop %v", c.a.Name, (now-c.a.Counters.LastLogin)/day, got)
		}
	}
}

func TestImportPrune(t *testing.T) {
	s, f, _ := newServer(t, 3)
	f.slots[0] = fakeRec("keep", 100)
	binary.LittleEndian.PutUint32(f.slots[0][24:], 1|flags.PersonBBSNeverExpires)
	f.slots[1] = fakeRec("drop", 200)
	f.slots[2] = fakeRec("root", 300)
	binary.LittleEndian.PutUint32(f.slots[2][24:], 1|flags.PersonAdmin)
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
	if err != nil || !strings.HasPrefix(string(b), "2 drop never registered") {
		t.Fatalf("list %q %v", b, err)
	}
}

func TestPruneEverRegistered(t *testing.T) {
	now := int64(2000000000)
	p := &Prune{Now: now, UnregDays: 30}
	a := &store.Account{Name: "back", Userlevel: 1 | flags.PersonBBSNeedsApproval}
	a.Counters.LastLogin = now - 400*86400
	a.Registration.Email = []byte("a@b.c")
	if why := p.Drop(a, false); why == "" {
		t.Fatal("never registered, 400 days: kept")
	}
	if why := p.Drop(a, true); why != "" {
		t.Fatalf("unregistered with an email: %s", why)
	}
	a.Registration.Email = nil
	if why := p.Drop(a, true); why == "" {
		t.Fatal("expired, no email: kept")
	}
	a.Registration.Justify = []byte("[\u4fdd\u7559]")
	if why := p.Drop(a, false); why != "" {
		t.Fatalf("held by sysops: %s", why)
	}
}

func TestEvidence(t *testing.T) {
	e := &Evidence{Extra: func(u string, fl uint32) string {
		if u == "logged" {
			return "register.log"
		}
		return ""
	}}
	for _, c := range []struct {
		level   uint32
		justify string
		user    string
		ever    bool
	}{
		{flags.PersonAcceptedApplication, "", "a", true},
		{0, "<E-Mail>: 04/12/2011", "a", true},
		{0, "[dreamwave] 08/23/2008", "a", true},
		{0, "nami0826", "a", true},
		{0, "<Manual>", "a", false},
		{0, "<Email>", "a", false},
		{0, "", "a", false},
		{flags.PersonBBSNeedsApproval, "", "a", true},
		{0, "<Manual>", "logged", true},
		{0, "[\u4fdd\u7559]", "a", false},
	} {
		a := &store.Account{Name: c.user, Userlevel: 1 | c.level}
		a.Registration.Justify = []byte(c.justify)
		if got := e.Of(a) != ""; got != c.ever {
			t.Errorf("%+v: %v", c, got)
		}
	}
}

func TestRegHistory(t *testing.T) {
	s, f, _ := newServer(t, 3)
	f.slots[0] = fakeRec("never", 100)
	f.slots[1] = fakeRec("back", 200)
	binary.LittleEndian.PutUint32(f.slots[1][24:], 1|flags.PersonBBSNeedsApproval)
	f.slots[2] = fakeRec("ok", 300)
	binary.LittleEndian.PutUint32(f.slots[2][24:], 1|flags.PersonAcceptedApplication)
	if err := s.Import(); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[uint32]bool{1: false, 2: true, 3: true} {
		if ever, _ := s.store.EverRegistered(id); ever != want {
			t.Fatalf("#%d: %v", id, ever)
		}
	}
	if _, _, err := s.ChangeUserlevel(1, flags.PersonAcceptedApplication, 0, "accepted"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ChangeUserlevel(1, 0, flags.PersonAcceptedApplication, "unregistered by a sysop"); err != nil {
		t.Fatal(err)
	}
	out, err := s.RegHistory(1)
	if err != nil || out.Accepted || out.FirstAccepted == 0 || len(out.Events) == 0 ||
		out.Events[len(out.Events)-1].Why != "unregistered by a sysop" {
		t.Fatalf("%+v %v", out, err)
	}
	// Registered before the upgrade, time unknown: its firstlogin.
	for id, want := range map[uint32]int64{2: 200, 3: 300} {
		if out, err := s.RegHistory(id); err != nil || out.FirstAccepted != want {
			t.Fatalf("#%d: %+v %v", id, out, err)
		}
	}
}

func TestReadApprovals(t *testing.T) {
	p := filepath.Join(t.TempDir(), "register.log")
	os.WriteFile(p, []byte("uid: Alice\nDate: 09/12/2006 09:54:35 Tue\nApproved: sysop\n----\n"+
		"uid: bob\nDate: 09/12/2006 09:54:36 Tue\nRejected: sysop [1]\n----\n"), 0644)
	m, err := ReadApprovals(p)
	if err != nil || len(m) != 1 || m["alice"] == 0 {
		t.Fatalf("%v %v", m, err)
	}
	if m, err := ReadApprovals(p + ".none"); err != nil || len(m) != 0 {
		t.Fatalf("missing: %v %v", m, err)
	}
}

func TestImportClearsUnregisteredEmail(t *testing.T) {
	s, f, _ := newServer(t, 4)
	f.slots[3] = fakeRecEmail("backx", 400, "x") // no email: nothing to clear
	binary.LittleEndian.PutUint32(f.slots[3][24:], 1|flags.PersonBBSNeedsApproval)
	f.slots[0] = fakeRecEmail("ok", 100, "ok@example.com")
	binary.LittleEndian.PutUint32(f.slots[0][24:], 1|flags.PersonAcceptedApplication)
	f.slots[1] = fakeRecEmail("back", 200, "thief@example.com")
	binary.LittleEndian.PutUint32(f.slots[1][24:], 1|flags.PersonBBSNeedsApproval)
	f.slots[2] = fakeRecEmail("new", 300, "new@example.com")
	if err := s.Import(); err != nil {
		t.Fatal(err)
	}
	if a, err := s.Account(2); err != nil || len(a.Registration.Email) != 0 {
		t.Errorf("#2: %+v %v", a, err)
	}
	if a, err := s.Account(1); err != nil || string(a.Registration.Email) != "ok@example.com" {
		t.Errorf("#1: %+v %v", a, err)
	}
	if a, err := s.Account(3); err != nil || string(a.Registration.Email) != "new@example.com" {
		t.Errorf("#3: %+v %v", a, err)
	}
}

func TestPruneUnregisteredEmail(t *testing.T) {
	s, f, _ := newServer(t, 2)
	f.slots[0] = fakeRecEmail("back", 100, "thief@example.com")
	binary.LittleEndian.PutUint32(f.slots[0][24:], 1|flags.PersonBBSNeedsApproval)
	f.slots[1] = fakeRecEmail("regd", 200, "ok@example.com")
	binary.LittleEndian.PutUint32(f.slots[1][24:], 1|flags.PersonAcceptedApplication)
	// Both last logged in long ago (0); "back" counts as no email.
	s.Prune = &Prune{Now: 2000000000, UnregDays: 30,
		OldEmail: func(string, uint32) bool { return true }}
	if err := s.Import(); err != nil {
		t.Fatal(err)
	}
	if id, _ := s.store.ByName("back"); id != 0 {
		t.Fatalf("back is #%d", id)
	}
	if id, _ := s.store.ByName("regd"); id == 0 {
		t.Fatal("regd left out")
	}
}

func TestRegStateEmailVerified(t *testing.T) {
	s, f, _ := newServer(t, 2)
	f.slots[0] = fakeRecEmail("mail", 100, "m@example.com")
	f.slots[1] = fakeRec("none", 200)
	if err := s.Import(); err != nil {
		t.Fatal(err)
	}
	if err := s.BackfillEmails(); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[uint32]bool{1: true, 2: false} {
		if out, err := s.RegHistory(id); err != nil || out.EmailVerified != want || out.FirstAccepted != 0 {
			t.Errorf("#%d: %+v %v", id, out, err)
		}
	}
}
