// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import (
	"errors"
	"testing"

	"bof/service/person/profile"
)

type accBBS struct {
	*bbs
	rejects string
	made    []string
	saved   profile.Profile
	saveErr error
}

func (b *accBBS) ReadRegFile(name string) string {
	if name == "reg_reject_str.name" {
		return b.rejects
	}
	return ""
}

func (b *accBBS) CreateAccount(a Actor, n NewAccount) (int, int, error) {
	b.made = append(b.made, a.Name)
	return 7, 1, nil
}

func (b *accBBS) SaveProfile(id int, _ string, p profile.Profile) error {
	b.saved = p
	return b.saveErr
}

func TestCreateAccount(t *testing.T) {
	good := profile.Profile{Realname: "王小明", Career: "台大資工系", Address: "台北市大安區羅斯福路四段1號"}
	overseas := good
	overseas.Address = "1600 Amphitheatre Pkwy, Mountain View"
	for _, c := range []struct {
		name, hash, rejects string
		p                   profile.Profile
		saveErr             error
		err                 string
	}{
		{name: "made", hash: "x", p: good},
		{name: "profile not saved", hash: "x", p: good, saveErr: errors.New("unknown")},
		{name: "no password", p: good, err: "invalid_body_field"},
		{name: "no profile", hash: "x", err: "bbs_invalid_realname"},
		{name: "overseas", hash: "x", p: overseas, err: "bbs_invalid_address"},
		{name: "rejected word", hash: "x", p: good, rejects: "小明", err: "bbs_invalid_realname"},
	} {
		b := &accBBS{bbs: &bbs{}, rejects: c.rejects, saveErr: c.saveErr}
		id, approved, err := (&Flows{BBS: b}).CreateAccount(Actor{Name: "alice"}, NewAccount{BHash: c.hash, Profile: c.p})
		if c.err != "" {
			if err == nil || AsError(err).Name != c.err || len(b.made) != 0 {
				t.Errorf("%s: %v, made %v", c.name, err, b.made)
			}
			continue
		}
		if err != nil || id != 7 || approved != 1 || b.saved != c.p {
			t.Errorf("%s: %d %d %v, saved %v", c.name, id, approved, err, b.saved)
		}
	}
}

func TestCheckProfile(t *testing.T) {
	f := &Flows{BBS: &accBBS{bbs: &bbs{}}}
	if err := f.CheckProfile(profile.Realname, "王小明"); err != nil {
		t.Fatal(err)
	}
	if err := f.CheckProfile(profile.Realname, "王"); err == nil || AsError(err).Message == "" {
		t.Fatalf("too short: %v", err)
	}
}
