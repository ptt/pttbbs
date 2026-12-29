// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestBackupAndVerify(t *testing.T) {
	s := open(t)
	p := create(t, s, 3, 1, "a", "b")
	create(t, s, 4, 1, "a")
	if err := s.Vote(p.ID, 9, []int64{p.Options[1].ID}, "", "", 200); err != nil {
		t.Fatal(err)
	}
	if err := s.ClosePoll(p.ID, 300); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "backup", "b1")
	os.MkdirAll(filepath.Dir(dir), 0755)
	if err := s.Backup(dir); err != nil {
		t.Fatal(err)
	}
	if err := s.Backup(dir); err == nil {
		t.Error("Backup over an existing dir succeeded")
	}
	rep, err := VerifyBackup(dir)
	if err != nil || !rep.OK() || rep.Polls != 2 || rep.Open != 1 || rep.Voters != 1 || rep.Bytes == 0 {
		t.Fatalf("VerifyBackup = %+v, %v", rep, err)
	}
	// The backup opens as a database of its own.
	b, err := Open(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	got, err := b.Get(p.ID, 9)
	b.Close()
	if err != nil || !got.Voted || got.Status != "closed" {
		t.Errorf("restored poll %+v, %v", got, err)
	}

	// A poll without options is reported.
	db, err := sql.Open("sqlite", filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`DELETE FROM poll_option WHERE poll_id = 2`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	// A relative path, as typed.
	wd, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(wd)
	if rep, err := VerifyBackup(FileName); err != nil || rep.OK() {
		t.Errorf("VerifyBackup of a broken backup = %+v, %v", rep, err)
	}
}
