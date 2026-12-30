// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import (
	"fmt"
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
func (b *bbs) AdminSetEmail(_ Actor, person, email, reason string) error {
	b.log = append(b.log, "email "+person+" "+email+" "+reason)
	return nil
}
func (b *bbs) AdminAdjust(_ Actor, person string, days, posts *int, reason string) error {
	b.log = append(b.log, "adjust "+person+" "+reason)
	return nil
}
func (b *bbs) AdminDisable2FA(_ Actor, person, reason string) error {
	b.log = append(b.log, "disable2fa "+person+" "+reason)
	return nil
}
func (b *bbs) AdminResetPassword(_ Actor, person, _, _ string, _ []string) error {
	b.log = append(b.log, "resetpw "+person)
	return nil
}
func (b *bbs) ViolateLaw(_ Actor, person, reason string, kill bool) error {
	b.log = append(b.log, fmt.Sprintf("violate %s %s %v", person, reason, kill))
	return nil
}
func (b *bbs) VerifySearch(_ Actor, _ string) (VerifySearchResult, error) {
	return VerifySearchResult{}, nil
}
func (b *bbs) SearchUsers(_ Actor, _ string, _ bool, _ int) ([]UserSearchEntry, error) {
	return nil, nil
}
func (b *bbs) HidePost(_ Actor, _ int32, hidden bool, reason string) error {
	b.log = append(b.log, "hide "+reason)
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

func TestAccountTools(t *testing.T) {
	f, b, _ := setup()
	a, days, bad := Actor{Name: "admin"}, 3, -1
	for name, err := range map[string]error{
		"no email":         f.AdminSetEmail(a, "abc", "x", "why"),
		"email, no reason": f.AdminSetEmail(a, "abc", "a@x", " "),
		"nothing to set":   f.AdminAdjust(a, "abc", nil, nil, "why"),
		"negative":         f.AdminAdjust(a, "abc", &bad, nil, "why"),
		"two witnesses":    f.AdminResetPassword(a, "abc", "secret12", []string{"b", "c"}),
		"same witness":     f.AdminResetPassword(a, "abc", "secret12", []string{"b", "c", "B"}),
		"2FA, no reason":   f.AdminDisable2FA(a, "abc", ""),
		"no such action":   f.ViolateLaw(a, "abc", "", "why"),
		"ticket, no why":   f.ViolateLaw(a, "abc", "ticket", "\n"),
		"hide, no reason":  f.HidePost(a, 1, true, " "),
	} {
		if err == nil {
			t.Errorf("%s: allowed", name)
		}
	}
	if len(b.log) != 0 {
		t.Errorf("done: %v", b.log)
	}
	for _, err := range []error{
		f.AdminSetEmail(a, "abc", " a@x ", "why"), f.AdminAdjust(a, "abc", &days, nil, "why"),
		f.ViolateLaw(a, "abc", "ticket", "why"), f.ViolateLaw(a, "abc", "kill", "why"), f.HidePost(a, 1, false, ""),
	} {
		if err != nil {
			t.Error(err)
		}
	}
	if got := strings.Join(b.log, ","); got != "email abc a@x why,adjust abc why,violate abc why false,violate abc why true,hide " {
		t.Error(got)
	}
}
