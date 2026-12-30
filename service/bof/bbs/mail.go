// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package bbs

/*
#include <stdlib.h>
#include "shim.h"
*/
import "C"

import (
	"log"
	"sync"

	"bof/service/bof/flow"
)

func mail(o *C.shim_mail_t) flow.Mail {
	return flow.Mail{
		ID:        uint64(o.id),
		File:      C.GoString(&o.file[0]),
		Creator:   C.GoString(&o.creator[0]),
		Owner:     C.GoString(&o.owner[0]),
		Title:     C.GoString(&o.title[0]),
		Published: int64(o.published),
		Copied:    o.copied != 0,
	}
}

func (b BBS) SendMail(a flow.Actor, m flow.NewMail, copyTitle string) (flow.Mail, error) {
	var o C.shim_mail_t
	err := b.callAs(a, about{person: m.Recipient}, func(c []*C.char) C.int {
		return C.shim_send_mail(c[0], c[1], c[2], c[3], c[4], c[5], &o)
	}, a.Name, a.From, m.Recipient, m.Title, copyTitle, m.Content)
	return mail(&o), err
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

func (b BBS) MailRecipient(a flow.Actor, name string) (string, error) {
	return b.textAs(a, about{person: name}, func(c []*C.char, out *C.char, sz C.size_t) C.int {
		return C.shim_mail_recipient(c[0], c[1], out, sz)
	}, a.Name, name)
}

func (BBS) MailQuota(a flow.Actor, n int) (flow.MailQuota, error) {
	var q C.shim_mail_quota_t
	err := call(func(c []*C.char) C.int { return C.shim_mail_quota(c[0], C.int(n), &q) }, a.Name)
	return flow.MailQuota{Exempt: q.exempt != 0, Free: int(q.free), Fee: int(q.fee), Money: int64(q.money)}, err
}

func (BBS) CountMails(a flow.Actor, n int) {
	_ = call(func(c []*C.char) C.int { return C.shim_count_mails(c[0], C.int(n)) }, a.Name)
}

func (BBS) DeliverMail(a flow.Actor, recipient string, m flow.GroupMailText, same flow.MailRef) (flow.Mail, error) {
	var o C.shim_mail_t
	err := call(func(c []*C.char) C.int {
		return C.shim_deliver_mail(c[0], c[1], c[2], c[3], c[4], cbool(m.Raw), c[5], c[6], &o)
	}, a.Name, a.From, recipient, m.Title, m.Content, same.Mailbox, same.File)
	return mail(&o), err
}

func (BBS) CopyMail(a flow.Actor, title string, of flow.MailRef) (flow.Mail, error) {
	var o C.shim_mail_t
	err := call(func(c []*C.char) C.int { return C.shim_copy_mail(c[0], c[1], c[2], c[3], c[4], &o) },
		a.Name, a.From, title, of.Mailbox, of.File)
	return mail(&o), err
}

// CheckMail waits for content.svc without the lock.
func (BBS) CheckMail(a flow.Actor, d flow.MailDraft) (v flow.ContentVerdict, err error) {
	if C.shim_filter_enabled() == 0 {
		return v, nil
	}
	var draft C.shim_draft_t
	var raw C.content_verdict_t
	var out C.shim_verdict_t
	if err = call(func(c []*C.char) C.int {
		return C.shim_draft_mail(c[0], c[1], c[2], c[3], c[4], cbool(d.Group), C.int(d.Recipients), &draft)
	}, a.Name, a.From, d.Recipient, d.Title, d.Content); err != nil {
		return v, err
	}
	var own sync.Mutex
	_ = callWith(&own, func(c []*C.char) C.int { C.shim_filter(&draft, c[0], &raw); return 0 }, a.From)
	_ = call(func(c []*C.char) C.int { C.shim_end_draft(&draft, c[0], &raw, &out); return 0 }, a.From)
	return flow.ContentVerdict{Deny: out.deny != 0, Ban: out.ban != 0,
		Reason: C.GoString(&out.reason[0]), Details: C.GoString(&out.details[0])}, nil
}

func (BBS) GiveTicket(a flow.Actor, reason, memo string) error {
	return call(func(c []*C.char) C.int { return C.shim_give_ticket(c[0], c[1], c[2], c[3]) },
		a.Name, a.From, reason, memo)
}

// forwardMu, not mu: activity.svc may ask for a pause.
var forwardMu sync.Mutex

func (BBS) ForwardMail(a flow.Actor, recipient, file, title string) {
	var f C.shim_forward_t
	err := call(func(c []*C.char) C.int { return C.shim_find_forward(c[0], c[1], c[2], &f) }, a.Name, recipient, file)
	if err != nil {
		log.Printf("[bof.svc] forward of %s/%s: %v", recipient, file, err)
	}
	if f.address[0] == 0 {
		return
	}
	_ = callWith(&forwardMu, func(c []*C.char) C.int {
		C.shim_forward(&f, c[0], c[1], c[2])
		return 0
	}, a.From, file, title)
}
