// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package legacy

import (
	"path"
	"path/filepath"
	"slices"
	"strings"

	"pttbbs/gem/storage"
)

// etcLinks are the symbolic links of etc/ into gem areas that util/initbbs
// made (mbbsd now names those areas directly), which links of man/ may go
// through.
var etcLinks = [][2]string{
	{"etc/SONGBOOK", "man/boards/N/Note/SONGBOOK"},
	{"etc/SONGO", "man/boards/N/Note/SONGO"},
}

// DefaultOldHomes are where BBSHOME was when links were made, besides the
// BBSHOME of now: absolute targets under them are taken as under BBSHOME.
var DefaultOldHomes = []string{"/home/bbs"}

// cutPath cuts the path prefix p (followed by '/' or the end) from s.
func cutPath(s, p string) (string, bool) {
	rest, ok := strings.CutPrefix(s, p)
	if !ok || (rest != "" && rest[0] != '/') {
		return "", false
	}
	return strings.TrimPrefix(rest, "/"), true
}

// Link targets are kept as readlink(2) gave them (an import keeps the
// symbolic links of man/ as they are), or start with HomePrefix: gem.ctl
// link records "~/etc/Welcome", which stays right if BBSHOME moves.

// HomePrefix ("~/") stands for BBSHOME in a link target.
const HomePrefix = "~/"

// Homes returns bbsHome and oldHomes, cleaned and absolute, then the real
// paths (symbolic links followed) of those that are different.
func Homes(bbsHome string, oldHomes []string) []string {
	var homes []string
	add := func(h string) {
		if h = path.Clean(h); path.IsAbs(h) && h != "/" && !slices.Contains(homes, h) {
			homes = append(homes, h)
		}
	}
	for _, h := range append([]string{bbsHome}, oldHomes...) {
		add(h)
	}
	for _, h := range slices.Clone(homes) {
		if r, err := filepath.EvalSymlinks(h); err == nil {
			add(r)
		}
	}
	return homes
}

// homeRel returns the path relative to BBSHOME of the absolute path p: by
// its name under one of homes, else by its real path (symbolic links
// followed, if it exists).
func homeRel(homes []string, p string) (string, bool) {
	p = path.Clean(p)
	for _, h := range homes {
		if rest, ok := cutPath(p, h); ok {
			return rest, true
		}
	}
	if r, err := filepath.EvalSymlinks(p); err == nil && r != p {
		for _, h := range homes {
			if rest, ok := cutPath(r, h); ok {
				return rest, true
			}
		}
	}
	return "", false
}

// BBSPath returns the path relative to BBSHOME that a link target names:
// after HomePrefix, absolute under homes (see homeRel), or relative to the
// link in dir of root.
func BBSPath(homes []string, root string, dir []string, target string) (string, bool) {
	var p string
	if rest, ok := strings.CutPrefix(target, HomePrefix); ok {
		p = rest
	} else if path.IsAbs(target) {
		var ok bool
		if p, ok = homeRel(homes, target); !ok {
			return "", false
		}
	} else {
		base := RootDir("", root)
		if base == "" {
			return "", false
		}
		p = path.Join(append([]string{base}, append(dir, target)...)...)
	}
	p = path.Clean(p)
	if p == "" || p == "." || p == ".." || strings.HasPrefix(p, "../") {
		return "", false
	}
	return p, true
}

// IsHomeRelative tells a relative target that gem.ctl link once kept
// relative to BBSHOME without HomePrefix, e.g. "etc/Welcome".
func IsHomeRelative(target string) bool {
	return target != "" && !path.IsAbs(target) && !strings.HasPrefix(target, ".") &&
		!strings.HasPrefix(target, HomePrefix)
}

// LinkTargets maps link targets (see BBSPath) to gem areas, for
// storage.ResolveLinks.
func LinkTargets(bbsHome string, oldHomes []string) storage.LinkTarget {
	homes := Homes(bbsHome, oldHomes)
	return func(root string, dir []string, target string) (string, []string, bool) {
		p, ok := BBSPath(homes, root, dir, target)
		if !ok {
			return "", nil, false
		}
		for _, l := range etcLinks {
			if rest, ok := cutPath(p, l[0]); ok {
				p = path.Join(l[1], rest)
				break
			}
		}
		return splitManPath(p)
	}
}

// splitManPath splits a path relative to BBSHOME into a gem area and the
// names below it.
func splitManPath(p string) (string, []string, bool) {
	var root string
	var names []string
	parts := strings.Split(p, "/")
	switch {
	case len(parts) >= 4 && parts[0] == "man" && parts[1] == "boards" && len(parts[2]) == 1:
		root, names = storage.BoardRoot(parts[3]), parts[4:]
	case len(parts) >= 3 && parts[0] == "man" && parts[1] == "boards" && len(parts[2]) > 1:
		// The layout before man/boards/<letter>/: man/boards/<board>.
		root, names = storage.BoardRoot(parts[2]), parts[3:]
	case len(parts) >= 1 && parts[0] == "man" && (len(parts) == 1 || parts[1] != "boards"):
		root, names = storage.RootSite, parts[1:]
	case len(parts) >= 4 && parts[0] == "home" && parts[3] == "man":
		root, names = storage.UserRoot(parts[2]), parts[4:]
	default:
		return "", nil, false
	}
	if !storage.ValidRoot(root) {
		return "", nil, false
	}
	for _, n := range names {
		if !storage.ValidName(n) {
			return "", nil, false
		}
	}
	return root, names, true
}

// ResolveLinks resolves the man/ links of every gem area of st, and turns
// links to .index into table of contents entries. Links to files that
// keep (may be nil) allows for their area (by the path relative to
// BBSHOME) stay links, as they are.
func ResolveLinks(st *storage.Store, bbsHome string, oldHomes []string, keep func(root, target string) bool, logf func(format string, args ...any)) (storage.ResolveStats, error) {
	opts := storage.ResolveOptions{
		Target:      LinkTargets(bbsHome, oldHomes),
		IsIndex:     isIndexLink,
		IndexHeader: func(h *storage.Header, taken map[string]bool) { setIndexHeader(st, h, taken) },
		Logf:        logf,
	}
	if keep != nil {
		homes := Homes(bbsHome, oldHomes)
		opts.Keep = func(root string, dir []string, target string) (string, bool) {
			if p, ok := BBSPath(homes, root, dir, target); ok && keep(root, p) {
				return target, true
			}
			// gem.ctl link once kept targets relative to BBSHOME.
			return target, IsHomeRelative(target) && keep(root, path.Clean(target))
		}
	}
	return st.ResolveLinksWith(opts)
}
