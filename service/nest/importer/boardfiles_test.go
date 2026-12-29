// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package importer

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestBoardFiles(t *testing.T) {
	home := t.TempDir()
	b := BoardFiles(home)
	if got, want := b.PostsDir("newBoard"), filepath.Join(home, "boards/N/newBoard"); got != want {
		t.Errorf("a new board is at %s, want %s", got, want)
	}
	for _, dir := range []string{"boards/t/test", "boards/Old"} {
		os.MkdirAll(filepath.Join(home, dir), 0755)
	}
	for board, want := range map[string]string{"test": "boards/t/test", "Old": "boards/Old", "": "boards"} {
		if got := b.PostsDir(board); got != filepath.Join(home, want) {
			t.Errorf("PostsDir(%q) = %s, want %s", board, got, want)
		}
	}
	file := filepath.Join(home, "boards/t/test/M.1.A.001")
	os.WriteFile(file, []byte("x"), 0644)
	if got := b.PostPaths("", "M.1.A.001"); !slices.Equal(got, []string{file}) {
		t.Errorf("PostPaths of no board = %q", got)
	}
	if got := b.PostPaths("test", "M.1.A.001"); !slices.Contains(got, file) {
		t.Errorf("PostPaths = %q", got)
	}
	if b.HiddenPostBody() != nil {
		t.Error("a body without a file")
	}
}
