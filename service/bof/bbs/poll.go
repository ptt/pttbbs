// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package bbs

/*
#include <stdlib.h>
#include "shim.h"
*/
import "C"

import "bof/service/bof/flow"

func cbool(b bool) C.int {
	if b {
		return 1
	}
	return 0
}

func (BBS) CheckVotePerm(a flow.Actor, board string, l flow.VoteLimits) (string, error) {
	return text(func(c []*C.char, out *C.char, sz C.size_t) C.int {
		return C.shim_check_vote_perm(c[0], c[1], cbool(l.Private),
			C.int64_t(l.RegisteredBefore), C.int(l.MinLoginDays), out, sz)
	}, a.Name, board)
}

func (BBS) CreateAnnouncement(a flow.Actor, board, title, body string) (string, error) {
	return text(func(c []*C.char, out *C.char, sz C.size_t) C.int {
		return C.shim_create_announcement(c[0], c[1], c[2], c[3], c[4], out, sz)
	}, a.Name, a.From, board, title, body)
}

func (BBS) SetNpolls(board string, n int) error {
	return call(func(c []*C.char) C.int { return C.shim_set_npolls(c[0], C.int(n)) }, board)
}

func (BBS) Modlog(a flow.Actor, board string, r flow.ModRecord) error {
	return call(func(c []*C.char) C.int {
		return C.shim_modlog(c[0], c[1], c[2], c[3], c[4], c[5], cbool(r.Inline), c[6])
	}, a.Name, a.From, board, r.Action, r.Label, r.Value, r.Reason)
}
