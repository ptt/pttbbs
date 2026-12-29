// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package read is what others read of the BBS without asking bof.svc, for
// it would cost them an IPC: boards, accounts and their files, from the SHM,
// the files and the services, without cgo or a lock. It never writes, and
// goes by the rules of package policy.
package read

import (
	"fmt"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"bof-site/siteconst"
	"bof-site/big5uao"
	"bof-site/policy"
	"bof-site/shm"
	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/service/friend/protocol"
	"bof/service/person/client"
	"bof/siteapi"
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
	FastCommentPause     int
	CommentShowIP        bool
	AlignedComment       bool
	Cplog                bool
	BmMaskContent        bool
	Petition             bool
	Moderators           []string
}

// reader is who user is, "" the default one.
func (s *Reader) reader(user string) (policy.Person, error) {
	if user == "" {
		return s.Default, nil
	}
	return s.PolicyPerson(user)
}

// canRead is for boards, not groups. What the BBS lets one read but does
// not list (hidden boards) is not there.
func (s *Reader) canRead(p *policy.Person, pb *policy.Board) error {
	if pb.Attr&(siteconst.BRD_GROUPBOARD|siteconst.BRD_SYMBOLIC|siteconst.BRD_ANONYMOUS) != 0 {
		return policy.ErrNoCommunity
	}
	v := s.can(p, siteapi.CanSeeCommunity, pb)
	if v.OK() && v.Why != siteapi.DeniedNone {
		return policy.ErrNoCommunity
	}
	return v.Error()
}

// can is for what is about a board alone (nil: about none).
func (s *Reader) can(p *policy.Person, a siteapi.Ability, pb *policy.Board) policy.Verdict {
	return policy.Ask(s, p, a, policy.Target{Board: pb})
}

// Fact is for package policy (policy.Source).
func (s *Reader) Fact(which policy.Fact, p *policy.Person, b *policy.Board) int64 {
	switch {
	case which == policy.FactNow:
		return time.Now().Unix()
	case b == nil:
		return 0
	case which == policy.FactIsFriend && s.isFriend(b.BID, p.ID):
		return 1
	case which == policy.FactGroupRoles && b.GID != b.BID:
		return int64(policy.GroupRoles(p, b.GID, s.policyBoard))
	case which == policy.FactGroupRolesHere:
		return int64(policy.GroupRoles(p, b.BID, s.policyBoard))
	case which == policy.FactMutedUntil:
		return s.mutedUntil(p.Name, b.BID)
	}
	return 0
}

// PolicyPerson and PolicyBoard are for asking the rules, with the Reader as
// their source. They ask no service: this is done for each thing one does.
func (s *Reader) PolicyPerson(name string) (policy.Person, error) {
	e, err := s.account(name)
	return policy.Person{
		ID: e.ID, Name: e.Name, Perms: e.Perms, ShowNSFW: e.ShowNSFW, Published: e.Published,
		NumLoginDays: e.NumLoginDays, Badpost: e.Badpost,
	}, err
}

func (s *Reader) PolicyBoard(bid int) (policy.Board, bool) {
	b, ok := s.shm.Board(bid)
	if !ok {
		return policy.Board{}, false
	}
	return policy.FullBoardOf(b), true
}

func (s *Reader) PolicyBoardByName(name string) (policy.Board, bool) {
	b, ok := s.shm.FindBoard(name)
	if !ok {
		return policy.Board{}, false
	}
	return policy.FullBoardOf(b), true
}

// CommunitySettingPermissions returns per-field editability for user on board.
func (s *Reader) CommunitySettingPermissions(user, board string) (map[string]policy.SettingPermission, bool) {
	if user == "" {
		return nil, false
	}
	p, err := s.PolicyPerson(user)
	if err != nil {
		return nil, false
	}
	pb, ok := s.PolicyBoardByName(board)
	if !ok {
		return nil, false
	}
	return policy.CommunitySettingPermissions(s, &p, &pb), true
}

// Posting is whether one may post on a board (Verdict), and the limits of the
// board one is short of.
type Posting struct {
	policy.Verdict
	UnmetPost, UnmetPetition []siteapi.Denial
}

// Posting is that of user on board; ok is false if either is not there.
func (s *Reader) Posting(user, board string) (out Posting, ok bool) {
	p, err := s.PolicyPerson(user)
	if user == "" || err != nil {
		return out, false
	}
	pb, ok := s.PolicyBoardByName(board)
	if !ok {
		return out, false
	}
	out.Verdict = s.can(&p, siteapi.CanCreatePost, &pb)
	out.UnmetPost, out.UnmetPetition = policy.UnmetLimits(s, &p, &pb)
	return out, true
}

// GemRole returns the gem.svc visibility role ("all", "friend", or "public")
// for user reading board's essence area.
func (s *Reader) GemRole(user, board string) string {
	p, err := s.reader(user)
	if err != nil {
		return "public"
	}
	pb, ok := s.PolicyBoardByName(board)
	if !ok {
		return "public"
	}
	if policy.Ask(s, &p, siteapi.CanModerateCommunity, policy.Target{Board: &pb}).OK() {
		return "all"
	}
	if policy.Ask(s, &p, siteapi.CanBBSSeeHiddenGem, policy.Target{Board: &pb}).OK() {
		return "friend"
	}
	return "public"
}

// Moderates tells whether the account user is listed as a moderator.
func (s *Reader) Moderates(board, user string) bool {
	b, ok := s.shm.FindBoard(board)
	if !ok {
		return false
	}
	p, err := s.PolicyPerson(user)
	pb := policy.BoardOf(b)
	return err == nil && pb.IsModerator(&p)
}

// listFacts is a Reader for one person and many boards, most of which are in
// the same groups.
type listFacts struct {
	*Reader
	roles map[int]int64 // FactGroupRoles by the group
}

func (l *listFacts) Fact(which policy.Fact, p *policy.Person, b *policy.Board) int64 {
	switch {
	case b == nil:
	case which == policy.FactGroupRoles && b.GID != b.BID:
		roles, ok := l.roles[b.GID]
		if !ok {
			roles = l.Reader.Fact(which, p, b)
			l.roles[b.GID] = roles
		}
		return roles
	case which == policy.FactGroupRolesHere:
		return int64(policy.GroupRoles(p, b.BID, func(bid int) (policy.Board, bool) {
			if bid == b.BID {
				return *b, true
			}
			return l.policyBoard(bid)
		}))
	}
	return l.Reader.Fact(which, p, b)
}

// Access gives what p is to each place of the board cache, 0 where there is
// no board. It is not complete if friend.svc cannot tell of whom p is a friend.
func (s *Reader) Access(p *policy.Person) (out []byte, complete bool) {
	out = make([]byte, s.shm.BoardCount())
	var pb policy.Board // one for all: it is given to an interface
	src := &listFacts{Reader: s, roles: map[int]int64{}}
	for i := range out {
		if b, ok := s.shm.Board(i + 1); ok {
			pb = policy.BoardOf(b)
			out[i] = byte(policy.AccessTo(src, p, &pb))
		}
	}
	return out, p.ID == 0 || s.friendOf(p.ID) != nil
}

func (s *Reader) policyBoard(bid int) (policy.Board, bool) {
	b, ok := s.shm.Board(bid)
	if !ok {
		return policy.Board{}, false
	}
	return policy.BoardOf(b), true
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
	fastPause := 0
	if is(siteconst.BRD_NO_FAST_COMMENT) {
		fastPause = int(b.FastCommentPause())
	}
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
		CanModerate:          s.mayModerate(p, pb),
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
		FastCommentPause:     fastPause,
		CommentShowIP:        is(siteconst.BRD_COMMENT_SHOWIP),
		AlignedComment:       is(siteconst.BRD_ALIGNEDCMT),
		Cplog:                is(siteconst.BRD_CPLOG),
		BmMaskContent:        is(siteconst.BRD_BM_MASK_CONTENT),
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
	var pb policy.Board // one for all: it is given to an interface
	for bid := 1; bid <= n; bid++ {
		b, ok := s.shm.Board(bid)
		if !ok {
			continue
		}
		pb = policy.BoardOf(b)
		if s.canRead(&p, &pb) == nil {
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
	return b, pb, s.canRead(p, &pb)
}

func (s *Reader) mayModerate(p *policy.Person, pb *policy.Board) bool {
	return s.can(p, siteapi.CanModerateCommunity, pb).OK()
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
func (s *Reader) isFriend(bid int, person uint32) bool { return s.friendOf(person)[bid] }

// friendOf gives the hidden boards that a person is a friend of, nil if
// friend.svc cannot tell.
func (s *Reader) friendOf(person uint32) map[int]bool {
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
	return f.bids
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
