// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package store keeps the board polls in SQLite, in
// $BBSHOME/db/poll.db/poll.sqlite3.
//
// Lemmy has no polls, so the model follows Reddit (a poll belongs to a post,
// with options, voting_end_timestamp and the user's selection) and the
// tables Discourse's poll plugin (polls, poll_options, poll_votes). BBS-only
// columns and tables have a bbs_ prefix. Deviations from Discourse:
//   - poll_voter holds one row per ballot, so that its primary key makes a
//     person vote once (in one transaction with the choices), and keeps what
//     the BBS logs (IP, comment); Discourse keeps only poll_votes.
//   - A ballot cannot be changed, as on the BBS.
//   - Who may vote in a private poll is the board's list (as Discourse's
//     groups), checked by the caller; only bbs_private is kept here.
//
// Persons are the person IDs of person.svc (Lemmy's person_id). Databases
// made before kept packed user_t (firstlogin << 32 | usernum) instead:
// ConvertPersons rewrites them, offline, and marks the database so.
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	_ "modernc.org/sqlite"
)

const (
	DirName  = "poll.db"
	FileName = "poll.sqlite3"

	// Limits of mbbsd's polls: 5 pages of 30 options, 99 choices.
	MaxOptions      = 150
	MaxChoices      = 99
	MaxTitleBytes   = 256
	MaxOptionBytes  = 256
	MaxBodyBytes    = 1 << 20
	MaxCommentBytes = 4096
)

var (
	ErrNotFound     = errors.New("couldnt_find_poll")
	ErrClosed       = errors.New("poll_closed")
	ErrAlreadyVoted = errors.New("already_voted")
	ErrBadChoice    = errors.New("bbs_poll_bad_choice")
	ErrInvalid      = errors.New("bad_request")
	// ErrOldPersons: the database still keeps packed user_t (poll.ctl
	// convert-persons, with poll.svc stopped).
	ErrOldPersons = errors.New("persons not converted: run poll.ctl convert-persons")
	// ErrNoneResolved is ConvertPersons resolving no person at all (a
	// wrong or missing table of slots), unless forced.
	ErrNoneResolved = errors.New("no person resolved (wrong table of slots?); -force converts anyway")
)

// Dir is the directory of the database under bbsHome.
func Dir(bbsHome string) string { return filepath.Join(bbsHome, "db", DirName) }

// Path is the database file under bbsHome.
func Path(bbsHome string) string { return filepath.Join(Dir(bbsHome), FileName) }

const schema = `
CREATE TABLE IF NOT EXISTS poll (
  id                    INTEGER PRIMARY KEY AUTOINCREMENT,
  community_id          INTEGER NOT NULL,
  bbs_board             TEXT NOT NULL DEFAULT '',
  post_id               INTEGER NOT NULL DEFAULT 0,
  creator_id            INTEGER NOT NULL,
  title                 TEXT NOT NULL,
  body                  TEXT NOT NULL,
  max_choices           INTEGER NOT NULL,
  status                TEXT NOT NULL,
  removed               INTEGER NOT NULL DEFAULT 0,
  published             INTEGER NOT NULL,
  close_at              INTEGER NOT NULL,
  closed                INTEGER NOT NULL DEFAULT 0,
  bbs_private           INTEGER NOT NULL DEFAULT 0,
  bbs_registered_before INTEGER NOT NULL DEFAULT 0,
  bbs_min_login_days    INTEGER NOT NULL DEFAULT 0,
  bbs_log_voter         INTEGER NOT NULL DEFAULT 0,
  bbs_log_ip            INTEGER NOT NULL DEFAULT 0,
  bbs_log_time          INTEGER NOT NULL DEFAULT 0,
  bbs_log_choice        INTEGER NOT NULL DEFAULT 0,
  bbs_reported          INTEGER NOT NULL DEFAULT 0,
  bbs_report_post_id    INTEGER NOT NULL DEFAULT 0,
  bbs_kind              TEXT NOT NULL DEFAULT 'poll',
  bbs_petition_type     TEXT NOT NULL DEFAULT '',
  bbs_max_badpost       INTEGER NOT NULL DEFAULT -1
);
CREATE INDEX IF NOT EXISTS poll_open ON poll(community_id) WHERE status = 'open';
CREATE INDEX IF NOT EXISTS poll_due ON poll(close_at) WHERE status = 'open';
CREATE INDEX IF NOT EXISTS poll_unreported ON poll(id) WHERE status = 'closed' AND bbs_reported = 0;
CREATE INDEX IF NOT EXISTS poll_post ON poll(post_id) WHERE post_id > 0;

CREATE TABLE IF NOT EXISTS poll_option (
  id        INTEGER PRIMARY KEY AUTOINCREMENT,
  poll_id   INTEGER NOT NULL REFERENCES poll(id),
  position  INTEGER NOT NULL,
  text      TEXT NOT NULL,
  UNIQUE (poll_id, position)
);

CREATE TABLE IF NOT EXISTS poll_voter (
  poll_id     INTEGER NOT NULL REFERENCES poll(id),
  person_id   INTEGER NOT NULL,
  published   INTEGER NOT NULL,
  bbs_ip      TEXT NOT NULL DEFAULT '',
  bbs_comment TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (poll_id, person_id)
);

CREATE TABLE IF NOT EXISTS poll_vote (
  poll_id        INTEGER NOT NULL,
  poll_option_id INTEGER NOT NULL REFERENCES poll_option(id),
  person_id      INTEGER NOT NULL,
  PRIMARY KEY (poll_id, poll_option_id, person_id)
);

CREATE TABLE IF NOT EXISTS bbs_poll_skip (
  poll_id   INTEGER NOT NULL,
  person_id INTEGER NOT NULL,
  PRIMARY KEY (poll_id, person_id)
);

-- persons: "person_id" once the persons are person IDs.
CREATE TABLE IF NOT EXISTS bbs_meta (
  k TEXT PRIMARY KEY,
  v TEXT NOT NULL
);
`

const metaPersons, personsConverted = "persons", "person_id"

// Poll is a poll; Voted and Skipped are those of the person asked about.
type Poll struct {
	ID               int64
	CommunityID      int32
	Board            string // the board's name when opened (bids are reused)
	PostID           int32
	CreatorID        uint64
	Title            string
	Body             string
	MaxChoices       int
	Status           string // "open" or "closed"
	Removed          bool
	Published        int64
	CloseAt          int64
	Closed           int64
	Private          bool
	RegisteredBefore int64
	MinLoginDays     int
	LogVoter         bool
	LogIP            bool
	LogTime          bool
	LogChoice        bool
	Reported         bool
	ReportPostID     int32
	Kind             string // "poll" (default) or "petition"
	PetitionType     string
	MaxBadpost       int // -1: unlimited

	Options    []Option
	Voted      bool
	Skipped    bool
	VoterCount int // only from ListPolls
}

type Option struct {
	ID       int64
	Position int
	Text     string
	Votes    int
}

// Voter is a ballot, with the options chosen.
type Voter struct {
	PersonID  uint64
	Published int64
	IP        string
	Comment   string
	Choices   []int64
}

// Results are the counts of a poll and its ballots.
type Results struct {
	Poll   *Poll
	Voters []Voter
}

type Store struct {
	db *sql.DB
	// All writes go through mu; a single connection avoids SQLITE_BUSY.
	mu sync.Mutex
}

// Open opens (and creates) the database at path; ErrOldPersons if its
// persons are not converted yet.
func Open(path string) (*Store, error) {
	s, err := OpenForConvert(path)
	if err != nil {
		return nil, err
	}
	ok, err := s.personsConverted()
	if err == nil && !ok {
		err = ErrOldPersons
	}
	if err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// OpenForConvert opens the database as Open does, converted or not.
func OpenForConvert(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("schema: %w", err)
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return &Store{db: db}, nil
}

// migrate adds columns introduced after the initial schema to existing DBs.
func migrate(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA table_info(poll)`)
	if err != nil {
		return err
	}
	cols := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			rows.Close()
			return err
		}
		cols[name] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	alters := [][2]string{
		{"bbs_kind", `ALTER TABLE poll ADD COLUMN bbs_kind TEXT NOT NULL DEFAULT 'poll'`},
		{"bbs_petition_type", `ALTER TABLE poll ADD COLUMN bbs_petition_type TEXT NOT NULL DEFAULT ''`},
		{"bbs_max_badpost", `ALTER TABLE poll ADD COLUMN bbs_max_badpost INTEGER NOT NULL DEFAULT -1`},
	}
	for _, a := range alters {
		if !cols[a[0]] {
			if _, err := db.Exec(a[1]); err != nil {
				return err
			}
		}
	}
	_, err = db.Exec(`CREATE INDEX IF NOT EXISTS poll_post ON poll(post_id) WHERE post_id > 0`)
	return err
}

func (s *Store) Close() error { return s.db.Close() }

// OneLine makes s fit a line of the wire format.
func OneLine(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\t' || r == '\r' || r == '\n' {
			return ' '
		}
		return r
	}, s)
}

// Create adds an open poll or petition with the options and returns its ID.
func (s *Store) Create(p *Poll, options []string) (int64, error) {
	p.Title = strings.TrimSpace(OneLine(p.Title))
	if p.Kind == "" {
		p.Kind = "poll"
	}
	if p.Kind != "poll" && p.Kind != "petition" {
		return 0, ErrInvalid
	}
	if p.MaxBadpost < 0 {
		p.MaxBadpost = -1
	}
	if p.Title == "" || len(p.Title) > MaxTitleBytes || len(p.Body) > MaxBodyBytes ||
		len(options) == 0 || len(options) > MaxOptions ||
		p.MaxChoices < 1 || p.MaxChoices > len(options) || p.MaxChoices > MaxChoices ||
		p.CloseAt <= p.Published || p.CommunityID <= 0 {
		return 0, ErrInvalid
	}
	for i, o := range options {
		options[i] = strings.TrimSpace(OneLine(o))
		if options[i] == "" || len(options[i]) > MaxOptionBytes {
			return 0, ErrInvalid
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`INSERT INTO poll (community_id, bbs_board, post_id, creator_id, title, body,
		max_choices, status, published, close_at, bbs_private, bbs_registered_before,
		bbs_min_login_days, bbs_log_voter, bbs_log_ip, bbs_log_time, bbs_log_choice,
		bbs_kind, bbs_petition_type, bbs_max_badpost)
		VALUES (?, ?, ?, ?, ?, ?, ?, 'open', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.CommunityID, OneLine(p.Board), p.PostID, int64(p.CreatorID), p.Title, p.Body, p.MaxChoices,
		p.Published, p.CloseAt, p.Private, p.RegisteredBefore, p.MinLoginDays,
		p.LogVoter, p.LogIP, p.LogTime, p.LogChoice,
		p.Kind, OneLine(p.PetitionType), p.MaxBadpost)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	for i, o := range options {
		if _, err := tx.Exec(`INSERT INTO poll_option (poll_id, position, text) VALUES (?, ?, ?)`,
			id, i+1, o); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit()
}

// SetPost records the post announcing the poll.
func (s *Store) SetPost(id int64, postID int32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.exec1(`UPDATE poll SET post_id = ? WHERE id = ?`, postID, id)
}

func (s *Store) exec1(q string, args ...any) error {
	res, err := s.db.Exec(q, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

const pollColumns = `id, community_id, bbs_board, post_id, creator_id, title, body, max_choices,
	status, removed, published, close_at, closed, bbs_private, bbs_registered_before,
	bbs_min_login_days, bbs_log_voter, bbs_log_ip, bbs_log_time, bbs_log_choice,
	bbs_reported, bbs_report_post_id, bbs_kind, bbs_petition_type, bbs_max_badpost`

type scanner interface{ Scan(...any) error }

// scanPoll scans pollColumns, then extra.
func scanPoll(r scanner, extra ...any) (*Poll, error) {
	var p Poll
	var creator int64
	err := r.Scan(append([]any{&p.ID, &p.CommunityID, &p.Board, &p.PostID, &creator, &p.Title,
		&p.Body, &p.MaxChoices, &p.Status, &p.Removed, &p.Published, &p.CloseAt, &p.Closed,
		&p.Private, &p.RegisteredBefore, &p.MinLoginDays, &p.LogVoter, &p.LogIP,
		&p.LogTime, &p.LogChoice, &p.Reported, &p.ReportPostID,
		&p.Kind, &p.PetitionType, &p.MaxBadpost}, extra...)...)
	p.CreatorID = uint64(creator)
	return &p, err
}

// mark fills in Voted and Skipped of person.
func (s *Store) mark(p *Poll, person uint64) error {
	if person == 0 {
		return nil
	}
	err := s.db.QueryRow(`SELECT
		EXISTS (SELECT 1 FROM poll_voter WHERE poll_id = ?1 AND person_id = ?2),
		EXISTS (SELECT 1 FROM bbs_poll_skip WHERE poll_id = ?1 AND person_id = ?2)`,
		p.ID, int64(person)).Scan(&p.Voted, &p.Skipped)
	return err
}

// OpenPolls lists the open polls of a community, oldest first, without their
// options and body.
func (s *Store) OpenPolls(community int32, person uint64, now int64) ([]*Poll, error) {
	rows, err := s.db.Query(`SELECT `+pollColumns+` FROM poll
		WHERE community_id = ? AND status = 'open' AND close_at > ? AND bbs_kind = 'poll' ORDER BY id`,
		community, now)
	if err != nil {
		return nil, err
	}
	var out []*Poll
	for rows.Next() {
		p, err := scanPoll(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		p.Body = ""
		out = append(out, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, p := range out {
		if err := s.mark(p, person); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ListPolls lists the polls of all communities (only the open ones if
// openOnly), oldest first, with their voter counts but no options or body.
func (s *Store) ListPolls(openOnly bool) ([]*Poll, error) {
	q := `SELECT ` + pollColumns + `,
		(SELECT COUNT(*) FROM poll_voter v WHERE v.poll_id = poll.id) FROM poll`
	if openOnly {
		q += ` WHERE status = 'open'`
	}
	rows, err := s.db.Query(q + ` ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Poll
	for rows.Next() {
		var n int
		p, err := scanPoll(rows, &n)
		if err != nil {
			return nil, err
		}
		p.VoterCount = n
		p.Body = ""
		out = append(out, p)
	}
	return out, rows.Err()
}

// HasUnvoted tells whether person has neither voted in nor skipped some open
// poll of the community.
func (s *Store) HasUnvoted(community int32, person uint64, now int64) (bool, error) {
	var ok bool
	err := s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM poll p
		WHERE p.community_id = ?1 AND p.status = 'open' AND p.close_at > ?3 AND p.bbs_kind = 'poll'
		AND NOT EXISTS (SELECT 1 FROM poll_voter v WHERE v.poll_id = p.id AND v.person_id = ?2)
		AND NOT EXISTS (SELECT 1 FROM bbs_poll_skip k WHERE k.poll_id = p.id AND k.person_id = ?2))`,
		community, int64(person), now).Scan(&ok)
	return ok, err
}

// GetByPost returns the newest poll or petition attached to postID.
func (s *Store) GetByPost(postID int32, person uint64) (*Poll, error) {
	if postID <= 0 {
		return nil, ErrNotFound
	}
	var id int64
	err := s.db.QueryRow(`SELECT id FROM poll WHERE post_id = ? ORDER BY id DESC LIMIT 1`, postID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.Get(id, person)
}

// Get returns a poll with its options (without counts).
func (s *Store) Get(id int64, person uint64) (*Poll, error) {
	p, err := scanPoll(s.db.QueryRow(`SELECT `+pollColumns+` FROM poll WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT o.id, o.position, o.text,
		(SELECT COUNT(*) FROM poll_vote v WHERE v.poll_option_id = o.id)
		FROM poll_option o WHERE o.poll_id = ? ORDER BY o.position`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var o Option
		if err := rows.Scan(&o.ID, &o.Position, &o.Text, &o.Votes); err != nil {
			return nil, err
		}
		p.Options = append(p.Options, o)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return p, s.mark(p, person)
}

// Vote casts the ballot of person: once for polls, or updating in place for
// open petitions.
func (s *Store) Vote(id int64, person uint64, choices []int64, ip, comment string, now int64) error {
	if person == 0 || len(comment) > MaxCommentBytes {
		return ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var status, kind string
	var closeAt int64
	var maxChoices int
	err = tx.QueryRow(`SELECT status, close_at, max_choices, bbs_kind FROM poll WHERE id = ?`, id).
		Scan(&status, &closeAt, &maxChoices, &kind)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if status != "open" || closeAt <= now {
		return ErrClosed
	}
	if len(choices) == 0 || len(choices) > maxChoices {
		return ErrBadChoice
	}
	seen := map[int64]bool{}
	for _, c := range choices {
		var ok bool
		if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM poll_option WHERE id = ? AND poll_id = ?)`,
			c, id).Scan(&ok); err != nil {
			return err
		}
		if !ok || seen[c] {
			return ErrBadChoice
		}
		seen[c] = true
	}
	if kind == "petition" {
		if _, err := tx.Exec(`INSERT INTO poll_voter (poll_id, person_id, published, bbs_ip, bbs_comment)
			VALUES (?, ?, ?, ?, ?)
			ON CONFLICT(poll_id, person_id) DO UPDATE SET
				published = excluded.published,
				bbs_ip = excluded.bbs_ip,
				bbs_comment = excluded.bbs_comment`,
			id, int64(person), now, OneLine(ip), comment); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM poll_vote WHERE poll_id = ? AND person_id = ?`,
			id, int64(person)); err != nil {
			return err
		}
	} else {
		res, err := tx.Exec(`INSERT OR IGNORE INTO poll_voter (poll_id, person_id, published, bbs_ip, bbs_comment)
			VALUES (?, ?, ?, ?, ?)`, id, int64(person), now, OneLine(ip), comment)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrAlreadyVoted
		}
	}
	for _, c := range choices {
		if _, err := tx.Exec(`INSERT INTO poll_vote (poll_id, poll_option_id, person_id) VALUES (?, ?, ?)`,
			id, c, int64(person)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Skip records that person is not to be asked about the poll again.
func (s *Store) Skip(id int64, person uint64) error {
	if person == 0 {
		return ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var ok bool
	if err := s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM poll WHERE id = ?)`, id).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	_, err := s.db.Exec(`INSERT OR IGNORE INTO bbs_poll_skip (poll_id, person_id) VALUES (?, ?)`,
		id, int64(person))
	return err
}

// ClosePoll closes an open poll; its report is then due.
func (s *Store) ClosePoll(id int64, now int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.close(id, now, false)
}

// RemoveOpen cancels the open polls of a community (its board deleted).
func (s *Store) RemoveOpen(community int32, now int64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`UPDATE poll SET status = 'closed', closed = ?, removed = 1,
		bbs_reported = 1 WHERE community_id = ? AND status = 'open'`, now, community)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// RemovePoll cancels a poll (a moderator's removal): closed with no report.
func (s *Store) RemovePoll(id int64, now int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.close(id, now, true)
}

func (s *Store) close(id int64, now int64, removed bool) error {
	res, err := s.db.Exec(`UPDATE poll SET status = 'closed', closed = ?, removed = ?,
		bbs_reported = ? WHERE id = ? AND status = 'open'`, now, removed, removed, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	var ok bool
	if err := s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM poll WHERE id = ?)`, id).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	return ErrClosed
}

// NextCloseAt is the earliest close_at of the open polls (0: none).
func (s *Store) NextCloseAt() (int64, error) {
	var t sql.NullInt64
	err := s.db.QueryRow(`SELECT MIN(close_at) FROM poll WHERE status = 'open'`).Scan(&t)
	return t.Int64, err
}

// CloseDue closes the polls whose time is up and returns them.
func (s *Store) CloseDue(now int64) ([]int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT id FROM poll WHERE status = 'open' AND close_at <= ?`, now)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		if err := s.close(id, now, false); err != nil && !errors.Is(err, ErrClosed) {
			return nil, err
		}
	}
	return ids, nil
}

// DueReports lists the closed polls whose report has not been posted.
func (s *Store) DueReports() ([]int64, error) {
	rows, err := s.db.Query(`SELECT id FROM poll WHERE status = 'closed' AND bbs_reported = 0 AND bbs_kind = 'poll' ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// AckReport records that the report of a closed poll was posted.
func (s *Store) AckReport(id int64, postID int32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.exec1(`UPDATE poll SET bbs_reported = 1, bbs_report_post_id = ?
		WHERE id = ? AND status = 'closed'`, postID, id)
}

// Results returns a poll with the votes of each option and its ballots.
func (s *Store) Results(id int64) (*Results, error) {
	p, err := s.Get(id, 0)
	if err != nil {
		return nil, err
	}
	r := &Results{Poll: p}
	rows, err := s.db.Query(`SELECT person_id, published, bbs_ip, bbs_comment FROM poll_voter
		WHERE poll_id = ? ORDER BY published, person_id`, id)
	if err != nil {
		return nil, err
	}
	idx := map[uint64]int{}
	for rows.Next() {
		var v Voter
		var person int64
		if err := rows.Scan(&person, &v.Published, &v.IP, &v.Comment); err != nil {
			rows.Close()
			return nil, err
		}
		v.PersonID = uint64(person)
		idx[v.PersonID] = len(r.Voters)
		r.Voters = append(r.Voters, v)
	}
	rows.Close()
	rows, err = s.db.Query(`SELECT v.person_id, v.poll_option_id FROM poll_vote v
		JOIN poll_option o ON o.id = v.poll_option_id
		WHERE v.poll_id = ? ORDER BY v.person_id, o.position`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var person, opt int64
		if err := rows.Scan(&person, &opt); err != nil {
			return nil, err
		}
		if i, ok := idx[uint64(person)]; ok {
			r.Voters[i].Choices = append(r.Voters[i].Choices, opt)
		}
	}
	return r, rows.Err()
}

// personsConverted tells whether the persons are person IDs; an empty
// database is marked so at once.
func (s *Store) personsConverted() (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var v string
	err := s.db.QueryRow(`SELECT v FROM bbs_meta WHERE k = ?`, metaPersons).Scan(&v)
	if err == nil {
		return v == personsConverted, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	var any int
	if err := s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM poll)`).Scan(&any); err != nil {
		return false, err
	}
	if any != 0 {
		return false, nil
	}
	_, err = s.db.Exec(`INSERT INTO bbs_meta (k, v) VALUES (?, ?)`, metaPersons, personsConverted)
	return err == nil, err
}

// ConvertStats tells what ConvertPersons did.
type ConvertStats struct {
	Persons  int // distinct packed values
	Resolved int
	Unknown  int // nobody's: kept above any person ID
	Rows     int64
}

// personColumns are the columns that keep persons.
var personColumns = [][2]string{
	{"poll", "creator_id"}, {"poll_voter", "person_id"},
	{"poll_vote", "person_id"}, {"bbs_poll_skip", "person_id"},
}

// ConvertPersons rewrites every packed user_t (firstlogin << 32 | usernum)
// to the person ID resolve gives, in one transaction, and marks the
// database converted. resolve gives 0 for an account it does not know:
// such values are kept. Without force, resolving none is ErrNoneResolved.
// A converted database is left alone; with dryRun nothing is written.
func (s *Store) ConvertPersons(resolve func(usernum int, firstlogin uint32) (uint64, error),
	dryRun, force bool) (ConvertStats, error) {
	var st ConvertStats
	if ok, err := s.personsConverted(); err != nil || ok {
		return st, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return st, err
	}
	defer tx.Rollback()
	var olds []int64
	q := `SELECT creator_id FROM poll UNION SELECT person_id FROM poll_voter
		UNION SELECT person_id FROM poll_vote UNION SELECT person_id FROM bbs_poll_skip`
	rows, err := tx.Query(q)
	if err != nil {
		return st, err
	}
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			rows.Close()
			return st, err
		}
		olds = append(olds, v)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return st, err
	}
	if _, err := tx.Exec(`CREATE TEMP TABLE conv (old INTEGER PRIMARY KEY, new INTEGER NOT NULL)`); err != nil {
		return st, err
	}
	for _, v := range olds {
		usernum, firstlogin := int(int32(uint32(v))), uint32(uint64(v)>>32)
		if usernum <= 0 {
			continue
		}
		st.Persons++
		if firstlogin == 0 {
			// Kept as is it would read as person ID usernum: move it above
			// any person ID (firstlogin 1, which no account has).
			st.Unknown++
			if _, err := tx.Exec(`INSERT INTO conv (old, new) VALUES (?, ?)`, v, int64(1<<32|uint64(uint32(usernum)))); err != nil {
				return st, err
			}
			continue
		}
		id, err := resolve(usernum, firstlogin)
		if err != nil {
			return st, fmt.Errorf("person of %d (usernum %d): %w", v, usernum, err)
		}
		if id == 0 {
			st.Unknown++
			continue
		}
		st.Resolved++
		if _, err := tx.Exec(`INSERT INTO conv (old, new) VALUES (?, ?)`, v, int64(id)); err != nil {
			return st, err
		}
	}
	for _, c := range personColumns {
		res, err := tx.Exec(fmt.Sprintf(`UPDATE %[1]s SET %[2]s = (SELECT new FROM conv WHERE old = %[2]s)
			WHERE %[2]s IN (SELECT old FROM conv)`, c[0], c[1]))
		if err != nil {
			return st, fmt.Errorf("%s.%s: %w", c[0], c[1], err)
		}
		n, _ := res.RowsAffected()
		st.Rows += n
	}
	if st.Persons > 0 && st.Resolved == 0 && !force {
		return st, ErrNoneResolved
	}
	if _, err := tx.Exec(`DROP TABLE conv`); err != nil {
		return st, err
	}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO bbs_meta (k, v) VALUES (?, ?)`, metaPersons, personsConverted); err != nil {
		return st, err
	}
	if dryRun {
		return st, nil
	}
	return st, tx.Commit()
}
