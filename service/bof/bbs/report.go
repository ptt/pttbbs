// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package bbs

/*
#include <stdlib.h>
#include "shim.h"
*/
import "C"

import "bof/service/bof/flow"

func report(r *C.shim_report_t) flow.Report {
	return flow.Report{
		ID:        int32(r.id),
		Type:      int(r._type),
		Published: int64(r.published),
		Updated:   int64(r.updated),
		Resolved:  r.resolved != 0,
		Floor:     int(r.floor),
		Creator:   C.GoString(&r.creator[0]),
		Resolver:  C.GoString(&r.resolver[0]),
		Board:     C.GoString(&r.board[0]),
		File:      C.GoString(&r.file[0]),
		PostName:  C.GoString(&r.post_name[0]),
		Comment:   C.GoString(&r.comment[0]),
		Reason:    C.GoString(&r.reason[0]),
	}
}

func (b BBS) CreateReport(a flow.Actor, post int32, floor int, comment, reason string) (flow.Report, error) {
	var r C.shim_report_t
	err := b.callAs(a, onPostID(post), func(c []*C.char) C.int {
		return C.shim_create_report(c[0], c[1], C.int32_t(post), C.int(floor), c[2], c[3], &r)
	}, a.Name, a.From, comment, reason)
	return report(&r), err
}

func (b BBS) ResolveReport(a flow.Actor, board string, typ int, id int32, resolved bool) (flow.Report, error) {
	var r C.shim_report_t
	err := b.callAs(a, onBoard(board), func(c []*C.char) C.int {
		return C.shim_resolve_report(c[0], c[1], c[2], C.int(typ), C.int32_t(id), asked(&resolved), &r)
	}, a.Name, a.From, board)
	return report(&r), err
}

func (b BBS) FeaturePost(a flow.Actor, post int32, featured bool) error {
	return b.callAs(a, onPostID(post), func(c []*C.char) C.int {
		return C.shim_feature_post(c[0], c[1], C.int32_t(post), asked(&featured))
	}, a.Name, a.From)
}

func (b BBS) LockPost(a flow.Actor, post int32, locked bool) error {
	return b.callAs(a, onPostID(post), func(c []*C.char) C.int {
		return C.shim_lock_post(c[0], c[1], C.int32_t(post), asked(&locked))
	}, a.Name, a.From)
}

func (b BBS) HidePost(a flow.Actor, post int32, hidden bool, reason string) error {
	return b.callAs(a, onPostID(post), func(c []*C.char) C.int {
		return C.shim_hide_post(c[0], c[1], C.int32_t(post), asked(&hidden), c[2])
	}, a.Name, a.From, reason)
}

func (b BBS) SetPostModes(a flow.Actor, post int32, enable, disable []string) error {
	ss := append([]string{a.Name, a.From}, enable...)
	ss = append(append(ss, disable...), "") // never empty after the first two
	return b.callAs(a, onPostID(post), func(c []*C.char) C.int {
		return C.shim_set_post_modes(c[0], c[1], C.int32_t(post), &c[2], C.int(len(enable)), C.int(len(disable)))
	}, ss...)
}
