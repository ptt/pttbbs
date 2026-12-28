// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package bbs

/*
#include <stdlib.h>
#include "shim.h"
*/
import "C"

import (
	"strings"

	"bof/service/bof/flow"
)

func (b BBS) Staff(a flow.Actor, board string) (flow.Staff, error) {
	var s C.shim_staff_t
	err := b.callAs(a, onBoard(board), func(c []*C.char) C.int { return C.shim_staff(c[0], c[1], &s) }, a.Name, board)
	out := flow.Staff{Board: C.GoString(&s.board[0]), Notes: C.GoString(&s.notes[0])}
	for i := 0; i < int(s.nmoderators); i++ {
		out.Moderators = append(out.Moderators, C.GoString(&s.moderators[i][0]))
	}
	return out, err
}

func (b BBS) SetStaff(a flow.Actor, board string, persons []uint64, notes string) error {
	ids := make([]C.uint64_t, len(persons)+1) // never empty, to point to
	for i, p := range persons {
		ids[i] = C.uint64_t(p)
	}
	return b.callAs(a, onBoard(board), func(c []*C.char) C.int {
		return C.shim_set_staff(c[0], c[1], c[2], &ids[0], C.int(len(persons)), c[3])
	}, a.Name, a.From, board, notes)
}

func (b BBS) GrantModerator(a flow.Actor, board, person string) (bool, error) {
	var granted C.int
	err := b.callAs(a, about{board: board, person: person}, func(c []*C.char) C.int {
		return C.shim_grant_moderator(c[0], c[1], c[2], c[3], &granted)
	}, a.Name, a.From, board, person)
	return granted != 0, err
}

func (b BBS) ModlogModerators(a flow.Actor, was, is flow.Staff, reason string) error {
	return b.callAs(a, onBoard(was.Board), func(c []*C.char) C.int {
		return C.shim_modlog_moderators(c[0], c[1], c[2], c[3], c[4], c[5], c[6], c[7])
	}, a.Name, a.From, is.Board, strings.Join(was.Moderators, "/"), strings.Join(is.Moderators, "/"),
		was.Notes, is.Notes, reason)
}
