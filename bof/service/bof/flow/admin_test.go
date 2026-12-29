// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import (
	"strings"
	"testing"
)

func (b *bbs) SetPerms(_ Actor, person string, set, clear uint32, reason string) (uint64, uint32, error) {
	b.log = append(b.log, "perms "+person+" "+reason)
	return 7, set &^ clear, nil
}
func (b *bbs) PurgePerson(_ Actor, person, reason string) error {
	b.log = append(b.log, "purge "+person+" "+reason)
	return nil
}
func (b *bbs) RemovePerson(_ Actor, person, reason string) error {
	b.log = append(b.log, "remove-person "+person+" "+reason)
	return nil
}
func (b *bbs) RestorePerson(_ Actor, person string) error {
	b.log = append(b.log, "restore-person "+person)
	return nil
}
func (b *bbs) RemoveBoard(_ Actor, board, reason string) error {
	b.log = append(b.log, "remove "+board+" "+reason)
	return nil
}
func (b *bbs) PasswordChanged(a Actor, byEmail string) error {
	b.log = append(b.log, "password "+a.Name+" "+byEmail)
	return nil
}

func TestAdminReasons(t *testing.T) {
	f, b, _ := setup()
	a := Actor{Name: "admin"}
	if _, _, err := f.SetPerms(a, "abc", 1, 0, " \n"); err == nil {
		t.Error("permissions without a reason")
	}
	if err := f.PurgePerson(a, "abc", ""); err == nil {
		t.Error("purged without a reason")
	}
	if len(b.log) != 0 {
		t.Errorf("done: %v", b.log)
	}
	if id, after, err := f.SetPerms(a, "abc", 3, 1, "a\nb"); err != nil || id != 7 || after != 2 {
		t.Errorf("%d %d %v", id, after, err)
	}
	if err := f.PurgePerson(a, "abc", "x"); err != nil {
		t.Error(err)
	}
	if err := f.RemoveCommunity(a, "Test", ""); err != nil {
		t.Error(err)
	}
	if err := f.PasswordChanged(a, "e@x"); err != nil {
		t.Error(err)
	}
	if got := strings.Join(b.log, ","); got != "perms abc a b,purge abc x,remove Test ,password admin e@x" {
		t.Error(got)
	}
}
