// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package client asks poll.svc (UTF-8); see package daemon for the commands.
// It has the types that poll.svc gives in JSON. Errors start with the name
// poll.svc gives (couldnt_find_poll, ...), or are "bbs_poll_unavailable: why".
package client

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/service/poll/protocol"
)

type Client struct {
	SockPath string
}

// Brief is a poll as listed; Voted and Skipped are those of the person asked
// about.
type Brief struct {
	ID         int64  `json:"id"`
	CloseAt    int64  `json:"close_at"`
	MaxChoices int    `json:"max_choices"`
	PostID     int32  `json:"post_id"`
	Voted      bool   `json:"voted"`
	Skipped    bool   `json:"skipped"`
	Private    bool   `json:"private"`
	Title      string `json:"title"`
}

type Option struct {
	ID    int64  `json:"id"`
	Votes int    `json:"votes,omitempty"`
	Text  string `json:"text"`
}

// Voter is a ballot as the poll logs it: what it does not log is 0 or empty.
type Voter struct {
	PersonID uint64  `json:"person_id"`
	Time     int64   `json:"time"`
	IP       string  `json:"ip"`
	Choices  []int64 `json:"choices"`
	Comment  string  `json:"-"` // from Comments, if the poll logs who voted
}

// Comment always has its person, as the BBS reports them.
type Comment struct {
	PersonID uint64 `json:"person_id"`
	Text     string `json:"text"`
}

// Detail is a poll, with the ballots only of GET_POLL_RESULTS. The lists are
// last, as the C client looks for one key at a time.
type Detail struct {
	Brief
	CommunityID      int32     `json:"community_id"`
	Board            string    `json:"community_name"`
	CreatorID        uint64    `json:"creator_id"`
	Status           string    `json:"status"`
	Removed          bool      `json:"removed"`
	Published        int64     `json:"published"`
	Closed           int64     `json:"closed"`
	RegisteredBefore int64     `json:"registered_before"`
	MinLoginDays     int       `json:"min_login_days"`
	MaxBadpost       int       `json:"max_badpost"` // -1: unlimited
	Kind             string    `json:"kind"`
	PetitionType     string    `json:"petition_type"`
	LogVoter         bool      `json:"log_voter"`
	LogIP            bool      `json:"log_ip"`
	LogTime          bool      `json:"log_time"`
	LogChoice        bool      `json:"log_choice"`
	Voters           int       `json:"voters"`
	Options          []Option  `json:"options"`
	VoterList        []Voter   `json:"voter_list"`
	Comments         []Comment `json:"comments"`
	Body             string    `json:"-"` // the field "body"
}

// Listed is a poll of any board, for operators.
type Listed struct {
	ID          int64  `json:"id"`
	CommunityID int32  `json:"community_id"`
	Board       string `json:"community_name"`
	Status      string `json:"status"`
	Removed     bool   `json:"removed"`
	Private     bool   `json:"private"`
	ReportDue   bool   `json:"report_due"`
	Published   int64  `json:"published"`
	CloseAt     int64  `json:"close_at"`
	Closed      int64  `json:"closed"`
	Voters      int    `json:"voters"`
	PostID      int32  `json:"post_id"`
	Title       string `json:"title"`
}

type NewPoll struct {
	CommunityID      int32
	CreatorID        uint64
	Board            string
	PostID           int32
	Title            string
	Body             string
	CloseAt          int64
	MaxChoices       int
	Private          bool
	RegisteredBefore int64
	MinLoginDays     int
	MaxBadpost       int // -1: unlimited
	Kind             string
	PetitionType     string
	LogVoter         bool
	LogIP            bool
	LogTime          bool
	LogChoice        bool
	Options          []string
}

func (c *Client) call(cmd string, m svcmsg.Msg) (svcmsg.Msg, error) {
	r, err := svcrpc.Call(c.SockPath, 5*time.Second, cmd, m)
	var e *svcrpc.Error
	if err != nil && !errors.As(err, &e) {
		return nil, fmt.Errorf("bbs_poll_unavailable: %w", err)
	}
	return r, err
}

func (c *Client) onPoll(cmd string, pollID int64) (svcmsg.Msg, error) {
	var m svcmsg.Msg
	m.AddInt("poll_id", pollID)
	return c.call(cmd, m)
}

func addPerson(m *svcmsg.Msg, key string, id uint64) { m.Add(key, strconv.FormatUint(id, 10)) }

func readJSON(r svcmsg.Msg, v any) error {
	if err := r.JSON(v); err != nil {
		return fmt.Errorf("bbs_poll_unavailable: %w", err)
	}
	return nil
}

func (c *Client) OpenPolls(communityID int32, personID uint64) ([]Brief, error) {
	var m svcmsg.Msg
	m.AddInt("community_id", int64(communityID))
	addPerson(&m, "person_id", personID)
	r, err := c.call(protocol.CmdGetPolls, m)
	if err != nil {
		return nil, err
	}
	out := make([]Brief, 0)
	return out, readJSON(r, &out)
}

// ReadDetail reads the reply of GET_POLL, GET_POLL_BY_POST or
// GET_POLL_RESULTS.
func ReadDetail(r svcmsg.Msg) (d Detail, err error) {
	if err := readJSON(r, &d); err != nil {
		return Detail{}, err
	}
	d.Body = r.Text("body")
	voter := map[uint64]int{}
	for i, v := range d.VoterList {
		if v.PersonID > 0 {
			voter[v.PersonID] = i
		}
	}
	for _, c := range d.Comments {
		if i, ok := voter[c.PersonID]; ok {
			d.VoterList[i].Comment = c.Text
		}
	}
	return d, nil
}

func (c *Client) detail(cmd string, m svcmsg.Msg) (Detail, error) {
	r, err := c.call(cmd, m)
	if err != nil {
		return Detail{}, err
	}
	return ReadDetail(r)
}

func (c *Client) Get(pollID int64, personID uint64) (Detail, error) {
	var m svcmsg.Msg
	m.AddInt("poll_id", pollID)
	addPerson(&m, "person_id", personID)
	return c.detail(protocol.CmdGetPoll, m)
}

func (c *Client) GetByPost(postID int32, personID uint64) (Detail, error) {
	var m svcmsg.Msg
	m.AddInt("post_id", int64(postID))
	addPerson(&m, "person_id", personID)
	return c.detail(protocol.CmdGetPollByPost, m)
}

func (c *Client) SetPostID(pollID int64, postID int32) error {
	var m svcmsg.Msg
	m.AddInt("poll_id", pollID)
	m.AddInt("post_id", int64(postID))
	_, err := c.call(protocol.CmdSetPollPost, m)
	return err
}

func (c *Client) Results(pollID int64) (Detail, error) {
	var m svcmsg.Msg
	m.AddInt("poll_id", pollID)
	return c.detail(protocol.CmdGetPollResults, m)
}

func (c *Client) Create(p NewPoll) (int64, error) {
	var m svcmsg.Msg
	one := func(k, v string) { m.Add(k, strings.NewReplacer("\r", " ", "\n", " ").Replace(v)) }
	m.AddInt("community_id", int64(p.CommunityID))
	addPerson(&m, "creator_id", p.CreatorID)
	one("community_name", p.Board)
	m.AddInt("post_id", int64(p.PostID))
	one("title", p.Title)
	m.AddInt("close_at", p.CloseAt)
	m.AddInt("max_choices", int64(p.MaxChoices))
	m.AddBool("private", p.Private)
	m.AddInt("registered_before", p.RegisteredBefore)
	m.AddInt("min_login_days", int64(p.MinLoginDays))
	one("kind", p.Kind)
	one("petition_type", p.PetitionType)
	if p.Kind == "petition" || p.MaxBadpost >= 0 {
		m.AddInt("max_badpost", int64(p.MaxBadpost))
	}
	m.AddBool("log_voter", p.LogVoter)
	m.AddBool("log_ip", p.LogIP)
	m.AddBool("log_time", p.LogTime)
	m.AddBool("log_choice", p.LogChoice)
	for _, o := range p.Options {
		if o = strings.TrimSpace(o); o != "" {
			one("option", o)
		}
	}
	m.Add("body", p.Body)
	r, err := c.call(protocol.CmdCreatePoll, m)
	if err != nil {
		return 0, err
	}
	id := r.Int("poll_id")
	if id <= 0 {
		return 0, errors.New("bbs_poll_unavailable: no poll id")
	}
	return id, nil
}

func (c *Client) Vote(pollID int64, personID uint64, choices []int64, ip, comment string) error {
	var m svcmsg.Msg
	m.AddInt("poll_id", pollID)
	addPerson(&m, "person_id", personID)
	for _, ch := range choices {
		m.AddInt("choice", ch)
	}
	m.Add("ip", ip)
	m.Add("comment", comment)
	_, err := c.call(protocol.CmdCreatePollVote, m)
	return err
}

func (c *Client) Close(pollID int64) error {
	_, err := c.onPoll(protocol.CmdClosePoll, pollID)
	return err
}

func (c *Client) Remove(pollID int64) error {
	_, err := c.onPoll(protocol.CmdRemovePoll, pollID)
	return err
}
