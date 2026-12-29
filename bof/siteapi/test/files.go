// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package sitetest

import (
	"os"
	"path/filepath"
)

// PostFiles is storage.SiteFiles of nest.svc on the directory that it is: a
// directory for each community, and hidden.txt.
type PostFiles string

func (f PostFiles) PostsDir(community string) string {
	return filepath.Join(string(f), "posts", community)
}

func (f PostFiles) PostPaths(community, file string) []string {
	return []string{filepath.Join(f.PostsDir(community), file)}
}

func (f PostFiles) HiddenPostBody() []byte {
	text, _ := os.ReadFile(filepath.Join(string(f), "hidden.txt"))
	return text
}
