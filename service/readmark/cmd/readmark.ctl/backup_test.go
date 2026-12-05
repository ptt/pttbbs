// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"

	"pttbbs/readmark/marks"
	"pttbbs/readmark/store"
)

func TestExtractBackup(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	now := uint32(time.Now().Unix())
	if err := s.Save("tester", 7, []marks.Board{{BID: 1, W: now}, {BID: 2, W: now}}); err != nil {
		t.Fatal(err)
	}
	cp := filepath.Join(dir, "daily-1")
	if err := s.Checkpoint(cp); err != nil {
		t.Fatal(err)
	}
	s.Close()

	for _, args := range [][]string{{"-list", cp}, {"Tester", cp}} {
		if err := extractBackup(args); err != nil {
			t.Errorf("%v: %v", args, err)
		}
	}
	if err := extractBackup([]string{"nobody", cp}); err == nil {
		t.Error("a person without marks: want an error")
	}
	out := filepath.Join(dir, ".readmark")
	if err := extractBackup([]string{"-o", out, "tester", cp}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil || len(data) < 8 || string(data[:4]) != "RMK3" || binary.LittleEndian.Uint32(data[4:]) != 7 {
		t.Fatalf(".readmark: %v %q", err, data)
	}
	if bs, err := marks.Decode(data[8:]); err != nil || len(bs) != 2 {
		t.Errorf(".readmark boards: %+v, %v", bs, err)
	}
	if err := extractBackup([]string{"-o", out, "tester", cp}); err == nil {
		t.Error("-o onto a file: want an error")
	}
}
