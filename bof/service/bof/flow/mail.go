// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import (
	"fmt"
	"strings"
)

type messageBBS interface {
	// SendMail also tells the sessions of the recipient. The sender gets a
	// copy if copyTitle is not "".
	SendMail(a Actor, m NewMail, copyTitle string) (Mail, error)
	MarkMailRead(a Actor, file string, read bool) error
	MarkAllMailsRead(a Actor) error
	// DeleteMail moves a mail to the trash, or back.
	DeleteMail(a Actor, file string, deleted bool) error
}

type NewMail struct {
	Recipient, Title, Content string
	SaveCopy                  bool
}

type Mail struct {
	ID                          uint64
	File, Creator, Owner, Title string
	Published                   int64
	Copied                      bool
}

func (f *Flows) SendMail(a Actor, m NewMail) (Mail, error) {
	m.Title = noControls(m.Title)
	for _, c := range []struct{ field, v string }{
		{"recipient_name", m.Recipient}, {"bbs_title", m.Title}, {"content", strings.TrimSpace(m.Content)},
	} {
		if c.v == "" {
			return Mail{}, &Error{ErrInvalid.Name, c.field + " is required"}
		}
	}
	copyTitle := ""
	if m.SaveCopy {
		copyTitle = fmt.Sprintf("(%s) %s", m.Recipient, m.Title)
	}
	return f.BBS.SendMail(a, m, copyTitle)
}

func (f *Flows) MarkMailRead(a Actor, file string, read bool) error {
	if file == "" {
		return &Error{ErrInvalid.Name, "bbs_file"}
	}
	return f.BBS.MarkMailRead(a, file, read)
}

func (f *Flows) DeleteMail(a Actor, file string, deleted bool) error {
	if file == "" {
		return &Error{ErrInvalid.Name, "bbs_file"}
	}
	return f.BBS.DeleteMail(a, file, deleted)
}
