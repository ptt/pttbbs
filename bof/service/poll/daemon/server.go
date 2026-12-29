// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package daemon serves the board polls, by package svcrpc. Persons are
// person IDs of person.svc (0: nobody); times are Unix seconds. The commands
// and their fields (those with a ? may be left out):
//
//	CREATE_POLL             community_id creator_id title option... body
//	                        close_at max_choices community_name? post_id?
//	                        private? registered_before? min_login_days?
//	                        max_badpost? kind? petition_type? log_voter?
//	                        log_ip? log_time? log_choice?  -> poll_id
//	SET_POLL_POST           poll_id post_id
//	GET_POLLS               community_id person_id         -> json (client.Brief...)
//	GET_POLL                poll_id person_id              -> json (client.Detail), body
//	GET_POLL_BY_POST        post_id person_id              -> the same, with votes
//	HAS_UNVOTED             community_id person_id         -> unvoted
//	CREATE_POLL_VOTE        poll_id person_id choice... ip? comment?
//	SKIP_POLL               poll_id person_id
//	CLOSE_POLL              poll_id        (its report is due)
//	REMOVE_POLL             poll_id        (cancelled)
//	REMOVE_COMMUNITY_POLLS  community_id   -> removed, how many open ones
//	                                          were cancelled
//	GET_POLL_RESULTS        poll_id        -> json (client.Detail), body
//	LIST_DUE_REPORTS                       -> poll_id...
//	LIST_POLLS              open?          -> json (client.Listed...), of all
//	                                          boards, for operators
//	ACK_POLL_REPORT         poll_id post_id
//	BACKUP                  name?          -> path, the backup dir
//
// Errors have Lemmy's names where it has them. When polls close (on time or
// by CLOSE_POLL) the server runs ReportCmd, which takes the due reports with
// LIST_DUE_REPORTS and ACK_POLL_REPORT.
package daemon

import (
	"cmp"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/service/poll/client"
	"bof/service/poll/protocol"
	"bof/service/poll/store"
)

// SocketPath is where poll.svc listens.
func SocketPath(bbsHome string) string {
	return filepath.Join(bbsHome, "run", "poll.svc.sock")
}

type Server struct {
	*svcrpc.Server
	store  *store.Store
	done   chan struct{}
	wake   chan struct{}
	report chan struct{}
	// ReportCmd posts the reports of closed polls (see Report), run in
	// ReportDir; "" for none.
	ReportCmd string
	ReportDir string
	// BackupDir holds what BACKUP <name> makes; "" for no BACKUP.
	BackupDir string
	// Now is the clock (tests set it).
	Now func() time.Time
}

func NewServer(st *store.Store) *Server {
	s := &Server{store: st, Now: time.Now, done: make(chan struct{}),
		wake: make(chan struct{}, 1), report: make(chan struct{}, 1)}
	s.Server = &svcrpc.Server{Name: "poll.svc", MaxRequest: 2 << 20, Handle: s.handle}
	return s
}

func (s *Server) now() int64 { return s.Now().Unix() }

// maxSleep bounds a wait for the next close_at, against clock jumps.
const maxSleep = time.Hour

// CloseDue closes each poll when its time is up: it sleeps until the next
// close_at, or until a poll is opened, until Stop.
func (s *Server) CloseDue() {
	t := time.NewTimer(0)
	defer t.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-t.C:
		case <-s.wake:
			if !t.Stop() {
				select {
				case <-t.C:
				default:
				}
			}
		}
		if ids, err := s.store.CloseDue(s.now()); err != nil {
			log.Printf("[poll.svc] close due: %v", err)
		} else if len(ids) > 0 {
			log.Printf("[poll.svc] closed %v", ids)
			s.requestReport()
		}
		wait := maxSleep
		if next, err := s.store.NextCloseAt(); err != nil {
			log.Printf("[poll.svc] next close: %v", err)
			wait = time.Minute
		} else if next > 0 {
			wait = min(wait, max(time.Duration(next-s.now())*time.Second, 0))
		}
		t.Reset(wait)
	}
}

// poke wakes CloseDue to look at the next close_at again.
func (s *Server) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Server) Stop() {
	select {
	case <-s.done:
	default:
		close(s.done)
	}
	s.Server.Stop()
}

func refused(err error) error {
	for _, e := range []error{store.ErrNotFound, store.ErrClosed, store.ErrAlreadyVoted,
		store.ErrBadChoice, store.ErrInvalid} {
		if errors.Is(err, e) {
			return e
		}
	}
	log.Printf("[poll.svc] %v", err)
	return errors.New("couldnt_update_poll")
}

func brief(p *store.Poll) client.Brief {
	return client.Brief{ID: p.ID, CloseAt: p.CloseAt, MaxChoices: p.MaxChoices, PostID: p.PostID,
		Voted: p.Voted, Skipped: p.Skipped, Private: p.Private, Title: store.OneLine(p.Title)}
}

func detail(p *store.Poll, votes bool) client.Detail {
	d := client.Detail{Brief: brief(p), CommunityID: p.CommunityID,
		Board:     strings.ReplaceAll(store.OneLine(p.Board), " ", ""),
		CreatorID: p.CreatorID, Status: p.Status, Removed: p.Removed, Published: p.Published, Closed: p.Closed,
		RegisteredBefore: p.RegisteredBefore, MinLoginDays: p.MinLoginDays, MaxBadpost: p.MaxBadpost,
		PetitionType: store.OneLine(p.PetitionType),
		LogVoter:     p.LogVoter, LogIP: p.LogIP, LogTime: p.LogTime, LogChoice: p.LogChoice,
		Options: make([]client.Option, len(p.Options))}
	if p.Kind == "petition" || p.MaxBadpost >= 0 {
		d.Kind = p.Kind
	}
	for i, o := range p.Options {
		d.Options[i] = client.Option{ID: o.ID, Text: store.OneLine(o.Text)}
		if votes {
			d.Options[i].Votes = o.Votes
		}
	}
	return d
}

// results is a poll's results, with of the ballots only what the poll logs;
// comments always have their person, as the BBS reports them.
func results(res *store.Results) client.Detail {
	p := res.Poll
	d := detail(p, true)
	d.Voters = len(res.Voters)
	logs := p.LogVoter || p.LogIP || p.LogTime || p.LogChoice
	for _, v := range res.Voters {
		if logs {
			var out client.Voter
			if p.LogVoter {
				out.PersonID = v.PersonID
			}
			if p.LogTime {
				out.Time = v.Published
			}
			if p.LogIP {
				out.IP = store.OneLine(v.IP)
			}
			if p.LogChoice {
				out.Choices = v.Choices
			}
			d.VoterList = append(d.VoterList, out)
		}
		if v.Comment != "" {
			d.Comments = append(d.Comments, client.Comment{PersonID: v.PersonID, Text: v.Comment})
		}
	}
	return d
}

func (s *Server) handle(cmd string, r *svcrpc.Request) (svcmsg.Msg, error) {
	c, ok := commands[cmd]
	if !ok {
		return nil, svcrpc.ErrUnknownCommand
	}
	r.Need(c.need...)
	a := &args{Request: r,
		poll:      r.Int("poll_id"),
		community: int32(r.Int("community_id")),
		post:      int32(r.Int("post_id")),
		person:    r.Uint("person_id", 64)}
	if err := r.Err(); err != nil {
		return nil, err
	}
	m, err := c.do(s, a)
	if err != nil && err != r.Err() {
		err = refused(err)
	}
	return m, err
}

// args is a request, with the IDs that most commands take.
type args struct {
	*svcrpc.Request
	poll            int64
	community, post int32
	person          uint64
}

type command struct {
	need []string
	do   func(s *Server, a *args) (svcmsg.Msg, error)
}

var commands = map[string]command{
	protocol.CmdCreatePoll: {[]string{"community_id", "creator_id"}, func(s *Server, a *args) (m svcmsg.Msg, err error) {
		maxBadpost := -1
		if _, ok := a.Get("max_badpost"); ok {
			maxBadpost = int(a.Int("max_badpost"))
		}
		p := &store.Poll{
			CommunityID: a.community, CreatorID: a.Uint("creator_id", 64), Board: a.Text("community_name"),
			PostID: a.post, Title: a.Raw("title"), Body: a.Raw("body"),
			MaxChoices: int(a.Int("max_choices")), Published: s.now(),
			CloseAt: a.Int("close_at"), Private: a.Bool("private"),
			RegisteredBefore: a.Int("registered_before"),
			MinLoginDays:     int(a.Int("min_login_days")),
			LogVoter:         a.Bool("log_voter"), LogIP: a.Bool("log_ip"),
			LogTime: a.Bool("log_time"), LogChoice: a.Bool("log_choice"),
			Kind: a.Text("kind"), PetitionType: a.Raw("petition_type"),
			MaxBadpost: maxBadpost,
		}
		if err := a.Err(); err != nil {
			return nil, err
		}
		if !utf8.ValidString(p.Title) || !utf8.ValidString(p.Body) || !utf8.ValidString(p.PetitionType) {
			return nil, store.ErrInvalid
		}
		var opts []string
		for _, f := range a.Msg {
			if f.Key == "option" {
				if !utf8.Valid(f.Value) {
					return nil, store.ErrInvalid
				}
				opts = append(opts, string(f.Value))
			}
		}
		id, err := s.store.Create(p, opts)
		if err != nil {
			return nil, err
		}
		s.poke()
		m.AddInt("poll_id", id)
		return m, nil
	}},
	protocol.CmdSetPollPost: {[]string{"poll_id", "post_id"}, func(s *Server, a *args) (svcmsg.Msg, error) {
		return nil, s.store.SetPost(a.poll, a.post)
	}},
	protocol.CmdGetPolls: {[]string{"community_id", "person_id"}, func(s *Server, a *args) (m svcmsg.Msg, err error) {
		polls, err := s.store.OpenPolls(a.community, a.person, s.now())
		if err != nil {
			return nil, err
		}
		out := make([]client.Brief, len(polls))
		for i, p := range polls {
			out[i] = brief(p)
		}
		m.AddJSON(out)
		return m, nil
	}},
	protocol.CmdHasUnvoted: {[]string{"community_id", "person_id"}, func(s *Server, a *args) (m svcmsg.Msg, err error) {
		ok, err := s.store.HasUnvoted(a.community, a.person, s.now())
		m.AddBool("unvoted", ok)
		return m, err
	}},
	protocol.CmdGetPoll: {[]string{"poll_id", "person_id"}, func(s *Server, a *args) (m svcmsg.Msg, err error) {
		p, err := s.store.Get(a.poll, a.person)
		if err != nil {
			return nil, err
		}
		m.AddJSON(detail(p, false))
		m.Add("body", p.Body)
		return m, nil
	}},
	protocol.CmdGetPollByPost: {[]string{"post_id", "person_id"}, func(s *Server, a *args) (m svcmsg.Msg, err error) {
		p, err := s.store.GetByPost(a.post, a.person)
		if err != nil {
			return nil, err
		}
		m.AddJSON(detail(p, true))
		m.Add("body", p.Body)
		return m, nil
	}},
	protocol.CmdCreatePollVote: {[]string{"poll_id", "person_id"}, func(s *Server, a *args) (svcmsg.Msg, error) {
		choices := a.Ints("choice")
		if err := a.Err(); err != nil {
			return nil, err
		}
		comment := a.Raw("comment")
		if !utf8.ValidString(comment) {
			return nil, store.ErrInvalid
		}
		return nil, s.store.Vote(a.poll, a.person, choices, store.OneLine(a.Text("ip")), comment, s.now())
	}},
	protocol.CmdSkipPoll: {[]string{"poll_id", "person_id"}, func(s *Server, a *args) (svcmsg.Msg, error) {
		return nil, s.store.Skip(a.poll, a.person)
	}},
	protocol.CmdClosePoll: {[]string{"poll_id"}, func(s *Server, a *args) (svcmsg.Msg, error) {
		if err := s.store.ClosePoll(a.poll, s.now()); err != nil {
			return nil, err
		}
		s.requestReport()
		return nil, nil
	}},
	protocol.CmdRemovePoll: {[]string{"poll_id"}, func(s *Server, a *args) (svcmsg.Msg, error) {
		return nil, s.store.RemovePoll(a.poll, s.now())
	}},
	protocol.CmdRemoveCommunityPolls: {[]string{"community_id"}, func(s *Server, a *args) (m svcmsg.Msg, err error) {
		n, err := s.store.RemoveOpen(a.community, s.now())
		m.AddInt("removed", int64(n))
		return m, err
	}},
	protocol.CmdGetPollResults: {[]string{"poll_id"}, func(s *Server, a *args) (m svcmsg.Msg, err error) {
		res, err := s.store.Results(a.poll)
		if err != nil {
			return nil, err
		}
		m.AddJSON(results(res))
		m.Add("body", res.Poll.Body)
		return m, nil
	}},
	protocol.CmdListDueReports: {nil, func(s *Server, a *args) (m svcmsg.Msg, err error) {
		ids, err := s.store.DueReports()
		for _, id := range ids {
			m.AddInt("poll_id", id)
		}
		return m, err
	}},
	protocol.CmdListPolls: {nil, func(s *Server, a *args) (m svcmsg.Msg, err error) {
		open := a.Bool("open")
		if err := a.Err(); err != nil {
			return nil, err
		}
		polls, err := s.store.ListPolls(open)
		if err != nil {
			return nil, err
		}
		out := make([]client.Listed, len(polls))
		for i, p := range polls {
			out[i] = client.Listed{ID: p.ID, CommunityID: p.CommunityID, Board: store.OneLine(p.Board),
				Status: p.Status, Removed: p.Removed, Private: p.Private,
				ReportDue: p.Status == "closed" && !p.Reported,
				Published: p.Published, CloseAt: p.CloseAt, Closed: p.Closed,
				Voters: p.VoterCount, PostID: p.PostID, Title: store.OneLine(p.Title)}
		}
		m.AddJSON(out)
		return m, nil
	}},
	protocol.CmdAckPollReport: {[]string{"poll_id", "post_id"}, func(s *Server, a *args) (svcmsg.Msg, error) {
		return nil, s.store.AckReport(a.poll, a.post)
	}},
	protocol.CmdBackup: {nil, func(s *Server, a *args) (m svcmsg.Msg, err error) {
		name := cmp.Or(a.Text("name"), s.Now().Format("20060102-150405"))
		if s.BackupDir == "" || strings.ContainsAny(name, "/\\ \t\r\n") || name == "." || name == ".." ||
			name == "latest" || strings.Contains(name, ".tmp-") {
			return nil, store.ErrInvalid
		}
		dir := filepath.Join(s.BackupDir, name)
		if err := os.MkdirAll(s.BackupDir, 0755); err != nil {
			return nil, err
		}
		if err := s.store.Backup(dir); err != nil {
			return nil, err
		}
		log.Printf("[poll.svc] backup in %s", dir)
		m.Add("path", dir)
		return m, nil
	}},
}
