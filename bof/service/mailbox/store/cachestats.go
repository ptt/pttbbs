// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"sync/atomic"
)

// CacheCounters count what the store wrote to the cache (home/<c>/<id>/)
// since they were last taken: what keeping it costs.
type CacheCounters struct {
	// Mail files: written (with bytes), hard links of copies, removed.
	Files     int64 `json:"files"`
	FileBytes int64 `json:"file_bytes"`
	Links     int64 `json:"links"`
	Removed   int64 `json:"removed"`
	// .DIR: records appended, replaced, removed, and whole rewrites;
	// bytes written (records appended or replaced, whole rewrites).
	DirAppends  int64 `json:"dir_appends"`
	DirReplaces int64 `json:"dir_replaces"`
	DirRemoves  int64 `json:"dir_removes"`
	DirWrites   int64 `json:"dir_writes"`
	DirBytes    int64 `json:"dir_bytes"`
	Renders     int64 `json:"renders"`
	// Mailboxes imported again by their first command (state.go).
	Imports int64 `json:"lazy_imports"`
}

type cacheCounts struct {
	files, fileBytes, links, removed                         atomic.Int64
	dirAppends, dirReplaces, dirRemoves, dirWrites, dirBytes atomic.Int64
	renders, imports                                         atomic.Int64
}

func (n *cacheCounts) file(size int) {
	n.files.Add(1)
	n.fileBytes.Add(int64(size))
}

// CacheCounters returns the counters, and with take starts them again.
func (s *Store) CacheCounters(take bool) CacheCounters {
	n := &s.counts
	get := func(v *atomic.Int64) int64 {
		if take {
			return v.Swap(0)
		}
		return v.Load()
	}
	return CacheCounters{
		Files: get(&n.files), FileBytes: get(&n.fileBytes), Links: get(&n.links),
		Removed: get(&n.removed), DirAppends: get(&n.dirAppends),
		DirReplaces: get(&n.dirReplaces), DirRemoves: get(&n.dirRemoves),
		DirWrites: get(&n.dirWrites), DirBytes: get(&n.dirBytes),
		Renders: get(&n.renders), Imports: get(&n.imports),
	}
}

// countingCache counts the changes of .DIR on their way to the Cache.
type countingCache struct {
	Cache
	n *cacheCounts
}

func (c countingCache) Append(mailbox string, r *Record) error {
	c.n.dirAppends.Add(1)
	c.n.dirBytes.Add(int64(c.Cache.RecordSize()))
	return c.Cache.Append(mailbox, r)
}

func (c countingCache) Replace(mailbox string, r *Record) error {
	c.n.dirReplaces.Add(1)
	c.n.dirBytes.Add(int64(c.Cache.RecordSize()))
	return c.Cache.Replace(mailbox, r)
}

func (c countingCache) Remove(mailbox string, filenames []string) error {
	c.n.dirRemoves.Add(int64(len(filenames)))
	return c.Cache.Remove(mailbox, filenames)
}

func (c countingCache) WriteDir(mailbox string, rs []Record) error {
	c.n.dirWrites.Add(1)
	c.n.dirBytes.Add(int64(len(rs) * c.Cache.RecordSize()))
	return c.Cache.WriteDir(mailbox, rs)
}
