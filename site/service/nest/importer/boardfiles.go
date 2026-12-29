// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package importer

import (
	"os"
	"path/filepath"
	"strings"

	"bof-site/siteconst"
)

// BoardFiles is storage.SiteFiles on the boards/ of the BBSHOME that it is.
type BoardFiles string

func (b BoardFiles) path(name ...string) string {
	return filepath.Join(append([]string{string(b), "boards"}, name...)...)
}

// PostsDir also finds a board whose letter is not in its case, or missing.
func (b BoardFiles) PostsDir(board string) string {
	if board == "" {
		return b.path()
	}
	c := board[:1]
	for _, dir := range []string{
		b.path(strings.ToUpper(c), board), b.path(strings.ToLower(c), board),
		b.path(c, board), b.path(board),
	} {
		if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
			return dir
		}
	}
	return b.path(strings.ToUpper(c), board)
}

func (b BoardFiles) PostPaths(board, file string) []string {
	if board != "" {
		c := board[:1]
		return []string{
			b.path(c, board, file), b.path(strings.ToUpper(c), board, file),
			b.path(strings.ToLower(c), board, file), b.path(board, file),
		}
	}
	paths, _ := filepath.Glob(b.path("*", "*", file))
	if len(paths) == 0 {
		paths, _ = filepath.Glob(b.path("*", file))
	}
	return paths
}

func (b BoardFiles) HiddenPostBody() []byte {
	text, _ := os.ReadFile(filepath.Join(string(b), siteconst.FN_HIDDEN_POST))
	return text
}
