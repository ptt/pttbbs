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

func TestFormatProgress(t *testing.T) {
	if got := formatProgress("Test: ", "", 25, 100); got != "\rTest: 25/100 (25%)" {
		t.Errorf("with total: got %q", got)
	}
	if got := formatProgress("", "engine 0 posts.pebble", 27000000, 0); got != "\rengine 0 posts.pebble: 27000000" {
		t.Errorf("with phase: got %q", got)
	}
	if got := formatProgress("", "", 27000000, 0); got != "\rscanned 27000000" {
		t.Errorf("without total or phase: got %q", got)
	}
}
