// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package read

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"bof-site/siteconst"
	"bof/siteapi"
	"bof-site/policy"
	"bof-site/shm"
	"bof-site/big5uao"
)

const errNotModerator = policy.Error("not_a_moderator")

// boardFiles are what moderators write for a board, by the kinds of
// bof_bbs_get_community_file(). Those of users are lists of them.
var boardFiles = map[string]struct {
	file  string
	users bool
}{
	"notes":       {"notes", false},
	"post_note":   {siteconst.FN_POST_NOTE, false},
	"modlog":      {siteconst.FN_MODLOG, false},
	"visible":     {siteconst.FN_VISABLE, true},
	"poll_voters": {siteconst.FN_POLL_VOTERS, true},
	"post_types":  {siteconst.FN_POSTTYPE, false},
}

func (s *Reader) boardPath(board, file string) string {
	return filepath.Join(s.home, "boards", board[:1], board, file)
}

// File gives a file of a board that user may read; "" if there is none.
func (s *Reader) File(user, board string, field siteapi.Field) (string, error) {
	if field.TypeIn(siteapi.ScopeCommunity) != siteapi.FieldText || board == "" {
		return "", errInvalid
	}
	p, err := s.reader(user)
	if err != nil {
		return "", err
	}
	b, _, err := s.readable(&p, board)
	if err != nil {
		return "", err
	}
	fn := siteconst.FieldFiles[siteapi.FieldKey{Scope: siteapi.ScopeCommunity, Field: field}]
	data, err := os.ReadFile(s.boardPath(b.Name(), fn))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	data, _, _ = bytes.Cut(data, []byte{0})
	return big5uao.DecodeSGR66(data), err
}

// ListedUser is a person in a list of a board.
type ListedUser struct{ UserID, Note string }

// Users gives a list of users of a board that user moderates.
func (s *Reader) Users(user, board string, field siteapi.Field) ([]ListedUser, error) {
	if field.TypeIn(siteapi.ScopeCommunity) != siteapi.FieldUsers || board == "" {
		return nil, errInvalid
	}
	p, err := s.Person(user)
	if err != nil {
		return nil, err
	}
	b, err := s.moderated(p.policy(), board)
	if err != nil {
		return nil, err
	}
	fn := siteconst.FieldFiles[siteapi.FieldKey{Scope: siteapi.ScopeCommunity, Field: field}]
	data, err := os.ReadFile(s.boardPath(b.Name(), fn))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	var out []ListedUser
	for _, l := range bytes.Split(data, []byte("\n")) {
		if u, ok := parseListed(l); ok {
			out = append(out, u)
		}
	}
	return out, err
}

// moderated is a board that p may moderate, also one for adults that p does
// not see.
func (s *Reader) moderated(p policy.Person, name string) (shm.Board, error) {
	b, pb, err := s.readable(&p, name)
	if err == policy.ErrNoCommunity {
		return b, err
	}
	if !s.mayModerate(&p, b, &pb) {
		return b, errNotModerator
	}
	return b, nil
}

// parseListed is userlist_parse() of the BBS: a userid, maybe "#" and when
// the account was made, and maybe a note.
func parseListed(line []byte) (ListedUser, bool) {
	line = bytes.TrimLeft(bytes.TrimRight(line, "\r"), " \t")
	n := bytes.IndexAny(line, "# \t")
	if n < 0 {
		n = len(line)
	}
	if n == 0 || n > siteconst.IDLEN {
		return ListedUser{}, false
	}
	u := ListedUser{UserID: string(line[:n])}
	if line = line[n:]; len(line) > 0 && line[0] == '#' {
		n := 1
		for n < len(line) && line[n] >= '0' && line[n] <= '9' {
			n++
		}
		if n == 1 || n < len(line) && line[n] != ' ' && line[n] != '\t' {
			return ListedUser{}, false
		}
		line = line[n:]
	}
	u.Note = big5uao.Decode(bytes.TrimLeft(line, " \t"))
	return u, true
}

// MutedUntil is when a person may post in a board again; 0 if they may now.
func (s *Reader) MutedUntil(user, board string) int64 {
	b, ok := s.shm.FindBoard(board)
	if !ok || !validUserID(user) {
		return 0
	}
	data, err := os.ReadFile(s.homePath(user, filepath.Join(siteconst.FN_MUTED, "b_"+b.Name())))
	if until := parseMuted(data); err == nil && until > time.Now().Unix() {
		return until
	}
	return 0
}

// parseMuted is the time that a muting ends, which its file starts with.
func parseMuted(data []byte) int64 {
	data = bytes.TrimLeft(data, " \t\r\n")
	n := 0
	for n < len(data) && data[n] >= '0' && data[n] <= '9' {
		n++
	}
	until, _ := strconv.ParseInt(string(data[:n]), 10, 64)
	return until
}

// homePath is a file in the home of a person; user is a valid userid.
func (s *Reader) homePath(user, file string) string {
	return filepath.Join(s.home, "home", user[:1], user, file)
}

// Category is a group of boards.
type Category struct {
	BoardID, GroupID int
	Name, Title      string
}

// Categories gives the groups that user may read and get to from the root,
// which is the first.
func (s *Reader) Categories(user string) []Category {
	p, err := s.reader(user)
	if err != nil {
		return nil
	}
	n := s.shm.BoardCount()
	kids := map[int][]int{}
	for bid := 2; bid <= n; bid++ {
		if b, ok := s.shm.Board(bid); ok && b.Attr()&siteconst.BRD_GROUPBOARD != 0 && b.Attr()&siteconst.BRD_SYMBOLIC == 0 {
			kids[b.GID()] = append(kids[b.GID()], bid)
		}
	}
	reach := make([]bool, n+1)
	todo := []int{1}
	for len(todo) > 0 {
		at := todo[0]
		todo = todo[1:]
		if at > n || reach[at] {
			continue
		}
		if at != 1 {
			b, _ := s.shm.Board(at)
			pb := policy.BoardOf(b)
			rule, err := policy.CanRead(&p, &pb, func() bool { return s.isFriend(at, p.ID) })
			if err != nil || rule != policy.RuleNone {
				continue
			}
		}
		reach[at] = true
		todo = append(todo, kids[at]...)
	}
	var out []Category
	for bid := 1; bid <= n; bid++ {
		b, ok := s.shm.Board(bid)
		if !ok || !reach[bid] {
			continue
		}
		c := Category{BoardID: bid, GroupID: b.GID(), Name: b.Name(), Title: big5uao.Decode(b.Title())}
		if bid == 1 {
			c.GroupID = 0
		}
		out = append(out, c)
	}
	return out
}

// MayReadRecords tells whether user may read the modlog (or, to moderate,
// the reports) of a board, or of the site for "". It gives the name of the
// board as it is spelled.
func (s *Reader) MayReadRecords(user, board string, moderate bool) (string, error) {
	if user == "" {
		return "", policy.ErrNotAllowed
	}
	p, err := s.Person(user)
	if err != nil {
		return "", err
	}
	if board == "" {
		if p.Perms&(siteconst.PERM_SYSOP|siteconst.PERM_POLICE) == 0 {
			return "", policy.Error("not_an_admin")
		}
		return "", nil
	}
	pp := p.policy()
	b, pb, err := s.readable(&pp, board)
	if err != nil {
		return "", err
	}
	if moderate && !s.mayModerate(&pp, b, &pb) {
		return "", errNotModerator
	}
	return b.Name(), nil
}

// MayModerate tells whether user moderates a board.
func (s *Reader) MayModerate(user, board string) error {
	if user == "" {
		return policy.ErrNotAllowed
	}
	p, err := s.Person(user)
	if err != nil {
		return err
	}
	b, ok := s.shm.FindBoard(board)
	if !ok {
		return policy.ErrNoCommunity
	}
	pb, pp := policy.BoardOf(b), p.policy()
	if !s.mayModerate(&pp, b, &pb) {
		return errNotModerator
	}
	return nil
}
