// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package read

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"bof-site/siteconst"
	"bof-site/big5uao"
	"bof-site/policy"
	"bof-site/shm"
	"bof/siteapi"
)

// FileChunk is a slice of a BBS text file decoded to UTF-8.
type FileChunk struct {
	Text       string
	TotalBytes int64
	StartByte  int64
	EndByte    int64
	Truncated  bool
}

func (s *Reader) boardPath(board, file string) string {
	return filepath.Join(s.home, "boards", board[:1], board, file)
}

// FilePath returns the path of a board text file that user may read.
func (s *Reader) FilePath(user, board string, field siteapi.Field) (string, error) {
	if t := field.TypeIn(siteapi.ScopeCommunity); t == "" || t == siteapi.FieldUsers || board == "" {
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
	return s.boardPath(b.Name(), fn), nil
}

// File gives a text of a board that user may read; "" if there is none.
func (s *Reader) File(user, board string, field siteapi.Field) (string, error) {
	path, err := s.FilePath(user, board, field)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	data, _, _ = bytes.Cut(data, []byte{0})
	return big5uao.DecodeSGR66(data), err
}

// FileHead reads up to maxBytes from the start of a board file on a line boundary.
func (s *Reader) FileHead(user, board string, field siteapi.Field, maxBytes int64) (FileChunk, error) {
	path, err := s.FilePath(user, board, field)
	if err != nil {
		return FileChunk{}, err
	}
	return readFileHead(path, maxBytes)
}

// FileTail reads up to maxBytes ending at endOffset (0 = EOF) on a line boundary.
func (s *Reader) FileTail(user, board string, field siteapi.Field, endOffset, maxBytes int64) (FileChunk, error) {
	path, err := s.FilePath(user, board, field)
	if err != nil {
		return FileChunk{}, err
	}
	return readFileTail(path, endOffset, maxBytes)
}

func readFileHead(path string, maxBytes int64) (FileChunk, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return FileChunk{}, nil
	}
	if err != nil {
		return FileChunk{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return FileChunk{}, err
	}
	total := st.Size()
	if total == 0 {
		return FileChunk{}, nil
	}
	want := total
	if maxBytes > 0 && want > maxBytes {
		want = maxBytes
	}
	buf := make([]byte, want)
	n, err := io.ReadFull(f, buf)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return FileChunk{}, err
	}
	buf = buf[:n]
	data, _, nulFound := bytes.Cut(buf, []byte{0})
	truncated := !nulFound && int64(n) < total
	if truncated {
		// Cut at '\n' (0x0A), which never appears as a Big5 trail byte or in SGR.
		if i := bytes.LastIndexByte(data, '\n'); i >= 0 {
			data = data[:i+1]
		}
	}
	return FileChunk{
		Text:       big5uao.DecodeSGR66(data),
		TotalBytes: total,
		StartByte:  0,
		EndByte:    int64(len(data)),
		Truncated:  truncated,
	}, nil
}

func readFileTail(path string, endOffset, maxBytes int64) (FileChunk, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return FileChunk{}, nil
	}
	if err != nil {
		return FileChunk{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return FileChunk{}, err
	}
	total := st.Size()
	if total == 0 {
		return FileChunk{}, nil
	}
	end := total
	if endOffset > 0 && endOffset < end {
		end = endOffset
	}
	if maxBytes <= 0 {
		maxBytes = end
	}
	start := end - maxBytes
	if start < 0 {
		start = 0
	}
	buf := make([]byte, end-start)
	n, err := f.ReadAt(buf, start)
	if err != nil && err != io.EOF {
		return FileChunk{}, err
	}
	buf = buf[:n]
	if start > 0 {
		if i := bytes.IndexByte(buf, '\n'); i >= 0 {
			buf = buf[i+1:]
			start += int64(i + 1)
		}
	}
	buf, _, _ = bytes.Cut(buf, []byte{0})
	return FileChunk{
		Text:       big5uao.DecodeSGR66(buf),
		TotalBytes: total,
		StartByte:  start,
		EndByte:    end,
		Truncated:  start > 0,
	}, nil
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
	if !s.mayModerate(&p, &pb) {
		return b, policy.ErrNotModerator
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
	return max(s.mutedUntil(user, b.BID), 0)
}

// mutedUntil is the same for a rule: -1 if it cannot be told.
func (s *Reader) mutedUntil(user string, bid int) int64 {
	b, ok := s.shm.Board(bid)
	if !ok || !validUserID(user) {
		return 0
	}
	data, err := os.ReadFile(s.homePath(user, filepath.Join(siteconst.FN_MUTED, "b_"+b.Name())))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return 0
		}
		return -1
	}
	until := parseMuted(data)
	if until < 0 {
		return -1
	}
	if until > time.Now().Unix() {
		return until
	}
	return 0
}

// parseMuted is the time that a muting ends: 0 if empty, -1 if malformed.
func parseMuted(data []byte) int64 {
	data = bytes.TrimLeft(data, " \t\r\n")
	if len(data) == 0 {
		return 0
	}
	n := 0
	for n < len(data) && data[n] >= '0' && data[n] <= '9' {
		n++
	}
	if n == 0 || (n < len(data) && data[n] != ' ' && data[n] != '\t' && data[n] != '\r' && data[n] != '\n') {
		return -1
	}
	until, err := strconv.ParseInt(string(data[:n]), 10, 64)
	if err != nil || until <= 0 {
		return -1
	}
	return until
}

// homePath is a file in the home of a person; user is a valid userid.
func (s *Reader) homePath(user, file string) string {
	return filepath.Join(s.home, "home", user[:1], user, file)
}

// Category is a group of boards.
type Category struct {
	BoardID, GroupID int
	Name, Class      string
	Title            string
	Moderators       []string
	CanCreate        bool
	CanLink          bool
	CanEdit          bool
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
			if v := s.can(&p, siteapi.CanSeeCommunity, &pb); !v.OK() || v.Why != siteapi.DeniedNone {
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
		pb := policy.BoardOf(b)
		var target *policy.Board
		if bid != 1 {
			target = &pb
		}
		c := Category{
			BoardID:    bid,
			GroupID:    b.GID(),
			Name:       b.Name(),
			Class:      big5uao.Decode(b.Class()),
			Title:      big5uao.Decode(b.Title()),
			Moderators: s.moderators(&pb),
			CanCreate:  s.can(&p, siteapi.CanCreateCommunity, target).OK(),
			CanLink:    s.can(&p, siteapi.CanBBSLinkCommunity, target).OK(),
			CanEdit:    bid > 1 && s.can(&p, siteapi.CanAddModToCommunity, target).OK(),
		}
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
	pp := p.policy()
	if board == "" {
		what := siteapi.CanGetModlog
		if moderate {
			what = siteapi.CanListReports
		}
		return "", s.can(&pp, what, nil).Error()
	}
	b, pb, err := s.readable(&pp, board)
	if err != nil {
		return "", err
	}
	if moderate && !s.mayModerate(&pp, &pb) {
		return "", policy.ErrNotModerator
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
	if !s.mayModerate(&pp, &pb) {
		return policy.ErrNotModerator
	}
	return nil
}
