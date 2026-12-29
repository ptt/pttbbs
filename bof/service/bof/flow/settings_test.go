// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import (
	"errors"
	"strings"
	"testing"

	"bof/service/person/profile"
)

func passwordAllowed(username, plain string) bool { return len(plain) >= 4 && plain != username }

// setBBS keeps the password as it is.
type setBBS struct {
	*bbs
	password string
	bio      string
	saveErr  error
}

func (b *setBBS) CheckPassword(_, plain string) (bool, error) { return plain == b.password, nil }
func (b *setBBS) HashPassword(plain string) (string, string, error) {
	return "", "hash of " + plain, nil
}
func (b *setBBS) SetPassword(_ Actor, _, bhash string) error {
	b.log = append(b.log, "set "+bhash)
	return nil
}
func (b *setBBS) GenerateTotp(Actor) (TotpSecret, error) { return TotpSecret{Secret: "S"}, nil }
func (b *setBBS) UpdateTotp(_ Actor, token string, on bool) error {
	b.log = append(b.log, "totp "+token)
	return nil
}
func (b *setBBS) SaveSettings(Actor, *string, *bool) error { return b.saveErr }
func (b *setBBS) SetBio(_ Actor, bio string) error {
	b.bio = bio
	return nil
}
func (b *setBBS) CreateAccount(_ Actor, n NewAccount) (int, int, error) {
	b.log = append(b.log, "made "+n.BHash)
	return 7, 0, nil
}
func (b *setBBS) SaveProfile(int, string, profile.Profile) error { return nil }
func (b *setBBS) SetEmail(_ Actor, email string) error {
	b.log = append(b.log, "email "+email)
	return nil
}
func (b *setBBS) ReadRegFile(string) string { return "" }

func TestPasswords(t *testing.T) {
	a := Actor{Name: "alice", From: "1.2.3.4"}
	for _, c := range []struct {
		name string
		do   func(f *Flows) error
		err  string
		log  string
	}{
		{"changed", func(f *Flows) error { return f.ChangePassword(a, "old1", "new1", "new1") }, "",
			"set hash of new1,password alice "},
		{"wrong", func(f *Flows) error { return f.ChangePassword(a, "x", "new1", "new1") }, "incorrect_login", ""},
		{"no old one", func(f *Flows) error { return f.ChangePassword(a, "", "new1", "new1") }, "incorrect_login", ""},
		{"mismatch", func(f *Flows) error { return f.ChangePassword(a, "old1", "new1", "new2") }, "passwords_dont_match", ""},
		{"short", func(f *Flows) error { return f.ChangePassword(a, "old1", "new", "new") }, "invalid_password", ""},
		{"as the name", func(f *Flows) error { return f.ChangePassword(a, "old1", "alice", "alice") }, "invalid_password", ""},
		{"reset", func(f *Flows) error { return f.ResetPassword(a, "new1", "e@x") }, "",
			"set hash of new1,password alice e@x"},
		{"reset by nothing", func(f *Flows) error { return f.ResetPassword(a, "new1", "") }, "invalid_body_field", ""},
		{"by a tool", func(f *Flows) error { return f.SetPassword(a, "123") }, "", "set hash of 123"},
		{"2FA off", func(f *Flows) error { return f.UpdateTotp(a, "old1", "123456", false) }, "", "totp 123456"},
		{"2FA off, wrong", func(f *Flows) error { return f.UpdateTotp(a, "x", "123456", false) }, "incorrect_login", ""},
		{"2FA on", func(f *Flows) error { return f.UpdateTotp(a, "", "123456", true) }, "", "totp 123456"},
		{"secret, wrong", func(f *Flows) error { _, err := f.GenerateTotp(a, "x"); return err }, "incorrect_login", ""},
	} {
		b := &setBBS{bbs: &bbs{}, password: "old1"}
		err := c.do(&Flows{BBS: b, PasswordAllowed: passwordAllowed})
		if got := strings.Join(b.log, ","); (err == nil) != (c.err == "") || err != nil && AsError(err).Name != c.err || got != c.log {
			t.Errorf("%s: %v, did %q", c.name, err, got)
		}
	}
}

func TestSaveSettings(t *testing.T) {
	name, bio, long := "n", "b", strings.Repeat("x", maxBio+1)
	b := &setBBS{bbs: &bbs{}}
	f := &Flows{BBS: b, PasswordAllowed: passwordAllowed}
	if err := f.SaveSettings(Actor{Name: "a"}, Settings{Bio: &bio}); err != nil || b.bio != "b" {
		t.Error(err, b.bio)
	}
	b.bio, b.saveErr = "", errors.New("unknown")
	if err := f.SaveSettings(Actor{Name: "a"}, Settings{DisplayName: &name, Bio: &bio}); err == nil || b.bio != "" {
		t.Error(err, b.bio)
	}
	if err := f.SaveSettings(Actor{Name: "a"}, Settings{Bio: &long}); err == nil {
		t.Error("a bio too long was taken")
	}
}

func TestCreateAccountPassword(t *testing.T) {
	p := profile.Profile{Realname: "王小明", Career: "台大資工系", Address: "台北市大安區羅斯福路四段1號"}
	b := &setBBS{bbs: &bbs{}}
	f, a := &Flows{BBS: b, PasswordAllowed: passwordAllowed}, Actor{Name: "alice"}
	if _, _, err := f.CreateAccount(a, NewAccount{Password: "abc", Profile: p}); err == nil || AsError(err).Name != "invalid_password" {
		t.Error(err)
	}
	if _, _, err := f.CreateAccount(a, NewAccount{Password: "abcd", Profile: p, ContactEmail: "e@x"}); err != nil {
		t.Error(err)
	}
	if got := strings.Join(b.log, ","); got != "made hash of abcd,email e@x" {
		t.Error(got)
	}
}
