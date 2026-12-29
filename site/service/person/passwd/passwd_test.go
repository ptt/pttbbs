// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package passwd

import (
	"bytes"
	"reflect"
	"testing"

	"bof/lib/wire"
	"bof/service/person/store"
)

func TestUserSpec(t *testing.T) {
	a, err := (&UserSpec{
		UserID:       "anonymous",
		Email:        "non-exist@gmail.com",
		Nickname:     "匿名帳號",
		Realname:     "系統匿名帳號",
		Userlevel:    0o420,
		PasswordHash: "*",
		FirstLogin:   1700000000,
	}).Account()
	if err != nil {
		t.Fatal(err)
	}
	rec := make([]byte, RecordSize)
	PutAccount(rec, a)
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
	if want := []byte("匿名帳號"); !bytes.Equal(f.Settings.DisplayName, want) {
		t.Errorf("DisplayName = %x, want %x", []byte(f.Settings.DisplayName), want)
	}
	if want := []byte("系統匿名帳號"); !bytes.Equal(f.Registration.Realname, want) {
		t.Errorf("Realname = %x, want %x", []byte(f.Registration.Realname), want)
	}
	if fhash := cstring(rec[offPwFhash : offPwFhash+lenPwFhash]); string(fhash) != "*" {
		t.Errorf("pw_fhash = %q, want *", string(fhash))
	}
	if bhash := cstring(rec[offPwBhash : offPwBhash+lenPwBhash]); string(bhash) != "*" {
		t.Errorf("pw_bhash = %q, want *", string(bhash))
	}

	if _, err := (&UserSpec{UserID: ""}).Account(); err == nil {
		t.Error("expected error for empty userid")
	}
	if _, err := (&UserSpec{UserID: "anonymous", FirstLogin: -1}).Account(); err == nil {
		t.Error("expected error for negative first_login")
	}
}

// An account goes through a record and the message unchanged, and what the
// record has beyond it stays.
func TestAccountRoundTrip(t *testing.T) {
	rec := make([]byte, RecordSize)
	for i := range rec {
		rec[i] = 0xa5
	}
	chess := func(n int) store.Chess { return store.Chess{Win: n, Lose: n + 1, Tie: 65535} }
	a := &store.Account{ID: 1<<32 - 1, Name: "abcdefghijkl", Published: 1<<32 - 2, Userlevel: 1<<32 - 3,
		Role: 1 << 31, FHash: store.Text("fhash"), BHash: store.Text("$2b$10$bhash"), TwoFA: 2,
		Registration: store.Registration{Email: store.Text("a@b.c"), Justify: store.Text("why"),
			Realname: store.Text("真名"), Address: store.Text("地址"), Career: store.Text("學校"), UAVersion: 255},
		Settings: store.Settings{DisplayName: store.Text("暱稱"), ShowNSFW: 1, UFlag: 1 << 31, LoginView: 7,
			Signature: 9, CommentTheme: 3, Pager: 1, Invisible: 1},
		Extra: store.Extra{MyAngel: store.Text("angel"), TimeSetAngel: 1 << 31, TimePlayAngel: 5, ExMailbox: 6,
			Five: chess(1), Chc: chess(3), ChessEloRating: 1500},
		Counters: store.Counters{Money: -5, Moderation: store.Moderation{Badpost: 255, VLCount: 65535,
			TimeViolateLaw: 1 << 31, TimeRemoveBadpost: 2},
			Activity: store.Activity{NumLoginDays: 1 << 31, NumPosts: 1<<32 - 1, LastLogin: 1<<32 - 1, LastSeen: 1,
				LastHost: "255.255.255.255"}}}
	want := bytes.Clone(rec)
	PutAccount(rec, a)
	if got := AccountOf(rec); !reflect.DeepEqual(got, a) {
		t.Errorf("record: %+v, want %+v", got, a)
	}
	var b store.Account
	if err := wire.Get(wire.Msg(a), &b); err != nil || !reflect.DeepEqual(&b, a) {
		t.Errorf("message: %+v %v, want %+v", b, err, a)
	}
	// Every byte that a zero account does not clear is not of it.
	PutAccount(want, &store.Account{})
	kept := 0
	for i := range rec {
		if want[i] != 0 {
			kept++
			if rec[i] != 0xa5 {
				t.Fatalf("byte %d changed", i)
			}
		}
	}
	if kept == 0 {
		t.Error("nothing kept")
	}
	// Too long, or outside of what a field takes: cut, not wrapped.
	a.Realname = store.Text("一二三四五六七八九十")
	a.Money, a.Badpost, a.ExMailbox = 1<<40, 256, 1<<40
	PutAccount(rec, a)
	got := AccountOf(rec)
	if string(got.Realname) != "一二三四五六七八九" || got.Money != 1<<31-1 ||
		got.Badpost != 255 || got.ExMailbox != 1<<32-1 {
		t.Errorf("%+v", got)
	}
}
