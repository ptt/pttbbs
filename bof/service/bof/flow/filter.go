// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import (
	"cmp"
	"fmt"
	"log"
	"regexp"
	"strings"
	"time"

	"bof/siteapi"
)

type DraftKind int

const (
	DraftPost DraftKind = iota
	DraftComment
	DraftMail
)

// Writer is who writes and where, as the site tells its filter.
type Writer struct {
	Board string
	Flags uint32
	Title string // of the post to edit
}

type filterBBS interface {
	// These are for who may write: a new post in board ("": a mail), an edit
	// of their post, or a comment (floor: an edit of theirs there).
	NewWriter(a Actor, board string) (Writer, error)
	CheckEditPost(a Actor, id int32) (Writer, error)
	CheckComment(a Actor, id int32, floor int) (Writer, error)
	// ReportSpam tells the police what was refused; board "": a mail.
	ReportSpam(a Actor, board, reporter, text string) error
	// GiveTicket fines a, and tells.
	GiveTicket(a Actor, reason, memo string) error
}

// Filter says what may be written. It may take a while, and counts what it
// denies: ask only about those who may write.
type Filter interface {
	Check(a Actor, d Draft) (ContentVerdict, error)
}

type Draft struct {
	Kind        DraftKind
	Writer      Writer
	Recipient   string // of a mail: the first
	Recipients  int
	Group, Edit bool
	Title, Text string
	Header      bool // Text starts with the lines of who, title and when
}

// ContentVerdict has the reason for the person, in lines, and what was found.
type ContentVerdict struct {
	Deny, Ban, Report         bool
	Reporter, Reason, Details string
}

var sgr = regexp.MustCompile("\\x1b\\[[0-9;]*[A-Za-z]")

// filter asks about what a writes, before it is sent. As in mbbsd, all is good
// if there is no answer.
func (f *Flows) filter(a Actor, d Draft, writer func() (Writer, error)) error {
	if f.Filter == nil {
		return nil
	}
	var err error
	if d.Writer, err = writer(); err != nil {
		return err
	}
	d.Title = cmp.Or(d.Title, d.Writer.Title)
	if d.Kind != DraftComment {
		// As the files that mbbsd asks about.
		d.Text = fmt.Sprintf("作者: %s\n標題: %s\n時間: %s\n\n%s\n", a.Name, d.Title, time.Unix(now(), 0).Format(time.ANSIC), d.Text)
		d.Header = true
	}
	v, err := f.Filter.Check(a, d)
	if err != nil {
		log.Printf("[bof.svc] not filtered, by %s: %v", a.Name, err)
		return nil
	}
	if !v.Deny {
		return nil
	}
	if v.Report {
		if err = f.BBS.ReportSpam(a, d.Writer.Board, v.Reporter, d.Text); err != nil {
			log.Printf("[bof.svc] report of %s: %v", a.Name, err)
		}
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

func (f *Flows) filterMail(a Actor, d Draft) error {
	d.Kind = DraftMail
	return f.filter(a, d, func() (Writer, error) {
		if !d.Group { // or else it was checked
			if err := f.mayMail(a, siteapi.CanCreatePrivateMessage); err != nil {
				return Writer{}, err
			}
		}
		return f.BBS.NewWriter(a, "")
	})
}
