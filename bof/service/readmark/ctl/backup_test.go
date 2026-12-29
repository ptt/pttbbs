// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package ctl

import (
	"path/filepath"
	"testing"
	"time"

	"bof/service/readmark/marks"
	"bof/service/readmark/store"
	"bof/siteapi"
)

func TestExtractBackup(t *testing.T) {
	siteapi.SiteLimits = siteapi.DefaultLimits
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
}
