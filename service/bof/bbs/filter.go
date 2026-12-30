// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package bbs

/*
#include "shim.h"
*/
import "C"

import (
	"time"

	"bof-site/content"
	"bof/service/bof/flow"
)

func writer(o *C.shim_writer_t) flow.Writer {
	return flow.Writer{Board: C.GoString(&o.board[0]), Flags: uint32(o.flags), Title: C.GoString(&o.title[0])}
}

func (b BBS) NewWriter(a flow.Actor, board string) (flow.Writer, error) {
	var o C.shim_writer_t
	err := b.callAs(a, onBoard(board), func(c []*C.char) C.int { return C.shim_writer(c[0], c[1], c[2], &o) }, a.Name, a.From, board)
	return writer(&o), err
}

func (b BBS) CheckEditPost(a flow.Actor, id int32) (flow.Writer, error) {
	var o C.shim_writer_t
	err := b.callAs(a, onPostID(id), func(c []*C.char) C.int { return C.shim_check_edit_post(c[0], C.int32_t(id), &o) }, a.Name)
	return writer(&o), err
}

func (b BBS) CheckComment(a flow.Actor, id int32, floor int) (flow.Writer, error) {
	var o C.shim_writer_t
	err := b.callAs(a, onPostID(id), func(c []*C.char) C.int {
		return C.shim_check_comment(c[0], C.int32_t(id), C.int(floor), &o)
	}, a.Name)
	return writer(&o), err
}

func (BBS) ReportSpam(a flow.Actor, board, reporter, text string) error {
	return call(func(c []*C.char) C.int { return C.shim_report_spam(c[0], c[1], c[2], c[3], c[4]) },
		a.Name, a.From, board, reporter, text)
}

func (BBS) GiveTicket(a flow.Actor, reason, memo string) error {
	return call(func(c []*C.char) C.int { return C.shim_give_ticket(c[0], c[1], c[2], c[3]) },
		a.Name, a.From, reason, memo)
}

// filterTimeout: clients of bof.svc wait 30 seconds, for the writing too.
const filterTimeout = 15 * time.Second

// Filter is content.svc, at this socket.
type Filter string

var kinds = map[flow.DraftKind]string{
	flow.DraftPost: content.KindPost, flow.DraftComment: content.KindComment, flow.DraftMail: content.KindMail,
}

func (f Filter) Check(a flow.Actor, d flow.Draft) (flow.ContentVerdict, error) {
	r := content.Request{Kind: kinds[d.Kind], UserID: a.Name, IP: a.From, Board: d.Writer.Board, Flags: d.Writer.Flags,
		Recipient: d.Recipient, Recipients: d.Recipients, Title: d.Title, Text: d.Text, Header: d.Header}
	for flag, on := range map[uint32]bool{
		content.FlagMulti: d.Group, content.FlagReedit: d.Edit, content.FlagNewTitle: d.Kind == flow.DraftPost && !d.Edit,
	} {
		if on {
			r.Flags |= flag
		}
	}
	v, err := content.Check(string(f), filterTimeout, &r)
	return flow.ContentVerdict{Deny: v.Deny, Ban: v.Ban, Report: v.Report, Reporter: v.Reporter, Reason: v.Reason, Details: v.Details}, err
}
