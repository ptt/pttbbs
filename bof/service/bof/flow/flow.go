// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package flow is the logic of bof.svc: what takes several steps in several
// services, once for every way into the BBS. A flow checks who asks, does
// its steps, and takes back the first ones when a later one fails.
//
// It needs the BBS and the services only through interfaces, so it is
// tested without them. Each flow has its file, which says what it needs.
package flow

import (
	"errors"
	"strings"
	"sync"
	"time"

	"bof/service/poll/client"
)

// Error is a failure by its Lemmy name (couldnt_find_post, ...) or a bbs_
// one, and maybe why, for the user.
type Error struct {
	Name, Message string
}

func (e *Error) Error() string { return e.Name }

// AsError gives err as an *Error; "name: why" is split.
func AsError(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	name, why, ok := strings.Cut(err.Error(), ": ")
	if ok && !strings.Contains(name, " ") {
		return &Error{name, why}
	}
	return &Error{Name: err.Error()}
}

// ErrInvalid is a request that makes no sense.
var ErrInvalid = &Error{Name: "invalid_body_field"}

// Actor is who asks, as the caller of bof.svc says: a userid, and the
// address the person is at.
type Actor struct {
	Name, From string
}

type Person struct {
	ID   uint64
	Name string
}

// Board is a board as an actor sees it.
type Board struct {
	ID          int32
	Name        string
	CanModerate bool
	Petition    bool // takes petitions
	// Who may sign its petitions: at least so many login days, and at
	// most so many bad posts (-1: any).
	PetitionMinLogins, PetitionMaxBadpost int
}

// BBS is what the flows need of the BBS itself (package bbs). It gives an
// *Error, or an error that is a name.
type BBS interface {
	Person(name string) (Person, error)
	PersonName(id uint64) (string, error)
	// Board gives a board that a may read.
	Board(a Actor, name string) (Board, error)
	PostID(board, file string) (int32, error)

	petitionBBS
	pollBBS
	muteBBS
	moderatorsBBS
	postBBS
	communityBBS
	reportBBS
	messageBBS
	groupMailBBS
	filterBBS
	regformBBS
	emailBBS
	adminBBS
	accountBBS
	settingsBBS
	contentBBS
}

// Polls is poll.svc, for polls and petitions.
type Polls interface {
	OpenPolls(community int32, person uint64) ([]client.Brief, error)
	Get(id int64, person uint64) (client.Detail, error)
	GetByPost(post int32, person uint64) (client.Detail, error)
	Results(id int64) (client.Detail, error)
	Create(p client.NewPoll) (int64, error)
	SetPostID(id int64, post int32) error
	Vote(id int64, person uint64, choices []int64, ip, comment string) error
	Close(id int64) error
	Remove(id int64) error
}

type Flows struct {
	BBS      BBS
	Rules    Rules
	Polls    Polls
	RegForms RegForms
	Filter   Filter // nil: none
	// PasswordAllowed tells whether username ("": not known yet) may have
	// this password.
	PasswordAllowed func(username, plain string) bool
	// MaxGroupRecipients is how many a mail may go to.
	MaxGroupRecipients int

	quotaMu sync.Mutex // from asking for a quota to using it
	petitions
}

func now() int64 { return time.Now().Unix() }

// oneLine keeps a field from adding lines (or colors) of its own.
func oneLine(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}
