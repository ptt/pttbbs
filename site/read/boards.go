// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package read is what others read of the BBS without asking bof.svc, for
// it would cost them an IPC: boards, accounts and their files, from the SHM,
// the files and the services, without cgo or a lock. It never writes, and
// goes by the rules of package policy; gen/formats.c has those of C to
// compare with.
package read

import (
	"fmt"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"bof-site/siteconst"
	"bof-site/policy"
	"bof-site/shm"
	"bof-site/big5uao"
	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/service/friend/protocol"
	"bof/service/person/client"
)

type Reader struct {
	// Default reads for who is not logged in.
	Default policy.Person

	home    string // BBSHOME
	shm     *shm.SHM
	persons shm.Persons
	person  *client.Client
	friends friendCache
	bans    banList
}

// Guest and Member are the readers without an account. They see boards for
// adults: the UI asks them their age.
var (
	Guest  = policy.Person{ShowNSFW: true}
	Member = policy.Person{
		Perms:    siteconst.PERM_DEFAULT | siteconst.PERM_ACCEPTED | siteconst.PERM_POST,
		ShowNSFW: true,
	}
)

// Open attaches the SHM of the BBS running at bbsHome.
func Open(bbsHome string) (*Reader, error) {
	shm, err := shm.Open()
	if err != nil {
		return nil, fmt.Errorf("%w (is the BBS running?)", err)
	}
	return &Reader{
		Default: Guest,
		home:    bbsHome,
		shm:     shm,
		person:  client.New(client.SocketPath(bbsHome)),
		friends: friendCache{socket: filepath.Join(bbsHome, "run", "friend.svc.sock")},
	}, nil
}

// Community is a board as its reader sees it.
type Community struct {
	BoardID              int
	GroupID              int
	Name                 string
	Class                string
	Title                string
	NSFW                 bool
	Posts                int
	LastPost             int64
	Rating               bool // takes votes (pushes)
	Downvote             bool // takes boos too
	CanModerate          bool
	Hidden               bool
	Npolls               int
	Bmcount              bool
	CommentsEnabled      bool
	CommentEditEnabled   bool
	Bnote                bool
	PetitionLimitLogins  int
	PetitionLimitBadpost int
	PostLimitLogins      int
	PostLimitBadpost     int
	Cooldown             bool
	RestrictedPost       bool
	NoReply              bool
	NoSelfDel            bool
	Petition             bool
	Moderators           []string
}

// reader is who user is, "" the default one.
func (s *Reader) reader(user string) (policy.Person, error) {
	if user == "" {
		return s.Default, nil
	}
	p, err := s.Person(user)
	if err != nil {
		return policy.Person{}, err
	}
	return p.policy(), nil
}

// canRead is for boards, not groups. What the BBS lets one read but does
// not list (hidden boards) is not there.
func (s *Reader) canRead(p *policy.Person, b shm.Board, pb *policy.Board) error {
	if pb.Attr&(siteconst.BRD_GROUPBOARD|siteconst.BRD_SYMBOLIC|siteconst.BRD_ANONYMOUS) != 0 {
		return policy.ErrNoCommunity
	}
	rule, err := policy.CanRead(p, pb, func() bool { return s.isFriend(b.BID, p.ID) })
	if err == nil && rule != policy.RuleNone {
		return policy.ErrNoCommunity
	}
	return err
}

func (s *Reader) moderators(pb *policy.Board) []string {
	var names []string
	for _, id := range pb.Moderators[:pb.NModerators] {
		if e, ok := s.persons.ByID(id); ok && e.Name != "" {
			names = append(names, e.Name)
		}
	}
	return names
}

// limitBadpost is a limit of bad posts as kept (255 less it, 0 none); -1 if
// there is none.
func limitBadpost(v uint8) int {
	if v == 0 {
		return -1
	}
	return 255 - int(v)
}

func (s *Reader) community(p *policy.Person, b shm.Board, pb *policy.Board) Community {
	is := func(attr uint32) bool { return pb.Attr&attr != 0 }
	posts, last := s.shm.Posts(b.BID)
	return Community{
		BoardID:              b.BID,
		GroupID:              b.GID(),
		Name:                 b.Name(),
		Class:                big5uao.Decode(b.Class()),
		Title:                big5uao.Decode(b.Title()),
		NSFW:                 is(siteconst.BRD_OVER18),
		Posts:                posts,
		LastPost:             last,
		Rating:               is(siteconst.BRD_SCORE),
		Downvote:             is(siteconst.BRD_SCORE) && !is(siteconst.BRD_NO_DOWNVOTE),
		CanModerate:          s.mayModerate(p, b, pb),
		Hidden:               is(siteconst.BRD_HIDE),
		Npolls:               b.Polls(),
		Bmcount:              is(siteconst.BRD_BMCOUNT),
		CommentsEnabled:      !is(siteconst.BRD_NO_COMMENTS),
		CommentEditEnabled:   !is(siteconst.BRD_COMMENT_READONLY),
		Bnote:                b.ShowsNotes(),
		PetitionLimitLogins:  int(b.PetitionLimitLogins()) * 10,
		PetitionLimitBadpost: limitBadpost(b.PetitionLimitBadpost()),
		PostLimitLogins:      int(b.PostLimitLogins()) * 10,
		PostLimitBadpost:     limitBadpost(b.PostLimitBadpost()),
		Cooldown:             is(siteconst.BRD_COOLDOWN),
		RestrictedPost:       is(siteconst.BRD_RESTRICTEDPOST),
		NoReply:              is(siteconst.BRD_NOREPLY),
		NoSelfDel:            is(siteconst.BRD_NOSELFDELPOST),
		Petition:             is(siteconst.BRD_PETITION),
		Moderators:           s.moderators(pb),
	}
}

// List gives every board user ("" the default reader) may read.
func (s *Reader) List(user string) []Community {
	p, err := s.reader(user)
	if err != nil {
		return nil
	}
	n := s.shm.BoardCount()
	out := make([]Community, 0, n)
	for bid := 1; bid <= n; bid++ {
		b, ok := s.shm.Board(bid)
		if !ok {
			continue
		}
		pb := policy.BoardOf(b)
		if s.canRead(&p, b, &pb) == nil {
			out = append(out, s.community(&p, b, &pb))
		}
	}
	return out
}

// readable is the board named name, if p may read it.
func (s *Reader) readable(p *policy.Person, name string) (b shm.Board, pb policy.Board, err error) {
	b, ok := s.shm.FindBoard(name)
	if !ok {
		return b, pb, policy.ErrNoCommunity
	}
	pb = policy.BoardOf(b)
	return b, pb, s.canRead(p, b, &pb)
}

func (s *Reader) mayModerate(p *policy.Person, b shm.Board, pb *policy.Board) bool {
	return policy.MayModerate(p, pb, func() bool { return policy.IsGroupOp(p, s.shm, b) })
}

// Get gives the board named name, if user may read it.
func (s *Reader) Get(user, name string) (Community, error) {
	p, err := s.reader(user)
	if err != nil {
		return Community{}, err
	}
	b, pb, err := s.readable(&p, name)
	if err != nil {
		return Community{}, err
	}
	return s.community(&p, b, &pb), nil
}

// Moderators gives the userids of the moderators of a board, for the
// gateway itself: it does not check who may read the board.
func (s *Reader) Moderators(name string) []string {
	b, ok := s.shm.FindBoard(name)
	if !ok {
		return nil
	}
	pb := policy.BoardOf(b)
	return s.moderators(&pb)
}

// friendCache has the hidden boards that persons are friends of.
type friendCache struct {
	socket string
	mu     sync.Mutex
	of     map[uint32]friendBoards
}

type friendBoards struct {
	gen  uint32
	at   time.Time
	bids map[int]bool
}

const (
	friendsTTL      = time.Hour // lists change the generation at once
	friendsRetry    = 5 * time.Second
	maxFriendsCache = 4096
)

// isFriend tells whether a person is a friend of a hidden board: no, if
// friend.svc cannot tell.
func (s *Reader) isFriend(bid int, person uint32) bool {
	c := &s.friends
	gen := s.shm.HiddenFriendsGeneration()
	c.mu.Lock()
	f, ok := c.of[person]
	c.mu.Unlock()
	ttl := friendsTTL
	if f.bids == nil {
		ttl = friendsRetry
	}
	if !ok || f.gen != gen || time.Since(f.at) >= ttl {
		bids, err := c.ask(person)
		if err != nil {
			bids = nil
		}
		f = friendBoards{gen, time.Now(), bids}
		c.mu.Lock()
		if c.of == nil || len(c.of) >= maxFriendsCache {
			c.of = map[uint32]friendBoards{}
		}
		c.of[person] = f
		c.mu.Unlock()
	}
	return f.bids[bid]
}

func (c *friendCache) ask(person uint32) (map[int]bool, error) {
	var m svcmsg.Msg
	m.AddInt("uid", int64(person))
	r, err := svcrpc.Call(c.socket, 2*time.Second, protocol.CmdHBFLUser, m)
	if err != nil {
		return nil, fmt.Errorf("friend.svc: %w", err)
	}
	bids := map[int]bool{}
	for _, v := range r.Texts("bid") {
		if bid, err := strconv.Atoi(v); err == nil {
			bids[bid] = true
		}
	}
	return bids, nil
}
