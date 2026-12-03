// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package svcctl

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestVerifyDue(t *testing.T) {
	sun := time.Date(2026, 11, 29, 4, 30, 0, 0, time.Local)  // a Sunday
	first := time.Date(2026, 12, 1, 4, 30, 0, 0, time.Local) // a Tuesday
	for _, c := range []struct {
		spec      string
		sun, tue1 bool
	}{
		{"never", false, false},
		{"", false, false},
		{"always", true, true},
		{"sun", true, false},
		{"Sunday", true, false},
		{"mon, tue", false, true},
		{"1", false, true},
		{"1,sun", true, true},
		{"29", true, false},
	} {
		got1, err := VerifyDue(c.spec, sun)
		got2, err2 := VerifyDue(c.spec, first)
		if err != nil || err2 != nil || got1 != c.sun || got2 != c.tue1 {
			t.Errorf("VerifyDue(%q) = %v, %v (%v, %v); want %v, %v", c.spec, got1, got2, err, err2, c.sun, c.tue1)
		}
	}
	for _, bad := range []string{"0", "32", "weekly", "su"} {
		if _, err := VerifyDue(bad, sun); err == nil {
			t.Errorf("VerifyDue(%q): no error", bad)
		}
	}
}

func TestBackupSet(t *testing.T) {
	b := DefaultBackup()
	for _, kv := range [][2]string{
		{"dest", "backup/gem"}, {"log", "~/log/gem.backup.log"},
		{"keep", "7"}, {"keep_local", "3"}, {"verify", "sun"}, {"cross", "yes"},
	} {
		if known, err := b.Set(kv[0], kv[1], "/home/bbs"); !known || err != nil {
			t.Fatalf("Set(%q, %q) = %v, %v", kv[0], kv[1], known, err)
		}
	}
	want := Backup{Dest: "/home/bbs/backup/gem", Cross: true, Keep: 7, KeepLocal: 3, Verify: "sun", Log: "/home/bbs/log/gem.backup.log"}
	if b != want {
		t.Errorf("got %+v, want %+v", b, want)
	}
	if known, _ := b.Set("nope", "1", "/home/bbs"); known {
		t.Error("unknown key accepted")
	}
	for _, kv := range [][2]string{{"keep", "0"}, {"verify", "weekly"}, {"cross", "maybe"}} {
		if _, err := b.Set(kv[0], kv[1], "/home/bbs"); err == nil {
			t.Errorf("Set(%q, %q): no error", kv[0], kv[1])
		}
	}
	if p := BackupPath("/mnt/backup", "/home/bbs"); p != "/mnt/backup" {
		t.Errorf("BackupPath(abs) = %q", p)
	}
}

func TestStartBackup(t *testing.T) {
	dir := t.TempDir()
	lock := filepath.Join(dir, "run", "x.backup.lock")
	logPath := filepath.Join(dir, "log", "x.backup.log")
	realStderr := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	defer func() { os.Stderr = realStderr }()

	for i, rc := range []int{0, 1} {
		end, err := StartBackup(lock, logPath, "x.ctl daily-backup")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := StartBackup(lock, "", "again"); err == nil || !strings.Contains(err.Error(), "another backup") {
			t.Errorf("second StartBackup: %v", err)
		}
		fmt.Printf("out %d\n", i)
		fmt.Fprintf(os.Stderr, "err %d\n", i)
		end(rc)
	}
	w.Close()
	mailed := make([]byte, 4096)
	n, _ := r.Read(mailed)
	if s := string(mailed[:n]); !strings.Contains(s, "failed (exit 1)") || strings.Contains(s, "err 0") {
		t.Errorf("real stderr = %q", s)
	}
	b, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"out 0\nerr 0\n", "done in", "out 1\nerr 1\n", "FAILED (exit 1)"} {
		if !strings.Contains(string(b), s) {
			t.Errorf("log lacks %q:\n%s", s, b)
		}
	}
	if strings.Count(string(b), "x.ctl daily-backup") != 2 {
		t.Errorf("log should be appended:\n%s", b)
	}
}

func TestLoadBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "readmark.svc.conf")
	if b, err := LoadBackup(path, "/home/bbs"); err != nil || b != DefaultBackup() {
		t.Fatalf("missing file: %+v, %v", b, err)
	}
	os.WriteFile(path, []byte("cache-mb = 64\n-v\n[backup]\ndest = ~/backup/readmark\nkeep-local = 3\nverify = sun\n"), 0644)
	b, err := LoadBackup(path, "/home/bbs")
	want := Backup{Dest: "/home/bbs/backup/readmark", Keep: 35, KeepLocal: 3, Verify: "sun"}
	if err != nil || b != want {
		t.Fatalf("got %+v, %v, want %+v", b, err, want)
	}
	for _, bad := range []string{"[backup]\nnope = 1\n", "[backup]\nkeep = 0\n", "[backup]\ndest\n"} {
		os.WriteFile(path, []byte(bad), 0644)
		if _, err := LoadBackup(path, "/home/bbs"); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
}

func TestUpdateLatest(t *testing.T) {
	root := t.TempDir()
	for i, name := range []string{"daily-1", "daily-2"} {
		os.Mkdir(filepath.Join(root, name), 0755)
		mt := time.Now().Add(time.Duration(i-2) * time.Hour)
		os.Chtimes(filepath.Join(root, name), mt, mt)
		if err := UpdateLatest(root, name); err != nil {
			t.Fatal(err)
		}
		if got, err := os.Readlink(filepath.Join(root, LatestLink)); err != nil || got != name {
			t.Fatalf("latest -> %q, %v; want %q", got, err, name)
		}
	}
	// Neither a backup to link to nor to prune.
	if got := LatestBackupDir(root); got != filepath.Join(root, "daily-2") {
		t.Errorf("LatestBackupDir = %q", got)
	}
	if n, err := PruneBackups(root, 1); n != 1 || err != nil {
		t.Errorf("PruneBackups = %d, %v", n, err)
	}
	if ents, _ := os.ReadDir(root); len(ents) != 2 {
		t.Errorf("left %v", ents)
	}
}
