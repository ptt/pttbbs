// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import (
	"log"
	"regexp"
	"strings"
)

type filterBBS interface {
	// CheckMail asks the content filter of the site, and reports the mail if
	// that is the verdict. It may take a while; without an answer all is good.
	CheckMail(a Actor, d MailDraft) (ContentVerdict, error)
	// GiveTicket fines a, and tells.
	GiveTicket(a Actor, reason, memo string) error
}

type MailDraft struct {
	Recipient, Title, Content string // Recipient: the first
	Group                     bool
	Recipients                int
}

// ContentVerdict has the reason for the person, in lines, and what was found.
type ContentVerdict struct {
	Deny, Ban       bool
	Reason, Details string
}

var sgr = regexp.MustCompile("\x1b\\[[0-9;]*[A-Za-z]")

func (f *Flows) checkMail(a Actor, d MailDraft) error {
	v, err := f.BBS.CheckMail(a, d)
	if err != nil || !v.Deny {
		return err
	}
	if v.Ban {
		if err = f.BBS.GiveTicket(a, v.Reason, v.Details); err != nil {
			log.Printf("[bof.svc] ticket for %s: %v", a.Name, err)
		}
	}
	why := v.Reason
	if v.Details != "" && !v.Ban {
		why += "\n有問題的內容: " + v.Details
	}
	return &Error{"bbs_content_denied", strings.TrimSpace(sgr.ReplaceAllString(why, ""))}
}
