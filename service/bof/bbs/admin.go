// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package bbs

/*
#include "shim.h"
*/
import "C"

import "bof/service/bof/flow"

func (b BBS) SetPerms(a flow.Actor, person string, set, clear uint32, reason string) (uint64, uint32, error) {
	var id C.uint64_t
	var after C.uint32_t
	err := b.callAs(a, about{person: person}, func(c []*C.char) C.int {
		return C.shim_set_perms(c[0], c[1], c[2], C.uint32_t(set), C.uint32_t(clear), c[3], &id, &after)
	}, a.Name, a.From, person, reason)
	return uint64(id), uint32(after), err
}

func (b BBS) PurgePerson(a flow.Actor, person, reason string) error {
	return b.callAs(a, about{person: person}, func(c []*C.char) C.int {
		return C.shim_purge_person(c[0], c[1], c[2], c[3])
	}, a.Name, a.From, person, reason)
}

func (b BBS) RemovePerson(a flow.Actor, person, reason string) error {
	return b.callAs(a, about{person: person}, func(c []*C.char) C.int {
		return C.shim_remove_person(c[0], c[1], c[2], c[3])
	}, a.Name, a.From, person, reason)
}

func (b BBS) RestorePerson(a flow.Actor, person string) error {
	return b.callAs(a, about{person: person}, func(c []*C.char) C.int {
		return C.shim_restore_person(c[0], c[1], c[2])
	}, a.Name, a.From, person)
}

func (b BBS) RemoveBoard(a flow.Actor, board, reason string) error {
	return b.callAs(a, onBoard(board), func(c []*C.char) C.int {
		return C.shim_remove_board(c[0], c[1], c[2], c[3])
	}, a.Name, a.From, board, reason)
}

func (BBS) PasswordChanged(a flow.Actor, byEmail string) error {
	return call(func(c []*C.char) C.int {
		return C.shim_password_changed(c[0], c[1], c[2])
	}, a.Name, a.From, byEmail)
}
