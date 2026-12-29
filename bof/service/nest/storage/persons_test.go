// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"fmt"
	"testing"

	"bof/service/nest/model"
)

func TestPersons(t *testing.T) {
	dir := t.TempDir()
	reg, err := OpenCommunityRegistry(dir)
	if err != nil {
		t.Fatal(err)
	}
	alice := model.MakePersonID(5, 1600000000)
	newAlice := model.MakePersonID(5, 1700000000) // the slot and the userid taken again

	// Without a lookup, a person goes by the name it is shown with.
	a, err := reg.Person(alice, "alice")
	if err != nil || a.Name != "alice" || a.User != alice || a.Deleted {
		t.Fatalf("Person(alice) = %+v, %v", a, err)
	}
	if again, _ := reg.Person(alice, "whatever"); again.ID != a.ID {
		t.Fatalf("the same account got another person: %+v", again)
	}

	accounts := map[model.PersonID][2]string{newAlice: {"Alice", "new nick"}}
	reg.SetPersonLookup(func(user model.PersonID) (string, string, bool) {
		acc, ok := accounts[user]
		return acc[0], acc[1], ok
	})
	// The old account is gone (checked as it was never checked before).
	if a, _ = reg.Person(alice, "alice"); !a.Deleted {
		t.Fatalf("person of a gone account not deleted: %+v", a)
	}
	b, err := reg.Person(newAlice, "alice")
	if err != nil || b.ID == a.ID || b.Name != "Alice" || b.DisplayName != "new nick" || b.Deleted {
		t.Fatalf("Person(new alice) = %+v, %v", b, err)
	}

	// Legacy and anonymous persons have no account.
	legacy, err := reg.Person(0, "bob")
	if err != nil || !legacy.Deleted || legacy.User != 0 {
		t.Fatalf("Person(0, bob) = %+v, %v", legacy, err)
	}
	// Invalid BBS userids mark untrackable senders, not deleted accounts.
	ext, err := reg.Person(0, "Anonymous.")
	if err != nil || ext.Deleted || ext.User != 0 {
		t.Fatalf("Person(0, Anonymous.) = %+v, %v", ext, err)
	}
	sysBracket, err := reg.Person(0, "[歷史老師]")
	if err != nil || sysBracket.Deleted || sysBracket.User != 0 {
		t.Fatalf("Person(0, [歷史老師]) = %+v, %v", sysBracket, err)
	}
	sysUTF8, err := reg.Person(0, "小天使系統")
	if err != nil || sysUTF8.Deleted || sysUTF8.User != 0 {
		t.Fatalf("Person(0, 小天使系統) = %+v, %v", sysUTF8, err)
	}
	anon, err := reg.AnonymousPerson("路人")
	if err != nil || anon.Name != fmt.Sprintf("anon%d", anon.ID) || anon.DisplayName != "路人" || anon.User != 0 {
		t.Fatalf("AnonymousPerson = %+v, %v", anon, err)
	}
	if again, _ := reg.AnonymousPerson("路人"); again.ID != anon.ID {
		t.Fatalf("the same nickname got another person")
	}
	reg.Close()

	// Everything is kept, the accounts (local_user) included.
	if reg, err = OpenCommunityRegistry(dir); err != nil {
		t.Fatal(err)
	}
	defer reg.Close()
	for _, want := range []model.Person{a, b, legacy, ext, sysBracket, sysUTF8, anon} {
		got, ok := reg.GetPerson(want.ID)
		if !ok || got.Name != want.Name || got.User != want.User || got.Deleted != want.Deleted || got.Anonymous != want.Anonymous {
			t.Errorf("person %d after reopening = %+v, want %+v", want.ID, got, want)
		}
	}
	if got, _ := reg.Person(newAlice, ""); got.ID != b.ID {
		t.Fatalf("account not mapped to its person after reopening: %+v", got)
	}
}

// fakePersonIDs numbers persons from 1000, as person.svc would.
type fakePersonIDs struct {
	next  int64
	known map[string]int64
}

func (f *fakePersonIDs) get(key string) (int64, error) {
	if id, ok := f.known[key]; ok {
		return id, nil
	}
	f.next++
	f.known[key] = f.next
	return f.next, nil
}

func (f *fakePersonIDs) Account(user model.PersonID, name string) (int64, error) {
	return f.get(fmt.Sprintf("u%d", uint64(user)))
}
func (f *fakePersonIDs) Anonymous(nick string) (int64, error) { return f.get("a" + nick) }
func (f *fakePersonIDs) Legacy(name string) (int64, error)    { return f.get("g" + name) }

func TestPersonIDsFromPersonSvc(t *testing.T) {
	dir := t.TempDir()
	reg, err := OpenCommunityRegistry(dir)
	if err != nil {
		t.Fatal(err)
	}
	alice := model.MakePersonID(5, 1600000000)
	old, _ := reg.Person(alice, "alice")
	if old.ID != 1 {
		t.Fatalf("own numbering: %+v", old)
	}

	ids := &fakePersonIDs{next: 999, known: map[string]int64{}}
	if err := reg.SetPersonIDs(ids); err != nil {
		t.Fatal(err)
	}
	if _, ok := reg.GetPerson(old.ID); ok {
		t.Fatal("person numbered by nest.svc kept")
	}
	a, err := reg.Person(alice, "alice")
	if err != nil || a.ID != 1000 || a.User != alice {
		t.Fatalf("Person(alice) = %+v, %v", a, err)
	}
	n, _ := reg.AnonymousPerson("anon nick")
	l, _ := reg.Person(0, "olduser")
	if n.ID != 1001 || n.Name != "anon1001" || l.ID != 1002 || !l.Deleted {
		t.Fatalf("anonymous %+v legacy %+v", n, l)
	}

	// Kept across a restart, and not dropped by setting person.svc again.
	reg.Close()
	if reg, err = OpenCommunityRegistry(dir); err != nil {
		t.Fatal(err)
	}
	defer reg.Close()
	if err := reg.SetPersonIDs(ids); err != nil {
		t.Fatal(err)
	}
	if p, ok := reg.GetPerson(1000); !ok || p.Name != "alice" {
		t.Fatalf("after restart: %+v %v", p, ok)
	}
	// Back to its own numbering: the persons of person.svc are dropped.
	if err := reg.SetPersonIDs(nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := reg.GetPerson(1000); ok {
		t.Fatal("person of person.svc kept")
	}
}
