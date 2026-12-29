// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import (
	"fmt"
	"log"
	"strings"
	"time"

	"bof/service/poll/client"
)

type pollBBS interface {
	// CheckVotePerm: may a vote in the board; else also why.
	CheckVotePerm(a Actor, board string, l VoteLimits) (string, error)
	// CreateAnnouncement posts for a, who was checked; the file name.
	CreateAnnouncement(a Actor, board, title, body string) (string, error)
	// SetNpolls sets the count of open polls in the board header.
	SetNpolls(board string, n int) error
	ModlogPoll(a Actor, board string, r PollRecord) error
}

// VoteLimits is what a poll asks of its voters.
type VoteLimits struct {
	Private          bool // only those listed by the board
	RegisteredBefore int64
	MinLoginDays     int
}

type PollAction string

const (
	PollCreated  PollAction = "create poll"
	PollClosed   PollAction = "close poll"
	PollRemoved  PollAction = "remove poll"
	PollsRemoved PollAction = "remove polls" // all of a board
)

// PollRecord is a record of the modlog. Count is the votes of a poll
// removed, or how many polls were.
type PollRecord struct {
	Action PollAction
	Title  string
	Count  int
	Reason string
}

// NewPoll is a poll to open in a board. What it logs of the voters is
// public once it closes.
type NewPoll struct {
	Community  string
	Title      string
	Body       string // BBS text
	Options    []string
	MaxChoices int
	CloseAt    int64
	VoteLimits
	LogVoter, LogIP, LogTime, LogChoice bool
}

// CreatedPoll is a poll opened. PostID is the post announcing it, 0 if it
// could not be posted; the poll is open all the same.
type CreatedPoll struct {
	PollID int64
	PostID int32
}

// syncNpolls sets the count of polls in the board header. The poll is
// done already, so a failure is only logged.
func (f *Flows) syncNpolls(b Board) {
	polls, err := f.Polls.OpenPolls(b.ID, 0)
	if err == nil {
		err = f.BBS.SetNpolls(b.Name, len(polls))
	}
	if err != nil {
		log.Printf("[bof.svc] npolls of %s: %v", b.Name, err)
	}
}

const (
	maxPolls   = 20  // open at once in a board
	maxOptions = 150 // as many as mbbsd shows
	maxTitle   = 49  // with what is before it, a post title
	maxOption  = 39
)

func (f *Flows) CreatePoll(a Actor, req NewPoll) (CreatedPoll, error) {
	var none CreatedPoll
	me, err := f.BBS.Person(a.Name)
	if err != nil {
		return none, err
	}
	title := noControls(req.Title)
	var opts []string
	for _, o := range req.Options {
		if t := noControls(o); t != "" {
			opts = append(opts, t)
		}
	}
	if err := needText("title", title, maxTitle); err != nil {
		return none, err
	}
	for _, o := range opts {
		if err := fits("option", o, maxOption); err != nil {
			return none, err
		}
	}
	if len(opts) == 0 || len(opts) > maxOptions || req.CloseAt <= now() {
		return none, ErrInvalid
	}
	b, err := f.moderated(a, strings.TrimSpace(req.Community))
	if err != nil {
		return none, err
	}
	if open, err := f.Polls.OpenPolls(b.ID, 0); err != nil {
		return none, err
	} else if len(open) >= maxPolls-1 {
		return none, &Error{Name: "bbs_too_many_polls"}
	}
	body := strings.ReplaceAll(req.Body, "\r\n", "\n")
	poll := client.NewPoll{
		CommunityID:      b.ID,
		CreatorID:        me.ID,
		Board:            b.Name,
		Title:            title,
		Body:             body,
		CloseAt:          req.CloseAt,
		MaxChoices:       min(max(req.MaxChoices, 1), len(opts)),
		MaxBadpost:       -1,
		Private:          req.Private,
		RegisteredBefore: req.RegisteredBefore,
		MinLoginDays:     req.MinLoginDays,
		LogVoter:         req.LogVoter,
		LogIP:            req.LogIP,
		LogTime:          req.LogTime,
		LogChoice:        req.LogChoice,
		Options:          opts,
	}
	id, err := f.Polls.Create(poll)
	if err != nil {
		return none, err
	}
	// Open now: what fails from here on is logged, and the poll stays.
	f.syncNpolls(b)
	f.modlogPoll(a, b.Name, PollRecord{Action: PollCreated, Title: title})
	postID, err := f.announce(a, id, poll)
	if err != nil {
		log.Printf("[bof.svc] poll %d of %s not announced: %v", id, b.Name, err)
	}
	return CreatedPoll{PollID: id, PostID: postID}, nil
}

func (f *Flows) modlogPoll(a Actor, board string, r PollRecord) {
	if err := f.BBS.ModlogPoll(a, board, r); err != nil {
		log.Printf("[bof.svc] modlog of %s: %s by %s: %v", board, r.Action, a.Name, err)
	}
}

func (f *Flows) announce(a Actor, id int64, p client.NewPoll) (int32, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "◆ 投票名稱: %s\n◆ 投票截止: %s\n◆ 每人最多可投 %d 票\n\n◆ 票選題目描述:\n\n%s",
		p.Title, time.Unix(p.CloseAt, 0).Format("01/02/2006 15:04:05 Mon"), p.MaxChoices, p.Body)
	if !strings.HasSuffix(p.Body, "\n") {
		b.WriteString("\n")
	}
	b.WriteString("\n◆ 選項:\n\n")
	for i, o := range p.Options {
		fmt.Fprintf(&b, "    %3d) %s\n", i+1, o)
	}
	b.WriteString("\n請在本看板按 V 參與投票。\n")
	file, err := f.BBS.CreateAnnouncement(a, p.Board, "[公告] 投票："+p.Title, b.String())
	if err != nil {
		return 0, err
	}
	postID, err := f.BBS.PostID(p.Board, file)
	if err != nil {
		return 0, err
	}
	return postID, f.Polls.SetPostID(id, postID)
}

func (f *Flows) VotePoll(a Actor, pollID int64, choices []int64, comment string) error {
	me, err := f.BBS.Person(a.Name)
	if err != nil {
		return err
	}
	d, err := f.Polls.Get(pollID, me.ID)
	if err != nil {
		return err
	}
	if _, err := f.BBS.Board(a, d.Board); err != nil {
		return err
	}
	if d.Kind == "petition" { // see SignPetition
		return &Error{Name: "couldnt_find_poll"}
	}
	if why, err := f.BBS.CheckVotePerm(a, d.Board, VoteLimits{Private: d.Private,
		RegisteredBefore: d.RegisteredBefore, MinLoginDays: d.MinLoginDays}); err != nil {
		return &Error{Name: AsError(err).Name, Message: why}
	}
	ip := ""
	if d.LogIP {
		ip = a.From
	}
	return f.Polls.Vote(pollID, me.ID, choices, ip, strings.TrimSpace(comment))
}

// managed gives a poll that a may manage, with its results.
func (f *Flows) managed(a Actor, id int64) (Board, client.Detail, error) {
	d, err := f.Polls.Results(id)
	if err != nil {
		return Board{}, d, err
	}
	b, err := f.moderated(a, d.Board)
	return b, d, err
}

// moderated gives a board that a moderates.
func (f *Flows) moderated(a Actor, board string) (Board, error) {
	b, err := f.BBS.Board(a, board)
	if err == nil && !b.CanModerate {
		err = &Error{Name: "not_a_moderator"}
	}
	return b, err
}

func (f *Flows) ClosePoll(a Actor, pollID int64) error {
	b, d, err := f.managed(a, pollID)
	if err != nil {
		return err
	}
	if err := f.Polls.Close(pollID); err != nil {
		return err
	}
	f.syncNpolls(b)
	f.modlogPoll(a, b.Name, PollRecord{Action: PollClosed, Title: d.Title})
	return nil
}

func (f *Flows) RemovePoll(a Actor, pollID int64, reason string) error {
	b, d, err := f.managed(a, pollID)
	if err != nil {
		return err
	}
	if err := f.Polls.Remove(pollID); err != nil {
		return err
	}
	f.syncNpolls(b)
	votes := 0
	for _, o := range d.Options {
		votes += o.Votes
	}
	f.modlogPoll(a, b.Name, PollRecord{PollRemoved, d.Title, votes, oneLine(reason)})
	return nil
}

func (f *Flows) RemovePolls(a Actor, board, reason string) (int, error) {
	b, err := f.moderated(a, board)
	if err != nil {
		return 0, err
	}
	polls, err := f.Polls.OpenPolls(b.ID, 0)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, p := range polls {
		if err = f.Polls.Remove(p.ID); err != nil {
			break
		}
		n++
	}
	f.syncNpolls(b)
	if n > 0 {
		f.modlogPoll(a, b.Name, PollRecord{Action: PollsRemoved, Count: n, Reason: oneLine(reason)})
	}
	return n, err
}
