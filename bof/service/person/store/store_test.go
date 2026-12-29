// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	s.now = func() time.Time { return time.Unix(2000000000, 0) }
	return s
}

func TestAccountLifecycle(t *testing.T) {
	s := open(t)
	a, err := s.CreateAccount("Alice", 100, []byte("rec-a"))
	if err != nil {
		t.Fatal(err)
	}
	if a.ID != 1 {
		t.Fatalf("first id %d", a.ID)
	}
	if _, err := s.CreateAccount("alice", 200, nil); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("same name: %v", err)
	}
	if id, _ := s.ByName("ALICE"); id != a.ID {
		t.Fatalf("by name %d", id)
	}
	if rec, _ := s.Local(a.ID); string(rec) != "rec-a" {
		t.Fatalf("local %q", rec)
	}

	if _, err := s.Rename(a.ID, "Alicia"); err != nil {
		t.Fatal(err)
	}
	if id, _ := s.ByName("alice"); id != 0 {
		t.Fatalf("old name still %d", id)
	}

	// Names once had are never another account's, but its own again.
	if _, err := s.CreateAccount("alice", 200, nil); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("old name: %v", err)
	}
	b, err := s.CreateAccount("bob", 300, nil)
	if err != nil || b.ID != 2 {
		t.Fatalf("bob %+v %v", b, err)
	}
	if _, err := s.Rename(b.ID, "ALICE"); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("rename to old name of another: %v", err)
	}
	if taken, _ := s.NameTaken("alice", a.ID); taken {
		t.Fatal("own old name taken")
	}

	why := &Deletion{Kind: "VIOLATION", By: 9, Reason: Text("spam")}
	old, rec, err := s.Purge(a.ID, why)
	if err != nil || old.Name != "Alicia" || string(rec) != "rec-a" {
		t.Fatalf("purge %+v %q %v", old, rec, err)
	}
	p, _ := s.Get(a.ID)
	if p.Deleted == 0 || p.Deletion == nil || p.Deletion.Kind != "VIOLATION" ||
		string(p.Deletion.Reason) != "spam" || p.Deletion.By != 9 {
		t.Fatalf("not deleted: %+v", p)
	}
	if rec, _ := s.Local(a.ID); rec != nil {
		t.Fatal("local kept")
	}
	// Nor after it is deleted.
	if _, err := s.CreateAccount("Alicia", 400, nil); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("name of a deleted account: %v", err)
	}
	// A registration that could not be kept spends the ID, not the name.
	c, _ := s.CreateAccount("carol", 500, nil)
	if err := s.Abandon(c.ID); err != nil {
		t.Fatal(err)
	}
	if d, err := s.CreateAccount("carol", 600, nil); err != nil || d.ID != c.ID+1 {
		t.Fatalf("after abandon %+v %v", d, err)
	}
	if _, _, err := s.Purge(a.ID, nil); !errors.Is(err, ErrDeleted) {
		t.Fatalf("purge twice: %v", err)
	}
}

func TestAnonymousLegacy(t *testing.T) {
	s := open(t)
	if _, err := s.CreateAccount("someone", 70, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateAccount("other", 80, nil); err != nil {
		t.Fatal(err)
	}
	n1, _ := s.Anonymous("nick name")
	n2, _ := s.Anonymous("nick name")
	l1, _ := s.Legacy("OldOne")
	l2, _ := s.Legacy("oldone")
	if n1 == 0 || n1 != n2 || l1 == 0 || l1 != l2 || n1 == l1 {
		t.Fatalf("anonymous %d %d legacy %d %d", n1, n2, l1, l2)
	}
	var kinds []Kind
	s.Persons(func(p *Person) bool { kinds = append(kinds, p.Kind); return true })
	if len(kinds) != 4 || kinds[2] != KindAnonymous || kinds[3] != KindLegacy {
		t.Fatalf("persons %v", kinds)
	}
}

func TestReopen(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.CreateAccount("a", 1, nil)
	s.Close()
	if s, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if next, _ := s.NextID(); next != 2 {
		t.Fatalf("next %d", next)
	}
}

func TestNameHistory(t *testing.T) {
	s := open(t)
	clock := int64(2000000000)
	s.now = func() time.Time { return time.Unix(clock, 0) }
	a, _ := s.CreateAccount("neo", 1900000000, nil)
	clock += 100
	s.Rename(a.ID, "TheOne")
	clock += 100
	// As .PASSWDS of before may have it: given again.
	b, _ := s.ImportAccount("neo", uint32(clock), nil)
	clock += 100
	s.Purge(b.ID, nil)

	uses, err := s.NameHistory("NEO")
	if err != nil || len(uses) != 2 {
		t.Fatalf("history %+v %v", uses, err)
	}
	if uses[0].ID != a.ID || uses[0].Since != 1900000000 || uses[0].Until != 2000000100 {
		t.Fatalf("first %+v", uses[0])
	}
	if uses[1].ID != b.ID || uses[1].Until != 2000000300 {
		t.Fatalf("second %+v", uses[1])
	}
	for _, c := range []struct {
		t    int64
		want uint32
	}{{1800000000, 0}, {1950000000, a.ID}, {2000000150, 0}, {2000000250, b.ID}, {2000000400, 0}} {
		if got, _ := s.WhoHad("neo", c.t); got != c.want {
			t.Errorf("WhoHad(neo, %d) = %d, want %d", c.t, got, c.want)
		}
	}
	if got, _ := s.WhoHad("theone", 2000000500); got != a.ID {
		t.Errorf("WhoHad(theone) = %d", got)
	}
}

func TestRegistrations(t *testing.T) {
	s := open(t)
	s.AddRegistration(100, 1, "1.1.1.1")
	s.AddRegistration(200, 2, "1.1.1.1")
	s.AddRegistration(300, 3, "2.2.2.2")
	if all, ip, _ := s.Registrations(150, "1.1.1.1"); all != 2 || ip != 1 {
		t.Fatalf("since 150: %d %d", all, ip)
	}
	s.PruneRegistrations(250)
	if all, _, _ := s.Registrations(0, ""); all != 1 {
		t.Fatalf("after prune: %d", all)
	}
}

func TestMoney(t *testing.T) {
	s := open(t)
	a, _ := s.CreateAccount("rich", 1, nil)
	if _, ok, _ := s.Money(a.ID); ok {
		t.Fatal("balance before any")
	}
	s.SetMoney(a.ID, 100)
	if old, now, err := s.AddMoney(a.ID, -30, false); err != nil || old != 100 || now != 70 {
		t.Fatalf("debit %d %d %v", old, now, err)
	}
	if _, now, err := s.AddMoney(a.ID, -100, false); !errors.Is(err, ErrInsufficient) || now != 70 {
		t.Fatalf("short debit %d %v", now, err)
	}
	if _, now, _ := s.AddMoney(a.ID, -100, true); now != 0 {
		t.Fatalf("clamped %d", now)
	}
	s.Purge(a.ID, nil)
	if _, ok, _ := s.Money(a.ID); ok {
		t.Fatal("balance kept after purge")
	}
}

func TestAdjust(t *testing.T) {
	s := open(t)
	a, _ := s.CreateAccount("bad", 1, nil)
	from := &Counters{Money: 100, Moderation: Moderation{Badpost: 2}, Activity: Activity{NumPosts: 10, NumLoginDays: 5}}
	// A bad post and its fine at once.
	adj := &Adjustment{Money: -50, Badpost: 1, NumPosts: -1}
	now := int64(2000000000)
	adj.Set.TimeRemoveBadpost = &now
	c, err := s.Adjust(a.ID, adj, from)
	if err != nil || c.Money != 50 || c.Badpost != 3 || c.NumPosts != 9 || c.NumLoginDays != 5 || c.TimeRemoveBadpost != now {
		t.Fatalf("adjust %+v %v", c, err)
	}
	// Too large a fine changes nothing, not even the bad post.
	if _, err := s.Adjust(a.ID, &Adjustment{Money: -500, Badpost: 1}, nil); !errors.Is(err, ErrInsufficient) {
		t.Fatalf("short fine: %v", err)
	}
	c, _ = s.Counters(a.ID, nil)
	if c.Badpost != 3 || c.Money != 50 {
		t.Fatalf("after short %+v", c)
	}
	// Counters stay in range; from is used only the first time.
	c, _ = s.Adjust(a.ID, &Adjustment{Badpost: 1000, NumPosts: -100}, &Counters{Money: 9999})
	if c.Badpost != 255 || c.NumPosts != 0 || c.Money != 50 {
		t.Fatalf("range %+v", c)
	}
}

func TestRegistrationText(t *testing.T) {
	s := open(t)
	e := Text("a\u4e2d@b")
	r, b, a, err := s.ChangeRegistration(7, &RegistrationChange{Email: &e, Clear: 010}, &Registration{Realname: Text("\u5433")}, 011)
	if err != nil || b != 011 || a != 001 {
		t.Fatalf("change %o %o %v", b, a, err)
	}
	got, _ := s.Registration(7, nil)
	if string(got.Email) != string(e) || string(got.Realname) != "\u5433" || string(r.Email) != string(e) {
		t.Fatalf("round trip %q %q", got.Email, got.Realname)
	}
}

func TestLayoutDropsLedger(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.db.Set(append(idKey('L', 1), 0, 0, 0, 0), []byte("old"), nil)
	s.db.Set(idKey('l', 1), []byte{localVersion, 'x'}, nil)
	s.db.Set(append(idKey('u', 5), 0, 0, 0, 1), []byte{0, 0, 0, 1}, nil)
	s.db.Set([]byte{'v'}, []byte{2, 0, 0, 0}, nil)
	s.Close()
	if _, err = Open(dir); err != ErrLayoutBig5 {
		t.Fatal(err)
	}
	if _, err = ConvertUTF8(dir, func([]byte) *Account { return &Account{} }); err != nil {
		t.Fatal(err)
	}
	if s, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, closer, err := s.db.Get(append(idKey('L', 1), 0, 0, 0, 0)); err == nil {
		closer.Close()
		t.Fatal("ledger kept")
	}
	if rec, _ := s.Local(1); rec != nil {
		t.Fatal("record of layout 2 kept")
	}
	// Who held the slots stays until the import has written it down.
	var got []uint32
	s.SlotHistory(func(slot, fl, id uint32) { got = append(got, slot, fl, id) })
	if fmt.Sprint(got) != "[5 1 1]" {
		t.Fatalf("slot history %v", got)
	}
	if err := s.DropSlotHistory(); err != nil {
		t.Fatal(err)
	}
	got = nil
	s.SlotHistory(func(slot, fl, id uint32) { got = append(got, slot) })
	if got != nil {
		t.Fatal("slot history kept")
	}
}

func TestImported(t *testing.T) {
	s := open(t)
	if ok, err := s.Imported(); ok || err != nil {
		t.Fatalf("new %v %v", ok, err)
	}
	s.SetImported()
	if ok, _ := s.Imported(); !ok {
		t.Fatal("not marked")
	}
}

func TestAdjustMoneyBeforeZero(t *testing.T) {
	s := open(t)
	a, _ := s.CreateAccount("poor", 1, nil)
	c, err := s.Adjust(a.ID, &Adjustment{Money: 5}, &Counters{})
	if err != nil || c.MoneyBefore == nil || *c.MoneyBefore != 0 || c.Money != 5 {
		t.Fatalf("adjust %+v %v", c, err)
	}
}

func TestTransfer(t *testing.T) {
	s := open(t)
	a, _ := s.CreateAccount("payer", 1, nil)
	b, _ := s.CreateAccount("bob", 1, nil)
	c, _ := s.CreateAccount("carol", 1, nil)
	s.SetMoney(a.ID, 100)
	if _, _, err := s.Transfer(a.ID, 101, []uint32{b.ID}, 90); !errors.Is(err, ErrInsufficient) {
		t.Fatalf("short: %v", err)
	}
	before, after, err := s.Transfer(a.ID, 100, []uint32{b.ID, c.ID, b.ID}, 45)
	if err != nil || before[0] != 100 || after[0] != 0 || after[3] != 90 || before[3] != 45 {
		t.Fatalf("transfer %v %v %v", before, after, err)
	}
	if m, _, _ := s.Money(b.ID); m != 90 {
		t.Fatalf("bob %d", m)
	}
	if m, _, _ := s.Money(c.ID); m != 45 {
		t.Fatalf("carol %d", m)
	}
}

func TestNormalizeEmail(t *testing.T) {
	for in, want := range map[string]string{
		" A.B+x@GMail.com ":     "ab@gmail.com",
		"a.b@googlemail.com":    "ab@gmail.com",
		"First.Last@NTU.edu.tw": "first.last@ntu.edu.tw",
		"x":                     "",
		"@gmail.com":            "",
		"+tag@gmail.com":        "",
		"a b@example.com":       "",
	} {
		if got := NormalizeEmail(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestEmailOneAccount(t *testing.T) {
	s := open(t)
	a, err := s.CreateVerified("a", 1, "me@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateVerified("b", 2, "ME@example.com"); !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("taken: %v", err)
	}
	// The refused registration took neither an ID nor the name.
	if b, err := s.CreateVerified("b", 2, ""); err != nil || b.ID != a.ID+1 {
		t.Fatalf("b %+v %v", b, err)
	}
	if err := s.UseEmail("me@example.com", a.ID); err != nil {
		t.Fatalf("own again: %v", err)
	}
	s.Purge(a.ID, nil)
	if err := s.EmailAvailable("me@example.com", 0); !errors.Is(err, ErrEmailBlocked) {
		t.Fatalf("after delete: %v", err)
	}
}

// An email may serve EmailMaxAccounts accounts; those of a deleted one are
// blocked, but kept by the others; every account that ever verified one
// is listed, even after it changed its email.
func TestEmailMaxAccounts(t *testing.T) {
	s := open(t)
	s.EmailMaxAccounts = 2
	a, _ := s.CreateVerified("a", 1, "x@example.com")
	b, err := s.CreateVerified("b", 2, "X@example.com")
	if err != nil {
		t.Fatalf("second: %v", err)
	}
	if _, err := s.CreateVerified("c", 3, "x@example.com"); !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("third: %v", err)
	}
	c, _ := s.CreateVerified("c", 3, "c@example.com")
	if err := s.UseEmail("c2@example.com", c.ID); err != nil {
		t.Fatal(err)
	}
	us, _ := s.EmailUsers("c@example.com")
	if len(us) != 1 || us[0].ID != c.ID {
		t.Fatalf("history of c %+v", us)
	}
	if us, _ := s.EmailUsers("x@example.com"); len(us) != 2 || us[0].ID != a.ID || us[1].ID != b.ID {
		t.Fatalf("users %+v", us)
	}
	s.Purge(a.ID, nil)
	if err := s.EmailAvailable("x@example.com", c.ID); !errors.Is(err, ErrEmailBlocked) {
		t.Fatalf("of a deleted account: %v", err)
	}
	if err := s.EmailAvailable("x@example.com", b.ID); err != nil {
		t.Fatalf("kept by the other: %v", err)
	}
}

// Names that look like another account's (now or before) are refused, but
// not one's own; the names kept before are indexed once.
func TestLookAlikeNames(t *testing.T) {
	s := open(t)
	a, err := s.CreateAccount("Hello", 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"he1lo", "HEIL0", "heLLo"} {
		if _, err := s.CreateAccount(n, 200, nil); !errors.Is(err, ErrNameAmbiguous) && !errors.Is(err, ErrNameTaken) {
			t.Fatalf("%s: %v", n, err)
		}
	}
	if _, err := s.CreateAccount("he1lo", 200, nil); !errors.Is(err, ErrNameAmbiguous) {
		t.Fatalf("look-alike: %v", err)
	}
	if !errors.Is(ErrNameAmbiguous, ErrNameTaken) {
		t.Fatal("ambiguous is not taken")
	}
	if Skeleton("S2o1Il5Z0") != "szolllszo" {
		t.Fatalf("skeleton %q", Skeleton("S2o1Il5Z0"))
	}
	// Its own look-alike is fine, and an old name stays its own.
	if _, err := s.Rename(a.ID, "He1lo"); err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateAccount("bob", 300, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Rename(b.ID, "heii0"); !errors.Is(err, ErrNameAmbiguous) {
		t.Fatalf("rename to a look-alike of an old name: %v", err)
	}
	if err := s.NameRefused("b0b", b.ID); err != nil {
		t.Fatalf("own look-alike: %v", err)
	}
	// A sysop may let one look alike, but not take another's name.
	if _, err := s.RenameWith(b.ID, "hello", RenameOptions{Lookalike: true}); !errors.Is(err, ErrNameTaken) || errors.Is(err, ErrNameAmbiguous) {
		t.Fatalf("lookalike to an old name of another: %v", err)
	}
	if _, err := s.RenameWith(b.ID, "heii0", RenameOptions{Lookalike: true}); err != nil {
		t.Fatalf("lookalike allowed: %v", err)
	}
	if _, err := s.Rename(b.ID, "bob"); err != nil {
		t.Fatal(err)
	}
	// An index made before: dropped and made again from the names.
	if err := s.db.DeleteRange([]byte{'K'}, []byte{'L'}, nil); err != nil {
		t.Fatal(err)
	}
	s.db.Delete([]byte{'k'}, nil)
	if done, _ := s.SkeletonsIndexed(); done {
		t.Fatal("indexed")
	}
	if n, err := s.IndexSkeletons(); err != nil || n != 4 {
		t.Fatalf("index %d %v", n, err)
	}
	if err := s.NameRefused("b0b", 0); !errors.Is(err, ErrNameAmbiguous) {
		t.Fatalf("after index: %v", err)
	}
}

// Verifications: one key a method, found by key, deleted accounts told;
// regmaild's emails are imported once, the first holder keeping one.
func TestVerifications(t *testing.T) {
	s := open(t)
	a, _ := s.CreateAccount("alice", 100, nil)
	b, _ := s.CreateAccount("bob", 200, nil)
	if err := s.SetVerification(a.ID, MethodEmail, "a@x.org", 10); err != nil {
		t.Fatal(err)
	}
	if err := s.SetVerification(a.ID, MethodSMS, "886912345678", 0); err != nil {
		t.Fatal(err)
	}
	if err := s.SetVerification(a.ID, MethodEmail, "a2@x.org", 20); err != nil {
		t.Fatal(err)
	}
	vs, _ := s.Verifications(a.ID)
	if len(vs) != 2 || vs[0].Key != "a2@x.org" || vs[0].Time != 20 || vs[1].Method != MethodSMS {
		t.Fatalf("verifications %+v", vs)
	}
	if by, _ := s.VerifiedBy(MethodEmail, "a@x.org"); len(by) != 0 {
		t.Fatalf("old key still found %+v", by)
	}
	s.SetVerification(b.ID, MethodSMS, "886912345678", 0)
	s.Purge(a.ID, nil)
	by, _ := s.VerifiedBy(MethodSMS, "886912345678")
	if len(by) != 2 || !by[0].Deleted || by[1].Deleted {
		t.Fatalf("by phone %+v", by)
	}
	if err := s.SetVerification(b.ID, MethodSMS, "", 0); err != nil {
		t.Fatal(err)
	}
	if vs, _ := s.Verifications(b.ID); len(vs) != 0 {
		t.Fatalf("not forgotten %+v", vs)
	}
	if err := s.SetVerification(b.ID, MethodEmail, "bad key", 0); !errors.Is(err, ErrBadVerification) {
		t.Fatalf("bad key: %v", err)
	}

	if n, err := s.ImportEmail("Shared@X.org", b.ID); err != nil || !n {
		t.Fatalf("import %v %v", n, err)
	}
	c, _ := s.CreateAccount("carol", 300, nil)
	if n, _ := s.ImportEmail("shared@x.org", c.ID); n {
		t.Fatal("second holder took it")
	}
	if err := s.EmailAvailable("shared@x.org", c.ID); err != nil {
		t.Fatalf("shared before: %v", err)
	}
	if n, _ := s.ImportEmail("gone@x.org", 0); !n {
		t.Fatal("unknown holder not blocked")
	}
	if err := s.EmailAvailable("gone@x.org", c.ID); !errors.Is(err, ErrEmailBlocked) {
		t.Fatalf("blocked: %v", err)
	}
	if n, _ := s.ImportVerification(c.ID, MethodEmail, "c@x.org", 5); !n {
		t.Fatal("verification not imported")
	}
	if n, _ := s.ImportVerification(c.ID, MethodEmail, "c2@x.org", 6); n {
		t.Fatal("imported over one")
	}
}

// A sysop may give up the old name when renaming: others may take it then
// (and look like it); its history stays, marked.
func TestRenameRelease(t *testing.T) {
	s := open(t)
	a, _ := s.CreateAccount("oldname", 100, nil)
	if _, err := s.RenameWith(a.ID, "newname", RenameOptions{Release: true}); err != nil {
		t.Fatal(err)
	}
	uses, _ := s.NameHistory("oldname")
	if len(uses) != 1 || !uses[0].Released || uses[0].Until == 0 {
		t.Fatalf("history %+v", uses)
	}
	if err := s.NameRefused("o1dname", 0); err != nil {
		t.Fatalf("look-alike of a released name: %v", err)
	}
	b, err := s.CreateAccount("OldName", 200, nil)
	if err != nil {
		t.Fatalf("released name not free: %v", err)
	}
	// Not released: kept for good.
	if _, err := s.Rename(b.ID, "bname"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateAccount("oldname", 300, nil); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("name kept: %v", err)
	}
	s.db.DeleteRange([]byte{'K'}, []byte{'L'}, nil)
	s.db.Delete([]byte{'k'}, nil)
	if n, _ := s.IndexSkeletons(); n != 3 {
		t.Fatalf("indexed %d, released ones skipped", n)
	}
}
