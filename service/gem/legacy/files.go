// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package legacy

import (
	"fmt"
	"path/filepath"

	"bof/service/gem/daemon"
	"bof/service/gem/storage"
	"bof/siteapi"
)

// oldDirTitle (Big5 "[舊目錄] ", Text) heads the title of a directory that
// an import attaches, e.g. one of two directories of a board differing in case.
var oldDirTitle = []byte{'[', 0xc2, 0xc2, 0xa5, 0xd8, 0xbf, 0xfd, ']', ' '}

// Files is daemon.LegacyFiles on the man/ of a BBS.
type Files struct {
	bbsHome string
	codec   siteapi.Codec
	homes   []string // BBSHOME and where it was, for link targets
}

func NewFiles(bbsHome string, c siteapi.Codec) *Files {
	return &Files{bbsHome, c, Homes(bbsHome, DefaultOldHomes)}
}

func (f *Files) Import(st *storage.Store, root string, o daemon.ImportOptions) (fmt.Stringer, error) {
	opts := ImportOptions{BBSHome: f.bbsHome, Root: root, Codec: f.codec,
		Dir: o.Dir, Replace: o.Replace, Workers: o.Workers, Stop: o.Stop, Logf: o.Logf}
	if o.Attach {
		name, _ := f.codec.EscapeText([]byte(filepath.Base(o.Dir)))
		opts.Attach = &storage.Meta{Title: Text(oldDirTitle) + name}
	}
	return ImportRoot(st, opts)
}

func (f *Files) ImportDigest(st *storage.Store, board string, o daemon.ImportOptions) (DigestStats, error) {
	return ImportDigest(st, ImportDigestOptions{BBSHome: f.bbsHome, Board: board, Codec: f.codec,
		Dir: o.Dir, Workers: o.Workers, Stop: o.Stop, Logf: o.Logf})
}

func (f *Files) Export(st *storage.Store, root, dir string) (fmt.Stringer, error) {
	return ExportRoot(st, root, dir, f.bbsHome, f.codec)
}

func (f *Files) RenderRecords(entries []storage.Entry) []byte { return RenderDIR(entries, f.codec) }

func (f *Files) Index(st *storage.Store, root string) ([]byte, error) { return Index(st, root) }

func (f *Files) ResolveLinks(st *storage.Store, oldHomes []string, keep func(root, rel string) bool,
	logf func(format string, args ...any)) (storage.ResolveStats, error) {
	if len(oldHomes) == 0 {
		oldHomes = DefaultOldHomes
	}
	return ResolveLinks(st, f.bbsHome, oldHomes, keep, logf)
}

func (f *Files) LinkPaths(root string, dir []string, target string) []string {
	var paths []string
	if rel, ok := BBSPath(f.homes, root, dir, target); ok {
		paths = append(paths, rel)
	}
	if IsHomeRelative(target) {
		paths = append(paths, target)
	}
	return paths
}
