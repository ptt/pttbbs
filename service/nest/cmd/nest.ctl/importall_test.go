// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// import-board --all imports the boards of .BRD that have posts of their
// own: not empty slots or boards without .DIR.
func TestBoardsToImport(t *testing.T) {
	bbsHome := t.TempDir()
	record := func(name string) []byte {
		b := make([]byte, brdRecordSize)
		copy(b, name)
		return b
	}
	var brd []byte
	for _, r := range [][]byte{
		record("Alpha"),
		make([]byte, brdRecordSize), // deleted slot
		record("Group"),             // no .DIR
		record("Beta"),
	} {
		brd = append(brd, r...)
	}
	brdPath := filepath.Join(bbsHome, ".BRD")
	if err := os.WriteFile(brdPath, brd, 0644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Alpha", "Beta"} {
		dir := filepath.Join(bbsHome, "boards", name[:1], name)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".DIR"), nil, 0644); err != nil {
			t.Fatal(err)
		}
	}
	boards, skipped, err := boardsToImport(bbsHome, brdPath)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(boards, []string{"Alpha", "Beta"}) || !reflect.DeepEqual(skipped, []string{"Group"}) {
		t.Errorf("boardsToImport = %v (skipped %v)", boards, skipped)
	}
}
