// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package cperson

import (
	"bufio"
	"net"
	"path/filepath"
	"reflect"
	"testing"

	"bof/lib/svcmsg"
	"bof/lib/wire"
	"bof/service/person/store"
)

// serve answers each request by reply, as person.svc would.
func serve(t *testing.T, reply func(cmd string, m svcmsg.Msg) (string, svcmsg.Msg)) {
	sock := filepath.Join(t.TempDir(), "p.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			if cmd, m, err := svcmsg.Read(bufio.NewReader(c), 1<<20); err == nil {
				if head, out := reply(cmd, m); head != "" {
					c.Write(svcmsg.Encode(head, out))
				}
			}
			c.Close()
		}
	}()
	SetSocket(sock)
}

func decode[T any](t *testing.T, m svcmsg.Msg) (v T) {
	if err := wire.Get(m, &v); err != nil {
		t.Errorf("%q: %v", m, err)
	}
	return v
}

func fullAccount() store.Account {
	return store.Account{ID: 1<<31 - 1, Name: "abcdefghijkl", Published: 1<<32 - 2, Userlevel: 1<<32 - 1,
		Role: 1 << 31, FHash: store.Text("fhash"), BHash: store.Text("$2b$10$bhash"), TwoFA: 2,
		Registration: store.Registration{Email: store.Text("a@b.c"), Justify: store.Text("\u5b57 why"),
			Realname: store.Text("\u5b57\U000F00FF"), Address: store.Text("\u5b57\u5b57"), Career: store.Text("x"), UAVersion: 255},
		Settings: store.Settings{DisplayName: store.Text("\u5b57"), ShowNSFW: 1, UFlag: 1 << 31, LoginView: 1 << 31,
			Signature: 9, CommentTheme: 3, Pager: 1, Invisible: 1},
		Extra: store.Extra{MyAngel: store.Text("angel"), TimeSetAngel: 1 << 31, TimePlayAngel: 5, ExMailbox: 1<<32 - 1,
			Five: store.Chess{Win: 1, Lose: 2, Tie: 3}, Chc: store.Chess{Win: 4, Lose: 5, Tie: 65535}, ChessEloRating: 1500},
		Counters: store.Counters{Money: -5, Moderation: store.Moderation{Badpost: 255, VLCount: 65535,
			TimeViolateLaw: 1 << 31, TimeRemoveBadpost: 2},
			Activity: store.Activity{NumLoginDays: 1 << 31, NumPosts: 1<<32 - 1, LastLogin: 1<<32 - 1, LastSeen: 1,
				LastHost: "255.255.255.255"}}}
}

func TestAccount(t *testing.T) {
	want := fullAccount()
	got := map[string]store.Account{}
	var ip string
	serve(t, func(cmd string, m svcmsg.Msg) (string, svcmsg.Msg) {
		switch cmd {
		case "GET_ACCOUNT":
			out := wire.Msg(want)
			if out.Text("display_name") != "\u5b57" || out.Text("bbs_realname") != "\u5b57\U000F00FF" {
				t.Errorf("wire not UTF-8: display=%q realname=%q", out.Text("display_name"), out.Text("bbs_realname"))
			}
			return "OK", out
		case "REGISTER":
			ip = m.Text("ip")
		}
		if m.Text("display_name") != "\u5b57" || m.Text("bbs_realname") != "\u5b57\U000F00FF" {
			t.Errorf("%s wire not UTF-8: display=%q realname=%q", cmd, m.Text("display_name"), m.Text("bbs_realname"))
		}
		got[cmd] = decode[store.Account](t, m)
		return "OK", svcmsg.Msg{{Key: "id", Value: []byte("4294967295")}}
	})
	if id, err := EchoAccount(want.ID); id != 1<<32-1 || err != nil || ip != "10.0.0.1" {
		t.Errorf("%d %v %q", id, err, ip)
	}
	if !reflect.DeepEqual(got["RESTORE"], want) {
		t.Errorf("RESTORE %+v, want %+v", got["RESTORE"], want)
	}
	want.ID = 0
	if !reflect.DeepEqual(got["REGISTER"], want) {
		t.Errorf("REGISTER %+v, want %+v", got["REGISTER"], want)
	}
}

func TestList(t *testing.T) {
	serve(t, func(cmd string, m svcmsg.Msg) (string, svcmsg.Msg) {
		if cmd != "LIST_ACCOUNTS" || m.Text("from") != "3" || m.Text("limit") != "2" {
			t.Errorf("%s %q", cmd, m)
		}
		full := fullAccount()
		out := wire.Msg(store.Account{ID: 3, Name: "a"})
		wire.Add(&out, full)
		wire.Add(&out, store.Account{ID: 5, Name: "more than asked"})
		return "OK", out
	})
	ids, names, err := ListAccounts(3, 2)
	if err != nil || !reflect.DeepEqual(ids, []int{3, 1<<31 - 1}) || !reflect.DeepEqual(names, []string{"a", "abcdefghijkl"}) {
		t.Errorf("%v %q %v", ids, names, err)
	}
}

func TestChanges(t *testing.T) {
	var last svcmsg.Msg
	serve(t, func(cmd string, m svcmsg.Msg) (string, svcmsg.Msg) {
		last = m
		var out svcmsg.Msg
		if cmd == "ADJUST" {
			before := int64(-4)
			c := fullAccount().Counters
			c.MoneyBefore = &before
			return "OK", wire.Msg(c)
		}
		out.AddInt("before", 1)
		out.AddInt("after", 1<<31)
		return "OK", out
	})
	p := func(v int64) *int64 { return &v }
	b := func(v uint8) *uint8 { return &v }
	x := func(s string) *store.Text { v := store.Text(s); return &v }
	loginview, elo := uint32(2), 1500
	if err := Settings(9); err != nil || last.Text("id") != "9" {
		t.Error(err)
	}
	if got, want := decode[store.SettingsChange](t, last), (store.SettingsChange{DisplayName: x("\u5b57\n\""),
		ShowNSFW: b(1), UFlagSet: 1 << 31, UFlagClear: 1, LoginView: &loginview, Signature: b(3), CommentTheme: b(4),
		Pager: b(0), Invisible: b(1), MyAngel: x(""), TimeSetAngel: p(0xF0000000), TimePlayAngel: p(5), ExMailbox: 1,
		Five: store.Chess{Win: 1}, Chc: store.Chess{Lose: 1, Tie: -1}, ChessEloRating: &elo}); !reflect.DeepEqual(got, want) {
		t.Errorf("%+v, want %+v", got, want)
	}
	if last.Text("display_name") != "\u5b57\n\"" {
		t.Errorf("SET_SETTINGS wire not UTF-8: %q", last.Text("display_name"))
	}
	var bad store.SettingsChange
	if err := wire.Get(svcmsg.Msg{{Key: "display_name", Value: []byte("\xa6\x72")}}, &bad); err != wire.ErrField {
		t.Errorf("non-UTF-8 wire accepted: %v", err)
	}
	if after, err := Registration(9); err != nil || after != 1<<31 || last.Text("reason") != "reason" {
		t.Errorf("%d %v %q", after, err, last)
	}
	if got, want := decode[store.RegistrationChange](t, last), (store.RegistrationChange{Email: x("a@b.c"), Justify: x("why"),
		Realname: x("\u5b57"), Address: x(""), Career: x("x"), UAVersion: b(7), Set: 8, Clear: 1 << 31,
		EmailVerified: true}); !reflect.DeepEqual(got, want) {
		t.Errorf("%+v, want %+v", got, want)
	}
	c, err := Adjust(9)
	if want := (Counters{-5, -4, 1<<32 - 1, 1 << 31, 1 << 31, 255, 65535, "255.255.255.255"}); err != nil || c != want {
		t.Errorf("%+v %v, want %+v", c, err, want)
	}
	want := store.Adjustment{Money: -5, Clamp: true, Badpost: 1, VLCount: -1, NumPosts: 2, NumLoginDays: 3}
	zero, four, host := 0, 4, "10.0.0.2"
	want.Set.Money, want.Set.Badpost, want.Set.VLCount = p(-9), &zero, &four
	want.Set.NumPosts, want.Set.NumLoginDays, want.Set.TimeViolateLaw = p(5), p(6), p(0xF0000001)
	want.Set.TimeRemoveBadpost, want.Set.LastLogin, want.Set.LastSeen = p(7), p(8), p(9)
	want.Set.LastHost = &host
	if got := decode[store.Adjustment](t, last); !reflect.DeepEqual(got, want) || last.Text("request_id") == "" {
		t.Errorf("%+v, want %+v", got, want)
	}
}

func TestTransferAsksTwice(t *testing.T) {
	var asked []svcmsg.Msg
	serve(t, func(cmd string, m svcmsg.Msg) (string, svcmsg.Msg) {
		if asked = append(asked, m); len(asked) == 1 {
			return "", nil // no answer
		}
		var out svcmsg.Msg
		for i := range 3 {
			out.AddInt("before", int64(i))
			out.AddInt("after", int64(-i))
		}
		return "OK", out
	})
	before, after, err := Transfer(6)
	if err != nil || before != [3]int64{0, 1, 2} || after != [3]int64{0, -1, -2} {
		t.Errorf("%v %v %v", before, after, err)
	}
	if len(asked) != 2 || !reflect.DeepEqual(asked[0], asked[1]) ||
		!reflect.DeepEqual(asked[0].Texts("to"), []string{"7", "8"}) {
		t.Errorf("%q", asked)
	}
}

func TestLogin(t *testing.T) {
	var out svcmsg.Msg
	head := "OK"
	serve(t, func(cmd string, m svcmsg.Msg) (string, svcmsg.Msg) {
		if cmd != "CHECK_LOGIN" || m.Text("name") != "alice" || m.Text("password") != "p w" {
			t.Errorf("%s %q", cmd, m)
		}
		return head, out
	})
	out.AddInt("person_id", 5)
	if id, nonce, err := CheckLogin("alice", "p w"); id != 5 || nonce != "" || err != nil {
		t.Errorf("%d %q %v", id, nonce, err)
	}
	out = svcmsg.Msg{{Key: "nonce", Value: []byte("abc")}}
	if id, nonce, err := CheckLogin("alice", "p w"); id != 0 || nonce != "abc" || err != nil {
		t.Errorf("%d %q %v", id, nonce, err)
	}
	head, out = "ERR", svcmsg.Msg{{Key: "error", Value: []byte("incorrect_login")}}
	if _, _, err := CheckLogin("alice", "p w"); err == nil || err.Error() != "incorrect_login" {
		t.Error(err)
	}
	head, out = "OK", nil
	if _, _, err := CheckLogin("alice", "p w"); err == nil || err.Error() != "bbs_person_unavailable" {
		t.Error(err)
	}
}
