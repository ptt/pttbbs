// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"fmt"

	"bof/service/gem/storage"
)

// LegacyFiles are the gem areas as files, as the site had them before
// gem.svc: it knows where they are, their records and their encoding.
type LegacyFiles interface {
	// Import makes the area root of its files, or of those in o.Dir.
	Import(st *storage.Store, root string, o ImportOptions) (fmt.Stringer, error)
	// ImportDigest adds the digest of board to its area.
	ImportDigest(st *storage.Store, board string, o ImportOptions) (DigestStats, error)
	// Export writes the area root as files in dir.
	Export(st *storage.Store, root, dir string) (fmt.Stringer, error)
	// RenderRecords is the list of entries as those files have it.
	RenderRecords(entries []storage.Entry) []byte
	// Index is the table of contents of root, in UTF-8.
	Index(st *storage.Store, root string) ([]byte, error)
	// ResolveLinks follows links to where BBSHOME is and to where it was
	// (oldHomes; none: the default). keep tells the links that stay.
	ResolveLinks(st *storage.Store, oldHomes []string, keep func(root, rel string) bool,
		logf func(format string, args ...any)) (storage.ResolveStats, error)
	// LinkPaths are the files, relative to BBSHOME, that a link of root in
	// dir to target may name, the likelier first.
	LinkPaths(root string, dir []string, target string) []string
}

// ImportOptions are those of BBS_IMPORT_GEM_AREA and BBS_IMPORT_DIGEST.
type ImportOptions struct {
	Dir     string // "": where the site has them
	Replace bool
	Attach  bool // add Dir as a directory of the area
	Workers int
	Stop    <-chan struct{}
	Logf    func(format string, args ...any)
}

// DigestStats counts what ImportDigest did.
type DigestStats struct {
	Total    int
	Added    int
	Existing int
	Missing  int
	Errors   int
	Bytes    int64
}

func (s DigestStats) String() string {
	return fmt.Sprintf("total=%d added=%d existing=%d missing=%d errors=%d bytes=%d",
		s.Total, s.Added, s.Existing, s.Missing, s.Errors, s.Bytes)
}
