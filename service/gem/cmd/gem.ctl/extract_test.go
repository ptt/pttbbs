// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package main

import (
	"os"
	"path/filepath"
	"testing"

	"pttbbs/gem/storage"
)

// extract-backup writes an area (or its trash) of a backup as files,
// without gem.svc.
func TestExtractBackup(t *testing.T) {
	dir := t.TempDir()
	st, err := storage.Open(storage.Options{Dir: filepath.Join(dir, "gem.pebble"), NoSync: true, NoReaper: true, CacheMB: 8})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.CreateRoot("board:Test"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"M.1.A", "M.2.A"} {
		var h storage.Header
		h.SetName(name)
		h.SetTitle([]byte(name))
		if _, _, err := st.AddFile("board:Test", nil, -1, h, []byte("body of "+name)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.Delete(storage.Ref{Root: "board:Test", Index: 1, Name: "M.2.A"}, "sysop"); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(dir, "backup")
	if err := st.Checkpoint(backup); err != nil {
		t.Fatal(err)
	}
	st.Close()

	out := filepath.Join(dir, "out")
	if rc := extractBackup([]string{"-o", out, "Test", backup}); rc != 0 {
		t.Fatalf("extract-backup = %d", rc)
	}
	if got, err := os.ReadFile(filepath.Join(out, "M.1.A")); err != nil || string(got) != "body of M.1.A" {
		t.Errorf("M.1.A = %q, %v", got, err)
	}
	if fi, err := os.Stat(filepath.Join(out, ".DIR")); err != nil || fi.Size() != storage.HeaderSize {
		t.Errorf(".DIR: %v %v", fi, err)
	}
	if rc := extractBackup([]string{"-o", out, "Test", backup}); rc == 0 {
		t.Error("wrote into a directory that is not empty")
	}
	trash := filepath.Join(dir, "trash")
	if rc := extractBackup([]string{"-trash", "-o", trash, "Test", backup}); rc != 0 {
		t.Fatalf("extract-backup -trash = %d", rc)
	}
	if des, _ := os.ReadDir(trash); len(des) != 2 { // .DIR and the deleted file
		t.Errorf("trash: %v", des)
	}
	if rc := extractBackup([]string{"-list", backup}); rc != 0 {
		t.Errorf("extract-backup -list = %d", rc)
	}
}
