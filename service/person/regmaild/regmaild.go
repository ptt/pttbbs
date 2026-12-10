// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package regmaild reads what regmaild kept in its SQLite file (emaildb
// and verifydb), for the upgrade to person.svc.
package regmaild

import (
	"database/sql"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// MethodEmail is the vmethod of a verification by email.
const MethodEmail = 1

// Path is where regmaild kept its file.
func Path(bbsHome string) string { return filepath.Join(bbsHome, "emaildb.db") }

// DB is regmaild's file, read only.
type DB struct{ db *sql.DB }

// Open opens the file at path.
func Open(path string) (*DB, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return &DB{db}, nil
}

func (d *DB) Close() error { return d.db.Close() }

func (d *DB) hasTable(name string) (bool, error) {
	var n int
	err := d.db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?", name).Scan(&n)
	return n > 0, err
}

// Emails calls fn for each row of emaildb (the email userid registered
// with; regmaild did not tell holders of the same userid apart).
func (d *DB) Emails(fn func(userid, email string) error) error {
	if has, err := d.hasTable("emaildb"); err != nil || !has {
		return err
	}
	rows, err := d.db.Query("SELECT userid, email FROM emaildb")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var u, e string
		if err := rows.Scan(&u, &e); err != nil {
			return err
		}
		if err := fn(u, e); err != nil {
			return err
		}
	}
	return rows.Err()
}

// Verifications calls fn for each row of verifydb (generation is the
// firstlogin of the account).
func (d *DB) Verifications(fn func(userid string, generation, method, t int64, key string) error) error {
	if has, err := d.hasTable("verifydb"); err != nil || !has {
		return err
	}
	rows, err := d.db.Query("SELECT userid, generation, vmethod, vkey, timestamp FROM verifydb")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var u, k string
		var gen, method, t int64
		if err := rows.Scan(&u, &gen, &method, &k, &t); err != nil {
			return err
		}
		if err := fn(u, gen, method, t, k); err != nil {
			return err
		}
	}
	return rows.Err()
}
