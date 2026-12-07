// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
)

// Backup writes a consistent copy of the database as dir/FileName (VACUUM
// INTO, while polls go on). dir is made through dir.tmp-<pid>, so a broken
// run leaves no dir that looks like a backup.
func (s *Store) Backup(dir string) error {
	if _, err := os.Lstat(dir); err == nil {
		return fmt.Errorf("%s already exists", dir)
	}
	tmp := fmt.Sprintf("%s.tmp-%d", dir, os.Getpid())
	if err := os.RemoveAll(tmp); err != nil {
		return err
	}
	if err := os.MkdirAll(tmp, 0755); err != nil {
		return err
	}
	if _, err := s.db.Exec(`VACUUM INTO ?`, filepath.Join(tmp, FileName)); err != nil {
		os.RemoveAll(tmp)
		return err
	}
	if err := os.Rename(tmp, dir); err != nil {
		os.RemoveAll(tmp)
		return err
	}
	return nil
}

// Report is what VerifyBackup found.
type Report struct {
	Polls, Open, Voters int
	Bytes               int64
	Problems            []string
}

func (r *Report) OK() bool { return len(r.Problems) == 0 }

// VerifyBackup checks a backup (a dir with FileName, or the file) read only,
// without poll.svc: SQLite's integrity and foreign keys, and that each poll
// has options.
func VerifyBackup(path string) (*Report, error) {
	if fi, err := os.Stat(path); err != nil {
		return nil, err
	} else if fi.IsDir() {
		path = filepath.Join(path, FileName)
	}
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if path, err = filepath.Abs(path); err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	defer db.Close()
	r := &Report{Bytes: fi.Size()}
	rows, err := db.Query(`PRAGMA integrity_check`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var msg string
		if err := rows.Scan(&msg); err != nil {
			rows.Close()
			return nil, err
		}
		if msg != "ok" {
			r.Problems = append(r.Problems, "integrity: "+msg)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var nfk int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&nfk); err != nil {
		return nil, err
	}
	if nfk > 0 {
		r.Problems = append(r.Problems, fmt.Sprintf("%d rows break foreign keys", nfk))
	}
	var bare int
	if err := db.QueryRow(`SELECT
		(SELECT COUNT(*) FROM poll),
		(SELECT COUNT(*) FROM poll WHERE status = 'open'),
		(SELECT COUNT(*) FROM poll_voter),
		(SELECT COUNT(*) FROM poll p WHERE NOT EXISTS
			(SELECT 1 FROM poll_option o WHERE o.poll_id = p.id))`).
		Scan(&r.Polls, &r.Open, &r.Voters, &bare); err != nil {
		return nil, err
	}
	if bare > 0 {
		r.Problems = append(r.Problems, fmt.Sprintf("%d polls without options", bare))
	}
	return r, nil
}
