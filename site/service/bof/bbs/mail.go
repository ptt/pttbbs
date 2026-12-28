// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package bbs

/*
#include <stdlib.h>
#include "shim.h"
*/
import "C"

import "bof/service/bof/flow"

func (b BBS) SendMail(a flow.Actor, m flow.NewMail, copyTitle string) (flow.Mail, error) {
	var o C.shim_mail_t
	err := b.callAs(a, about{person: m.Recipient}, func(c []*C.char) C.int {
		return C.shim_send_mail(c[0], c[1], c[2], c[3], c[4], c[5], &o)
	}, a.Name, a.From, m.Recipient, m.Title, copyTitle, m.Content)
	return flow.Mail{
		ID:        uint64(o.id),
		File:      C.GoString(&o.file[0]),
		Creator:   C.GoString(&o.creator[0]),
		Owner:     C.GoString(&o.owner[0]),
		Title:     C.GoString(&o.title[0]),
		Published: int64(o.published),
		Copied:    o.copied != 0,
	}, err
}

func (b BBS) changeMail(a flow.Actor, file string, what C.int, on bool) error {
	return b.callAs(a, about{}, func(c []*C.char) C.int {
		return C.shim_change_mail(c[0], c[1], c[2], what, asked(&on))
	}, a.Name, a.From, file)
}

func (b BBS) MarkMailRead(a flow.Actor, file string, read bool) error {
	return b.changeMail(a, file, C.SHIM_MAIL_READ, read)
}

func (b BBS) MarkAllMailsRead(a flow.Actor) error {
	return b.changeMail(a, "", C.SHIM_MAIL_ALL_READ, true)
}

func (b BBS) DeleteMail(a flow.Actor, file string, deleted bool) error {
	return b.changeMail(a, file, C.SHIM_MAIL_DELETED, deleted)
}
