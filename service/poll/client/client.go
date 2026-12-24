// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package client talks to poll.svc over its UNIX domain socket (UTF-8).
// Errors start with the name poll.svc gives (couldnt_find_poll, ...), or are
// "bbs_poll_unavailable: why".
package client

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

type Client struct {
	SockPath string
}

type Brief struct {
	ID         int64
	CloseAt    int64
	MaxChoices int
	PostID     int32
	Voted      bool
	Skipped    bool
	Private    bool
	Title      string
}

type Option struct {
	ID    int64
	Votes int
	Text  string
}

type Voter struct {
	PersonID uint64
	Time     int64
	IP       string
	Choices  []int64
	Comment  string
}

type Detail struct {
	Brief
	CommunityID      int32
	Board            string
	CreatorID        uint64
	Status           string
	Removed          bool
	Published        int64
	Closed           int64
	RegisteredBefore int64
	MinLoginDays     int
	MaxBadpost       int
	Kind             string
	PetitionType     string
	Options          []Option
	LogVoter         bool
	LogIP            bool
	LogTime          bool
	LogChoice        bool
	Voters           int
	VoterList        []Voter
	Body             string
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

func (c *Client) call(header string, payload []byte) ([]byte, error) {
	conn, err := net.DialTimeout("unix", c.SockPath, 2*time.Second)
	if err != nil {
		return nil, fmt.Errorf("bbs_poll_unavailable: %w", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	if _, err := io.WriteString(conn, header+"\n"); err != nil {
		return nil, fmt.Errorf("bbs_poll_unavailable: %w", err)
	}
	if len(payload) > 0 {
		if _, err := conn.Write(payload); err != nil {
			return nil, fmt.Errorf("bbs_poll_unavailable: %w", err)
		}
	}
	r := bufio.NewReader(conn)
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, fmt.Errorf("bbs_poll_unavailable: %w", err)
	}
	line = strings.TrimSpace(line)
	if strings.HasPrefix(line, "ERR ") {
		return nil, errors.New(strings.TrimPrefix(line, "ERR "))
	}
	if !strings.HasPrefix(line, "OK ") {
		return nil, fmt.Errorf("bbs_poll_unavailable: bad reply %q", line)
	}
	n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "OK ")))
	if err != nil || n < 0 {
		return nil, fmt.Errorf("bbs_poll_unavailable: bad length %q", line)
	}
	if n == 0 {
		return nil, nil
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, fmt.Errorf("bbs_poll_unavailable: %w", err)
	}
	return buf, nil
}

func (c *Client) OpenPolls(communityID int32, personID uint64) ([]Brief, error) {
	data, err := c.call(fmt.Sprintf("GET_POLLS %d %d", communityID, personID), nil)
	if err != nil {
		return nil, err
	}
	out := make([]Brief, 0)
	for _, line := range strings.Split(string(data), "\n") {
		if line == "" {
			continue
		}
		if b, ok := parseBrief(line); ok {
			out = append(out, b)
		}
	}
	return out, nil
}

func (c *Client) Get(pollID int64, personID uint64) (Detail, error) {
	data, err := c.call(fmt.Sprintf("GET_POLL %d %d", pollID, personID), nil)
	if err != nil {
		return Detail{}, err
	}
	return parseDetail(data)
}

func (c *Client) GetByPost(postID int32, personID uint64) (Detail, error) {
	data, err := c.call(fmt.Sprintf("GET_POLL_BY_POST %d %d", postID, personID), nil)
	if err != nil {
		return Detail{}, err
	}
	return parseDetail(data)
}

func (c *Client) SetPostID(pollID int64, postID int32) error {
	_, err := c.call(fmt.Sprintf("SET_POLL_POST %d %d", pollID, postID), nil)
	return err
}

func (c *Client) Results(pollID int64) (Detail, error) {
	data, err := c.call(fmt.Sprintf("GET_POLL_RESULTS %d", pollID), nil)
	if err != nil {
		return Detail{}, err
	}
	return parseDetail(data)
}

func (c *Client) Create(p NewPoll) (int64, error) {
	var pl bytes.Buffer
	one := func(k, v string) {
		v = strings.ReplaceAll(strings.ReplaceAll(v, "\r", " "), "\n", " ")
		fmt.Fprintf(&pl, "%s %s\n", k, v)
	}
	one("board", p.Board)
	if p.PostID > 0 {
		fmt.Fprintf(&pl, "post_id %d\n", p.PostID)
	}
	one("title", p.Title)
	fmt.Fprintf(&pl, "close_at %d\n", p.CloseAt)
	fmt.Fprintf(&pl, "max_choices %d\n", p.MaxChoices)
	if p.Private {
		pl.WriteString("private 1\n")
	}
	if p.RegisteredBefore > 0 {
		fmt.Fprintf(&pl, "registered_before %d\n", p.RegisteredBefore)
	}
	if p.MinLoginDays > 0 {
		fmt.Fprintf(&pl, "min_login_days %d\n", p.MinLoginDays)
	}
	if p.Kind != "" {
		one("kind", p.Kind)
	}
	if p.PetitionType != "" {
		one("petition_type", p.PetitionType)
	}
	if p.Kind == "petition" || p.MaxBadpost >= 0 {
		fmt.Fprintf(&pl, "max_badpost %d\n", p.MaxBadpost)
	}
	b01 := func(b bool) int {
		if b {
			return 1
		}
		return 0
	}
	fmt.Fprintf(&pl, "log %d %d %d %d\n", b01(p.LogVoter), b01(p.LogIP), b01(p.LogTime), b01(p.LogChoice))
	for _, o := range p.Options {
		o = strings.TrimSpace(o)
		if o != "" {
			one("option", o)
		}
	}
	if p.Body != "" {
		fmt.Fprintf(&pl, "body %d\n%s", len(p.Body), p.Body)
	}
	hdr := fmt.Sprintf("CREATE_POLL %d %d %d", p.CommunityID, p.CreatorID, pl.Len())
	data, err := c.call(hdr, pl.Bytes())
	if err != nil {
		return 0, err
	}
	id, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("bbs_poll_unavailable: bad poll id %q", string(data))
	}
	return id, nil
}

func (c *Client) Vote(pollID int64, personID uint64, choices []int64, ip, comment string) error {
	var pl bytes.Buffer
	for _, ch := range choices {
		fmt.Fprintf(&pl, "choice %d\n", ch)
	}
	if ip != "" {
		fmt.Fprintf(&pl, "ip %s\n", ip)
	}
	if comment != "" {
		fmt.Fprintf(&pl, "comment %d\n%s", len(comment), comment)
	}
	hdr := fmt.Sprintf("CREATE_POLL_VOTE %d %d %d", pollID, personID, pl.Len())
	_, err := c.call(hdr, pl.Bytes())
	return err
}

func (c *Client) Close(pollID int64) error {
	_, err := c.call(fmt.Sprintf("CLOSE_POLL %d", pollID), nil)
	return err
}

func (c *Client) Remove(pollID int64) error {
	_, err := c.call(fmt.Sprintf("REMOVE_POLL %d", pollID), nil)
	return err
}

func parseBrief(line string) (Brief, bool) {
	f := strings.SplitN(line, "\t", 6)
	if len(f) < 6 {
		return Brief{}, false
	}
	id, err := strconv.ParseInt(f[0], 10, 64)
	if err != nil {
		return Brief{}, false
	}
	closeAt, _ := strconv.ParseInt(f[1], 10, 64)
	maxChoices, _ := strconv.Atoi(f[2])
	flags := f[3]
	postID, _ := strconv.ParseInt(f[4], 10, 32)
	return Brief{
		ID:         id,
		CloseAt:    closeAt,
		MaxChoices: maxChoices,
		PostID:     int32(postID),
		Voted:      strings.Contains(flags, "v"),
		Skipped:    strings.Contains(flags, "s"),
		Private:    strings.Contains(flags, "p"),
		Title:      f[5],
	}, true
}

func parseDetail(data []byte) (Detail, error) {
	var d Detail
	d.MaxBadpost = -1
	d.Options = make([]Option, 0)
	voterIdx := map[uint64]int{}
	r := bufio.NewReader(bytes.NewReader(data))
	for {
		line, err := r.ReadString('\n')
		if err != nil && len(line) == 0 {
			break
		}
		line = strings.TrimSuffix(line, "\n")
		switch {
		case strings.HasPrefix(line, "poll "):
			f := strings.Fields(line)
			if len(f) >= 8 {
				cid, _ := strconv.ParseInt(f[1], 10, 32)
				d.CommunityID = int32(cid)
				d.CreatorID, _ = strconv.ParseUint(f[2], 10, 64)
				d.Status = f[3]
				d.Removed = f[4] == "1"
				d.Published, _ = strconv.ParseInt(f[5], 10, 64)
				d.Closed, _ = strconv.ParseInt(f[6], 10, 64)
				if f[7] != "-" {
					d.Board = f[7]
				}
			}
		case strings.HasPrefix(line, "limits "):
			f := strings.Fields(line)
			if len(f) >= 4 {
				d.Private = f[1] == "1"
				d.RegisteredBefore, _ = strconv.ParseInt(f[2], 10, 64)
				d.MinLoginDays, _ = strconv.Atoi(f[3])
			}
		case strings.HasPrefix(line, "kind "):
			f := strings.Fields(line)
			if len(f) >= 2 {
				d.Kind = f[1]
			}
			if len(f) >= 3 {
				d.MaxBadpost, _ = strconv.Atoi(f[2])
			}
		case strings.HasPrefix(line, "petition_type "):
			d.PetitionType = strings.TrimSpace(strings.TrimPrefix(line, "petition_type "))
		case strings.HasPrefix(line, "option "):
			rest := strings.TrimPrefix(line, "option ")
			f := strings.Split(rest, "\t")
			if len(f) == 2 {
				oid, _ := strconv.ParseInt(f[0], 10, 64)
				d.Options = append(d.Options, Option{ID: oid, Text: f[1]})
			} else if len(f) >= 3 {
				oid, _ := strconv.ParseInt(f[0], 10, 64)
				votes, _ := strconv.Atoi(f[1])
				d.Options = append(d.Options, Option{ID: oid, Votes: votes, Text: f[2]})
			}
		case strings.HasPrefix(line, "voters "):
			d.Voters, _ = strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "voters ")))
		case strings.HasPrefix(line, "body "):
			n, _ := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "body ")))
			if n > 0 {
				buf := make([]byte, n)
				_, _ = io.ReadFull(r, buf)
				d.Body = string(buf)
			}
		case strings.HasPrefix(line, "voter "):
			rest := strings.TrimPrefix(line, "voter ")
			f := strings.Split(rest, "\t")
			if len(f) >= 4 {
				var v Voter
				v.PersonID, _ = strconv.ParseUint(f[0], 10, 64)
				v.Time, _ = strconv.ParseInt(f[1], 10, 64)
				v.IP = f[2]
				if f[3] != "" {
					for _, s := range strings.Split(f[3], ",") {
						if cid, err := strconv.ParseInt(s, 10, 64); err == nil {
							v.Choices = append(v.Choices, cid)
						}
					}
				}
				if v.PersonID > 0 {
					voterIdx[v.PersonID] = len(d.VoterList)
				}
				d.VoterList = append(d.VoterList, v)
			}
		case strings.HasPrefix(line, "comment "):
			f := strings.Fields(line)
			if len(f) >= 3 {
				pid, _ := strconv.ParseUint(f[1], 10, 64)
				n, _ := strconv.Atoi(f[2])
				if n > 0 {
					buf := make([]byte, n)
					_, _ = io.ReadFull(r, buf)
					if idx, ok := voterIdx[pid]; ok {
						d.VoterList[idx].Comment = string(buf)
					}
				}
			}
		case strings.HasPrefix(line, "log "):
			if f := strings.Fields(line); len(f) >= 5 {
				d.LogVoter, d.LogIP, d.LogTime, d.LogChoice = f[1] == "1", f[2] == "1", f[3] == "1", f[4] == "1"
			}
		case strings.Contains(line, "\t"):
			if b, ok := parseBrief(line); ok {
				d.Brief = b
			}
		}
		if err != nil {
			break
		}
	}
	return d, nil
}
