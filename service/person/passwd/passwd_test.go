// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package passwd

import (
	"bytes"
	"testing"

	"bof-site/big5uao"
)

func TestBuildRecord(t *testing.T) {
	rec, err := BuildRecord(UserSpec{
		UserID:       "anonymous",
		Email:        "non-exist@gmail.com",
		Nickname:     "匿名帳號",
		Realname:     "系統匿名帳號",
		Userlevel:    0o420,
		PasswordHash: "*",
		FirstLogin:   1700000000,
	})
	if err != nil {
		t.Fatalf("BuildRecord failed: %v", err)
	}
	if len(rec) != RecordSize {
		t.Fatalf("got len %d, want %d", len(rec), RecordSize)
	}
	f := Parse(rec)
	if f.UserID != "anonymous" {
		t.Errorf("UserID = %q, want anonymous", f.UserID)
	}
	if f.Userlevel != 0o420 {
		t.Errorf("Userlevel = %#o, want 0420", f.Userlevel)
	}
	if f.Firstlogin != 1700000000 {
		t.Errorf("Firstlogin = %d, want 1700000000", f.Firstlogin)
	}
	if string(f.Registration.Email) != "non-exist@gmail.com" {
		t.Errorf("Email = %q", string(f.Registration.Email))
	}
	if want := big5uao.Encode("匿名帳號"); !bytes.Equal(f.Settings.DisplayName, want) {
		t.Errorf("DisplayName = %x, want %x", []byte(f.Settings.DisplayName), want)
	}
	if want := big5uao.Encode("系統匿名帳號"); !bytes.Equal(f.Registration.Realname, want) {
		t.Errorf("Realname = %x, want %x", []byte(f.Registration.Realname), want)
	}
	if fhash := cstring(rec[offPwFhash : offPwFhash+lenPwFhash]); string(fhash) != "*" {
		t.Errorf("pw_fhash = %q, want *", string(fhash))
	}
	if bhash := cstring(rec[offPwBhash : offPwBhash+lenPwBhash]); string(bhash) != "*" {
		t.Errorf("pw_bhash = %q, want *", string(bhash))
	}

	if _, err := BuildRecord(UserSpec{UserID: ""}); err == nil {
		t.Error("expected error for empty userid")
	}
	if _, err := BuildRecord(UserSpec{UserID: "anonymous", FirstLogin: -1}); err == nil {
		t.Error("expected error for negative first_login")
	}
}
