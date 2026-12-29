// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package bbs

/*
#include <stdlib.h>
#include "shim.h"
*/
import "C"

import "bof/service/bof/flow"

func (BBS) MutedUntil(person, board string) (int64, error) {
	var until C.int64_t
	err := call(func(c []*C.char) C.int { return C.shim_muted_until(c[0], c[1], &until) }, person, board)
	return int64(until), err
}

func (BBS) SetMuted(a flow.Actor, board, person string, until int64, reason string, r flow.ModRecord) error {
	return call(func(c []*C.char) C.int {
		return C.shim_set_muted(c[0], c[1], c[2], c[3], C.int64_t(until), c[4], c[5])
	}, a.Name, a.From, board, person, reason, r.Action)
}

func (BBS) NoteMuted(person, line string) error {
	return call(func(c []*C.char) C.int { return C.shim_note_muted(c[0], c[1]) }, person, line)
}

func (BBS) Notify(person, title, body string) error {
	return call(func(c []*C.char) C.int { return C.shim_notify(c[0], c[1], c[2]) }, person, title, body)
}
