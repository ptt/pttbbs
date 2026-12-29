// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"bof/siteapi"
)

func TestConvertV7(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Seed a layout 6 database: 'l', 'r', 'o', 'w', '$', 'h', 'q', 'j', and colliding 'F'.
	put := func(k []byte, v []byte) { s.db.Set(k, v, nil) }
	put(idKey('p', 1), []byte(`{"id":1,"name":"alice","bbs_kind":0,"bbs_firstlogin":100,"published":100}`))
	put(idKey('l', 1), append([]byte{localVersion}, []byte("rec1")...))
	put(idKey('r', 1), []byte(`{"email":"a@example.com","bbs_realname":"Alice"}`))
	put(idKey('o', 1), []byte(`{"display_name":"Ali","show_nsfw":1}`))
	put(idKey('w', 1), []byte(`{"userlevel":7,"bbs_role":2,"u_2fa":1}`))
	put(idKey('$', 1), binary.BigEndian.AppendUint64(nil, 500))
	put(idKey('z', 1), []byte(`{"totp_2fa_secret":"JBSWY3DPEHPK3PXP"}`))
	put(idKey('F', 1), []byte(`{"id":1,"person_id":1,"status":"pending","bbs_realname":"Alice","submitted_at":150}`))
	// Old email-users index under 'F' norm 0 id.
	put(u32(append(append([]byte{'F'}, "a@example.com"...), 0), 1), u64(nil, 100))
	put(u32(u64(idKey('h', 1), 150), 1), []byte(`{"time":150,"action":"submit","app_id":1}`))
	put(u32(u64(idKey('q', 1), 100), 1), []byte(`{"time":100,"email":"a@example.com","kind":"verify"}`))
	put(u32(u64(idKey('j', 1), 100), 1), []byte(`{"time":100,"accepted":true,"why":"init"}`))
	put(nameKey('n', "alice"), u32(nil, 1))
	put([]byte{'s'}, u32(nil, 2))
	if err := s.setLayout(layoutV6); err != nil {
		t.Fatal(err)
	}
	s.Close()
	// Remove empty history/ created by Open so we test convertV7 creating it fresh.
	os.RemoveAll(filepath.Join(dir, "history"))

	if _, err := Open(dir); err != ErrLayoutV6 {
		t.Fatalf("layout 6 opened: %v", err)
	}

	parse := func(rec []byte) *Account {
		return &Account{
			ID: 1, Name: "alice", Published: 100,
			FHash: Text("deshash"), BHash: Text("$2a$10$bcrypthash"),
			Userlevel: 1, // stale in 'l', overridden by 'w'
			Counters:  Counters{Money: 10, Activity: Activity{NumLoginDays: 42}},
		}
	}
	verify := func(id uint32, oldRec []byte, a *Account, hadRow map[byte]bool) ([]string, error) {
		if id != 1 || string(a.FHash) != "deshash" || a.Userlevel != 7 || a.Money != 500 || a.NumLoginDays != 42 {
			t.Fatalf("unexpected account in verify: %+v", a)
		}
		if !hadRow['w'] || !hadRow['$'] || !hadRow['r'] || !hadRow['o'] {
			t.Fatalf("missing hadRow flags: %+v", hadRow)
		}
		return []string{"stale_l:w"}, nil
	}

	rep, err := convertV7(dir, parse, verify)
	if err != nil {
		t.Fatalf("convertV7: %v", err)
	}
	if rep.Accounts != 1 || rep.Verified != 1 || rep.EmailUsers != 1 || rep.HistoryKeys != 3 || rep.DiffCounts["stale_l:w"] != 1 {
		t.Fatalf("unexpected report: %+v", rep)
	}
	if _, err := convertV7(dir, parse, verify); err == nil {
		t.Fatal("converted twice")
	}

	// Simulate crash between renames: move core -> core.v7 and history -> history.v7.
	core, tmpCore := filepath.Join(dir, "core"), filepath.Join(dir, v7CoreTmp)
	hist, tmpHist := filepath.Join(dir, "history"), filepath.Join(dir, v7HistTmp)
	if err := os.Rename(core, tmpCore); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(hist, tmpHist); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir); err == nil {
		t.Fatal("opened an unfinished conversion")
	}
	if err := Upgrade(dir, parse, verify, t.Logf); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if err := Upgrade(dir, parse, verify, t.Logf); err != nil {
		t.Fatalf("up to date: %v", err)
	}

	s, err = Open(dir)
	if err != nil {
		t.Fatalf("Open v7: %v", err)
	}
	defer s.Close()
	_, a, err := s.GetAccount(1)
	if err != nil {
		t.Fatalf("GetAccount: %v", err)
	}
	if string(a.FHash) != "deshash" || string(a.BHash) != "$2a$10$bcrypthash" ||
		a.Userlevel != 7 || a.Role != 2 || a.TwoFA != 1 || a.Money != 500 ||
		a.NumLoginDays != 42 || string(a.DisplayName) != "Ali" || a.ShowNSFW != 1 {
		t.Fatalf("GetAccount mismatch: %+v", a)
	}
	if totp, ok, err := s.TOTP(1); err != nil || !ok || totp.Secret != "JBSWY3DPEHPK3PXP" {
		t.Fatalf("TOTP: %+v ok=%v err=%v", totp, ok, err)
	}
	if users, err := s.EmailUsers("a@example.com"); err != nil || len(users) != 1 || users[0].ID != 1 {
		t.Fatalf("EmailUsers: %+v err=%v", users, err)
	}
	if rf, err := s.GetRegForm(1); err != nil || rf.ID != 1 {
		t.Fatalf("GetRegForm: %+v err=%v", rf, err)
	}
	if h, err := s.RegFormHistory(1); err != nil || len(h) != 1 {
		t.Fatalf("RegFormHistory: %+v err=%v", h, err)
	}
	if q, err := s.EmailEvents(1); err != nil || len(q) != 1 {
		t.Fatalf("EmailEvents: %+v err=%v", q, err)
	}
	if j, err := s.RegEvents(1); err != nil || len(j) != 1 {
		t.Fatalf("RegEvents: %+v err=%v", j, err)
	}
}

func legacy(s string) Text {
	t, _ := siteapi.Legacy.EscapeContent([]byte(s))
	return t
}
