// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package bbs

/*
#include "shim.h"
*/
import "C"

import (
	"bof/service/bof/flow"
	"bof/service/person/profile"
)

func (BBS) CreateAccount(a flow.Actor, n flow.NewAccount) (id, approved int, err error) {
	var cid, cok, over18 C.int
	if n.Over18 {
		over18 = 1
	}
	err = call(func(c []*C.char) C.int {
		return C.shim_create_account(c[0], c[1], c[2], c[3], c[4], over18, C.uint32_t(n.UFlag), &cid, &cok)
	}, a.Name, a.From, n.FHash, n.BHash, n.Email)
	return int(cid), int(cok), err
}

func (BBS) SaveProfile(id int, displayName string, p profile.Profile) error {
	return call(func(c []*C.char) C.int {
		return C.shim_save_profile(C.int(id), c[0], c[1], c[2], c[3])
	}, displayName, p.Realname, p.Career, p.Address)
}
