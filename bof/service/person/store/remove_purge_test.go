// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"bytes"
	"errors"
	"reflect"
	"testing"

	"bof/lib/flags"
)

func TestRemoveRestoreIdentical(t *testing.T) {
	s := open(t)

	in := &Account{
		Name:         "alice",
		Published:    1000,
		Userlevel:    flags.PersonNotBanned | flags.PersonAcceptedApplication,
		Role:         3,
		FHash:        Text("deshash"),
		BHash:        Text("$2a$10$bcrypthash"),
		Registration: Registration{Email: Text("alice@example.com"), Realname: Text("Alice Lin"), Address: Text("Taipei"), Career: Text("NTU"), Justify: Text("ok"), UAVersion: 2},
		Settings:     Settings{DisplayName: Text("Ali"), ShowNSFW: 1, UFlag: 0x55, Signature: 3},
		Extra:        Extra{MyAngel: Text("angel"), ExMailbox: 10, ChessEloRating: 1600},
		Counters:     Counters{Money: 999, Moderation: Moderation{Badpost: 1, VLCount: 2}, Activity: Activity{NumLoginDays: 50, NumPosts: 12, LastHost: "1.2.3.4"}},
	}
	p, err := s.CreateAccountFull(in, "alice@example.com", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetTOTP(p.ID, &TOTP{Secret: "JBSWY3DPEHPK3PXP"}, 1); err != nil {
		t.Fatal(err)
	}
	if err := s.SetVerification(p.ID, MethodSMS, "886912345678", 1100); err != nil {
		t.Fatal(err)
	}

	_, beforeAcct, err := s.GetAccount(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	beforeShm, err := s.ShmEntryOf(p.ID)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.Remove(p.ID, &Deletion{Kind: "REMOVE", By: 99, Reason: Text("temp")}); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if id, _ := s.ByName("alice"); id != 0 {
		t.Fatalf("ByName after Remove = %d, want 0", id)
	}
	if _, _, err := s.GetAccount(p.ID); !errors.Is(err, ErrDeleted) {
		t.Fatalf("GetAccount after Remove = %v, want ErrDeleted", err)
	}
	if got, _ := s.Get(p.ID); got.Deleted == 0 || got.Purged != 0 {
		t.Fatalf("Person after Remove = %+v", got)
	}
	// Userid stays reserved while removed.
	if _, err := s.CreateAccount("alice", 2000); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("CreateAccount with removed name = %v", err)
	}

	if _, err := s.RestoreRemoved(p.ID); err != nil {
		t.Fatalf("RestoreRemoved: %v", err)
	}
	if id, _ := s.ByName("alice"); id != p.ID {
		t.Fatalf("ByName after Restore = %d, want %d", id, p.ID)
	}
	_, afterAcct, err := s.GetAccount(p.ID)
	if err != nil {
		t.Fatalf("GetAccount after Restore: %v", err)
	}
	afterShm, err := s.ShmEntryOf(p.ID)
	if err != nil {
		t.Fatalf("ShmEntryOf after Restore: %v", err)
	}
	if !reflect.DeepEqual(beforeAcct, afterAcct) {
		t.Fatalf("account mismatch after remove->restore:\nbefore=%+v\nafter =%+v", beforeAcct, afterAcct)
	}
	if beforeShm != afterShm {
		t.Fatalf("SHM entry mismatch after remove->restore:\nbefore=%+v\nafter =%+v", beforeShm, afterShm)
	}
	if vs, _ := s.Verifications(p.ID); len(vs) != 1 || vs[0].Key != "886912345678" {
		t.Fatalf("verifications lost after remove->restore: %+v", vs)
	}
}

func TestPurgeWipesPIIAndUnbindsEmail(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	realname := "UniqueRealName9981"
	address := "UniqueAddress7742"
	email := "unique.pii.8821@example.com"
	phone := "886987654321"

	p, err := s.CreateAccountFull(&Account{
		Name:      "victim",
		Published: 1000,
		Userlevel: flags.PersonNotBanned,
		Registration: Registration{
			Email:    Text(email),
			Realname: Text(realname),
			Address:  Text(address),
			Career:   Text("UniqueCareer5511"),
		},
	}, email, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SubmitRegForm(p.ID, RegForm{Realname: realname, Career: "UniqueCareer5511", Address: address, Email: email}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetVerification(p.ID, MethodSMS, phone, 1050); err != nil {
		t.Fatal(err)
	}
	if err := s.NoteRegistration(p.ID, 0, flags.PersonAcceptedApplication, "ok", "approved"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetUnlocked(p.ID, 1100); err != nil {
		t.Fatal(err)
	}

	// Remove first, then Purge (verifies remove -> purge path too).
	if _, err := s.Remove(p.ID, &Deletion{Kind: "REMOVE", By: 1, Reason: Text("step1")}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Purge(p.ID, &Deletion{Kind: "PURGE", By: 1, Reason: Text("gdpr")}); err != nil {
		t.Fatalf("Purge after Remove: %v", err)
	}

	// Person metadata and name history remain; restore is refused.
	got, err := s.Get(p.ID)
	if err != nil || got.Deleted == 0 || got.Purged == 0 || got.Deletion.Kind != "PURGE" {
		t.Fatalf("Person after Purge: %+v %v", got, err)
	}
	if _, err := s.RestoreRemoved(p.ID); !errors.Is(err, ErrPurged) {
		t.Fatalf("RestoreRemoved after Purge = %v, want ErrPurged", err)
	}
	if err := s.EmailAvailable(email, 0); !errors.Is(err, ErrEmailBlocked) {
		t.Fatalf("EmailAvailable after Purge = %v, want ErrEmailBlocked", err)
	}
	if es, _ := s.Emails(p.ID); len(es) != 0 {
		t.Fatalf("emails after Purge: %v", es)
	}
	if us, _ := s.EmailUsers(email); len(us) != 0 {
		t.Fatalf("users of the email after Purge: %v", us)
	}

	// Scan EVERY key & value in core/ and history/: no other PII may remain.
	pii := [][]byte{[]byte(realname), []byte(address), []byte(phone)}
	for _, pair := range []struct {
		name string
		it   func() error
	}{
		{"core", func() error {
			it, err := s.db.NewIter(nil)
			if err != nil {
				return err
			}
			defer it.Close()
			for it.First(); it.Valid(); it.Next() {
				for _, needle := range pii {
					if bytes.Contains(it.Key(), needle) || bytes.Contains(it.Value(), needle) {
						t.Errorf("core/ still contains PII %q in key=%q val=%q", needle, it.Key(), it.Value())
					}
				}
			}
			return it.Error()
		}},
		{"history", func() error {
			it, err := s.hist.db.NewIter(nil)
			if err != nil {
				return err
			}
			defer it.Close()
			for it.First(); it.Valid(); it.Next() {
				for _, needle := range pii {
					if bytes.Contains(it.Key(), needle) || bytes.Contains(it.Value(), needle) {
						t.Errorf("history/ still contains PII %q in key=%q val=%q", needle, it.Key(), it.Value())
					}
				}
			}
			return it.Error()
		}},
	} {
		if err := pair.it(); err != nil {
			t.Fatalf("scan %s: %v", pair.name, err)
		}
	}
}

func TestPurgeCrashReplayHistory(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.CreateVerified("crashuser", 1000, "crash@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SubmitRegForm(p.ID, RegForm{Realname: "CrashReal", Career: "C", Address: "A"}); err != nil {
		t.Fatal(err)
	}
	if evs, _ := s.RegFormHistory(p.ID); len(evs) != 1 {
		t.Fatalf("expected 1 regform history, got %d", len(evs))
	}

	// Simulate history/ unavailable during Purge -> pending marker 'D'+id left in core/.
	s.DisableHistory()
	if _, _, err := s.Purge(p.ID, &Deletion{Kind: "PURGE"}); err != nil {
		t.Fatalf("Purge while history down: %v", err)
	}
	if !s.has(idKey('D', p.ID)) {
		t.Fatal("pending purge marker 'D' not left in core/")
	}
	s.Close()

	// Reopen: ReplayPendingPurges should wipe history/ and clear 'D'.
	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if s2.has(idKey('D', p.ID)) {
		t.Fatal("pending purge marker 'D' not cleared after replay")
	}
	if evs, err := s2.RegFormHistory(p.ID); err != nil || len(evs) != 0 {
		t.Fatalf("history not wiped after replay: %+v err=%v", evs, err)
	}
	if evs, err := s2.EmailEvents(p.ID); err != nil || len(evs) != 0 {
		t.Fatalf("email events not wiped after replay: %+v err=%v", evs, err)
	}
}

func TestAccountStateTransitions(t *testing.T) {
	s := open(t)
	if st, _, _, err := s.AccountState(0, "nobody"); err != nil || st != StateNone {
		t.Fatalf("none: %q %v", st, err)
	}
	p, err := s.CreateAccount("bob", 1234)
	if err != nil {
		t.Fatal(err)
	}
	if st, pid, pub, err := s.AccountState(0, "bob"); err != nil || st != StateActive || pid != p.ID || pub != 1234 {
		t.Fatalf("active: %q id=%d pub=%d err=%v", st, pid, pub, err)
	}
	if _, err := s.Remove(p.ID, &Deletion{Kind: "REMOVE"}); err != nil {
		t.Fatal(err)
	}
	if st, pid, pub, err := s.AccountState(0, "bob"); err != nil || st != StateRemoved || pid != p.ID || pub != 1234 {
		t.Fatalf("removed: %q id=%d pub=%d err=%v", st, pid, pub, err)
	}
	if _, err := s.RestoreRemoved(p.ID); err != nil {
		t.Fatal(err)
	}
	if st, _, _, err := s.AccountState(0, "bob"); err != nil || st != StateActive {
		t.Fatalf("restored: %q %v", st, err)
	}
	if _, _, err := s.Purge(p.ID, &Deletion{Kind: "PURGE"}); err != nil {
		t.Fatal(err)
	}
	if st, pid, _, err := s.AccountState(0, "bob"); err != nil || st != StatePurged || pid != p.ID {
		t.Fatalf("purged: %q id=%d err=%v", st, pid, err)
	}
}
