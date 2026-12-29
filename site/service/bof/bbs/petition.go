// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package bbs

/*
#include <stdlib.h>
#include "shim.h"
*/
import "C"

import "bof/service/bof/flow"

func (BBS) CheckPetitionPerm(a flow.Actor, board string) (string, error) {
	return text(func(c []*C.char, out *C.char, sz C.size_t) C.int {
		return C.shim_check_petition_perm(c[0], c[1], out, sz)
	}, a.Name, board)
}

func (BBS) IsModerator(board, user string) (yes bool) {
	call(func(c []*C.char) C.int {
		yes = C.shim_is_moderator(c[0], c[1]) != 0
		return 0
	}, board, user)
	return yes
}

func (BBS) CreatePetitionPost(a flow.Actor, board, title, body string) (string, error) {
	return text(func(c []*C.char, out *C.char, sz C.size_t) C.int {
		return C.shim_create_petition_post(c[0], c[1], c[2], c[3], c[4], out, sz)
	}, a.Name, a.From, board, title, body)
}

func (BBS) SavePetitionList(a flow.Actor, post int32, list string) error {
	return call(func(c []*C.char) C.int {
		return C.shim_save_petition_list(c[0], c[1], C.int32_t(post), c[2])
	}, a.Name, a.From, list)
}

func (BBS) UndoPost(a flow.Actor, post int32) error {
	return call(func(c []*C.char) C.int {
		return C.shim_undo_post(c[0], c[1], C.int32_t(post))
	}, a.Name, a.From)
}
