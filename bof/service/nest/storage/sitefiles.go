// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

// SiteFiles is where the site reads posts as files, a cache that the engines
// write (config.BoardFiles).
type SiteFiles interface {
	// PostsDir is the directory of the posts of community, which may not be
	// there yet.
	PostsDir(community string) string
	// PostPaths are where the file of a post from before nest.svc may be,
	// the best first; community is "" if it is not known.
	PostPaths(community, postFile string) []string
	// HiddenPostBody is what hidden posts show, in the encoding of the site or
	// UTF-8; nil for model.HiddenPostBody.
	HiddenPostBody() []byte
}

// noFiles is a site that reads no files of posts.
type noFiles struct{}

func (noFiles) PostsDir(string) string            { return "" }
func (noFiles) PostPaths(string, string) []string { return nil }
func (noFiles) HiddenPostBody() []byte            { return nil }
