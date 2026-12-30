// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package content is how content.svc (service-private/content) is asked what
// may be written: CHECK of svcrpc, in UTF-8. include/content.h is the same for
// C, with common/bbs/content.c.
package content

import (
	"errors"
	"path/filepath"
	"time"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
)

const CmdCheck = "CHECK"

// MaxRequest is for a post of 1 MiB in Big5.
const MaxRequest = 5 << 20

func SocketPath(bbsHome string) string { return filepath.Join(bbsHome, "run", "content.svc.sock") }

// Kinds of what is written.
const (
	KindComment = "comment"
	KindChatMsg = "chatmsg" // to Recipient
	KindTitle   = "title"   // of a new post, before writing it
	KindPost    = "post"    // new or edited
	KindMail    = "mail"    // to Recipient, the first of Recipients
)

var kinds = map[string]bool{KindComment: true, KindChatMsg: true, KindTitle: true, KindPost: true, KindMail: true}

// Flags (CONTENT_F_*).
const (
	FlagAdmin      = 0x01  // Has CONTENT_ADMIN_PERMS
	FlagPermBM     = 0x02  // Has PERM_BM
	FlagBoardBM    = 0x04  // Moderates the board
	FlagHidden     = 0x08  // Board is hidden or read restricted
	FlagRestricted = 0x10  // Board is post restricted or guest post
	FlagFriend     = 0x20  // The recipient has the user as a friend
	FlagMulti      = 0x40  // Group mail
	FlagReedit     = 0x80  // Editing an existing post
	FlagNew        = 0x100 // New account
	FlagPrecheck   = 0x200 // Before writing: may the user write at all?
	FlagNewTitle   = 0x400 // A post whose title was not asked about as KindTitle
)

type Request struct {
	Kind       string
	UserID, IP string
	Board      string // "" if none
	Recipient  string // "" if none
	Flags      uint32
	Recipients int
	Title      string
	Text       string
	Header     bool // Text starts with the lines of who, title and when
}

func (r *Request) Has(f uint32) bool { return r.Flags&f == f }

func (r *Request) Msg() (m svcmsg.Msg) {
	m.Add("kind", r.Kind)
	m.Add("user", r.UserID)
	m.Add("from", r.IP)
	m.Add("community_name", r.Board)
	m.Add("recipient_name", r.Recipient)
	m.AddInt("flags", int64(r.Flags))
	m.AddInt("recipients", int64(r.Recipients))
	m.Add("bbs_title", r.Title)
	m.Add("body", r.Text)
	m.AddBool("has_header", r.Header)
	return m
}

func ParseRequest(q *svcrpc.Request) (*Request, error) {
	r := &Request{
		Kind: q.Text("kind"), UserID: q.Text("user"), IP: q.Text("from"),
		Board: q.Text("community_name"), Recipient: q.Text("recipient_name"),
		Flags: uint32(q.Uint("flags", 32)), Recipients: int(q.Int("recipients")),
		Title: q.Text("bbs_title"), Text: q.Text("body"), Header: q.Bool("has_header"),
	}
	if !kinds[r.Kind] {
		q.Bad("kind")
	}
	return r, q.Err()
}

// Verdict is what to do. What it asks for besides Deny is up to the client.
type Verdict struct {
	Deny     bool
	Alert    bool   // show Reason and Details
	Ban      bool   // give a ticket
	Report   bool   // post what was written to BN_POLICELOG
	Reporter string // who detected it, "" for the system
	Reason   string // lines, may have ANSI colors
	Details  string // what was found
}

func (v *Verdict) Msg() (m svcmsg.Msg) {
	m.AddBool("deny", v.Deny)
	m.AddBool("alert", v.Alert)
	m.AddBool("ban", v.Ban)
	m.AddBool("report", v.Report)
	m.Add("reporter", v.Reporter)
	m.Add("reason", v.Reason)
	m.Add("details", v.Details)
	return m
}

func (v *Verdict) String() string {
	if !v.Deny {
		return "allow"
	}
	s := "deny"
	if v.Ban {
		s += " ban"
	}
	if v.Report {
		s += " report"
	}
	return s + ": " + v.Reason
}

// Check asks the service at sock.
func Check(sock string, timeout time.Duration, r *Request) (v Verdict, err error) {
	m, err := svcrpc.Call(sock, timeout, CmdCheck, r.Msg())
	if err != nil {
		return v, err
	}
	if _, ok := m.Get("deny"); !ok {
		return v, errors.New("content.svc: no verdict")
	}
	on := func(key string) bool { return m.Int(key) != 0 }
	return Verdict{Deny: on("deny"), Alert: on("alert"), Ban: on("ban"), Report: on("report"),
		Reporter: m.Text("reporter"), Reason: m.Text("reason"), Details: m.Text("details")}, nil
}
