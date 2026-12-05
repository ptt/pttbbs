// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

// Backups are Pebble checkpoints in <Dir>/backup/<name>, made by the
// running readmark.svc (BACKUP); readmark.ctl daily-backup copies and
// prunes them. To put one back, stop readmark.svc, copy it as Dir and
// remove the WALs left in the WAL dir (a tmpfs), or they are replayed.

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/cockroachdb/pebble"

	"pttbbs/readmark/marks"
)

// comparer keeps keys whole: the bloom filters tell boards never read
// (LOAD_BOARD).
func comparer() *pebble.Comparer {
	cmp := *pebble.DefaultComparer
	cmp.Split = func(k []byte) int { return len(k) }
	return &cmp
}

// BackupDir is where Checkpoint puts a backup by name.
func (s *Store) BackupDir() string { return filepath.Join(s.dir, "backup") }

// Checkpoint writes a backup (a Pebble checkpoint) into dest.
func (s *Store) Checkpoint(dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		return err
	}
	return s.db.Checkpoint(dest, pebble.WithFlushedWAL())
}

// Report is what VerifyBackup found.
type Report struct {
	Persons, Boards int
	Bytes           int64
	Problems        []string // at most maxProblems
	NProblems       int
}

const maxProblems = 20

func (r *Report) problem(format string, args ...any) {
	if r.NProblems++; len(r.Problems) < maxProblems {
		r.Problems = append(r.Problems, fmt.Sprintf(format, args...))
	}
}

// OK tells whether no problem was found.
func (r *Report) OK() bool { return r.NProblems == 0 }

// VerifyBackup opens a backup read only (without readmark.svc) and checks
// that every row decodes.
func VerifyBackup(dir string) (*Report, error) {
	db, err := openBackup(dir)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	it, err := db.NewIter(nil)
	if err != nil {
		return nil, err
	}
	defer it.Close()
	rep := &Report{}
	sawLayout := false
	for it.First(); it.Valid(); it.Next() {
		k, v := it.Key(), it.Value()
		rep.Bytes += int64(len(k) + len(v))
		switch k[0] {
		case 'v':
			sawLayout = true
			if len(k) != 1 || len(v) != 4 || binary.LittleEndian.Uint32(v) != layout {
				rep.problem("layout %x, not %d", v, layout)
			}
		case 'p':
			if !ValidUser(string(k[1:])) || (len(v) != 4 && len(v) != 8 && len(v) != 12) {
				rep.problem("bad person row %q (%d bytes)", k, len(v))
				continue
			}
			rep.Persons++
		case 'm':
			// 'm' userid 0x00 bid(u32 BE)
			if len(k) < 1+2+1+4 || k[len(k)-5] != 0 || !ValidUser(string(k[1:len(k)-5])) {
				rep.problem("bad board key %q", k)
				continue
			}
			bid := binary.BigEndian.Uint32(k[len(k)-4:])
			bs, err := marks.Decode(v)
			if err != nil || len(bs) != 1 || bs[0].BID != bid {
				rep.problem("%s board %d: does not decode (%v)", k[1:len(k)-5], bid, err)
				continue
			}
			rep.Boards++
		default:
			rep.problem("unknown key %q", k)
		}
	}
	if err := it.Error(); err != nil {
		return rep, err
	}
	if !sawLayout && (rep.Persons > 0 || rep.Boards > 0) {
		rep.problem("no layout")
	}
	return rep, nil
}

func openBackup(dir string) (*pebble.DB, error) {
	if _, err := os.Stat(filepath.Join(dir, "CURRENT")); err != nil {
		return nil, fmt.Errorf("%s: not a database: %w", dir, err)
	}
	return pebble.Open(dir, &pebble.Options{ReadOnly: true, Comparer: comparer()})
}

// Backup is a backup opened read only, without readmark.svc
// (readmark.ctl extract-backup).
type Backup struct{ db *pebble.DB }

// BackupPerson is a person with marks in a backup; Published is 0 if not
// known (marks imported from .brc3 before the person came).
type BackupPerson struct {
	ID        string
	Published uint32
	Boards    int
}

// OpenBackup opens a backup read only.
func OpenBackup(dir string) (*Backup, error) {
	db, err := openBackup(dir)
	if err != nil {
		return nil, err
	}
	return &Backup{db}, nil
}

func (b *Backup) Close() error { return b.db.Close() }

// Persons lists the persons with marks, by userid.
func (b *Backup) Persons() ([]BackupPerson, error) {
	it, err := b.db.NewIter(&pebble.IterOptions{LowerBound: []byte{'m'}, UpperBound: []byte{'m' + 1}})
	if err != nil {
		return nil, err
	}
	defer it.Close()
	var out []BackupPerson
	for it.First(); it.Valid(); it.Next() {
		k := it.Key()
		if len(k) < 1+1+4 || k[len(k)-5] != 0 {
			continue
		}
		id := string(k[1 : len(k)-5])
		if n := len(out); n > 0 && out[n-1].ID == id {
			out[n-1].Boards++
			continue
		}
		p, err := b.person(id)
		if err != nil {
			return out, err
		}
		out = append(out, BackupPerson{ID: id, Published: p.published, Boards: 1})
	}
	return out, it.Error()
}

func (b *Backup) person(id string) (person, error) {
	v, closer, err := b.db.Get(personKey(id))
	if err == pebble.ErrNotFound {
		return person{bytes: -1}, nil
	}
	if err != nil {
		return person{}, err
	}
	defer closer.Close()
	return decodePerson(v), nil
}

// Marks returns the boards of userid as kept (none expired or trimmed),
// with the published of the person.
func (b *Backup) Marks(id string) (BackupPerson, []marks.Board, error) {
	if !ValidUser(id) {
		return BackupPerson{}, nil, ErrBadUser
	}
	id = strings.ToLower(id)
	p, err := b.person(id)
	if err != nil {
		return BackupPerson{}, nil, err
	}
	pre := boardPrefix(id)
	it, err := b.db.NewIter(&pebble.IterOptions{LowerBound: pre, UpperBound: prefixEnd(pre)})
	if err != nil {
		return BackupPerson{}, nil, err
	}
	defer it.Close()
	var boards []marks.Board
	for it.First(); it.Valid(); it.Next() {
		bs, err := marks.Decode(it.Value())
		if err != nil || len(bs) != 1 {
			return BackupPerson{}, nil, fmt.Errorf("%s: board key %x does not decode (%v)", id, it.Key(), err)
		}
		boards = append(boards, bs[0])
	}
	return BackupPerson{ID: id, Published: p.published, Boards: len(boards)}, boards, it.Error()
}
