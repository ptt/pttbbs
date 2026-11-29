// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package daemon

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"pttbbs/gem/legacy"
	"pttbbs/gem/protocol"
	"pttbbs/gem/storage"
)

// Links to files outside the gem areas: an entry of KindLink whose target
// (relative to BBSHOME) is under a prefix its board allows ([board] links
// of gem.svc.conf). It is shown and read as a file, and written through to
// its target, so the file is kept in one place (e.g. the welcome screens
// in etc/ edited in the gem area of Note). Copying it copies the content,
// never the link; only gem.ctl link (SET_LINK) makes one.

// keepLink tells resolve-links which links to keep (rel: the path of the
// target relative to BBSHOME).
func (s *Server) keepLink(root, rel string) bool {
	if s.cfg.LinkFile == nil {
		return false
	}
	_, ok := s.cfg.LinkFile(root, rel)
	return ok
}

// linkPath returns the file a link of root in dir to target names, if its
// board may link to it.
func (s *Server) linkPath(root string, dir []string, target string) (string, bool) {
	if s.cfg.LinkFile == nil {
		return "", false
	}
	if rel, ok := legacy.BBSPath(s.homes(), root, dir, target); ok {
		if p, ok := s.cfg.LinkFile(root, rel); ok {
			return p, true
		}
	}
	if legacy.IsHomeRelative(target) {
		return s.cfg.LinkFile(root, target)
	}
	return "", false
}

func (s *Server) homes() []string {
	s.homesOnce.Do(func() { s.homeDirs = legacy.Homes(s.cfg.BBSHome, legacy.DefaultOldHomes) })
	return s.homeDirs
}

// linkFile returns the file the link e of root in dir reads and writes,
// checked to be really under BBSHOME (no symbolic link out of it).
func (s *Server) linkFile(root string, dir []string, e *storage.Entry) (string, bool, error) {
	if e.Kind != storage.KindLink {
		return "", false, nil
	}
	p, ok := s.linkPath(root, dir, e.Target)
	if !ok {
		return "", false, nil
	}
	home, err := filepath.EvalSymlinks(s.cfg.BBSHome)
	if err != nil {
		return "", true, err
	}
	real, err := filepath.EvalSymlinks(p)
	if errors.Is(err, fs.ErrNotExist) {
		// Not made yet: its directory must be in BBSHOME.
		var dir string
		if dir, err = filepath.EvalSymlinks(filepath.Dir(p)); err == nil {
			real = filepath.Join(dir, filepath.Base(p))
		}
	}
	if err != nil {
		return "", true, err
	}
	if !strings.HasPrefix(real, home+string(filepath.Separator)) {
		return "", true, &storage.Error{Code: "bbs_gem_link_out_of_bbshome", Detail: fmt.Sprintf("%s is %s, out of BBSHOME (%s)", e.Target, real, home)}
	}
	return real, true, nil
}

// record is protocol.FromEntry, showing a link to a file as that file.
func (s *Server) record(root string, dir []string, e *storage.Entry) protocol.Record {
	rec := protocol.FromEntry(e)
	if p, ok, err := s.linkFile(root, dir, e); ok && err == nil {
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			rec.Kind = storage.KindFile
			rec.Bytes = uint64(fi.Size())
			rec.Mtime = fi.ModTime().Unix()
		}
	}
	return rec
}

// readLink reads the file the entry rf names, if it is a link to one.
func (s *Server) readLink(rf storage.Ref, role storage.Role) (data []byte, mtime int64, ok bool, err error) {
	e, _, err := s.st.StatAs(rf.Root, rf.Path, rf.Index, rf.Name, role)
	if err != nil {
		return nil, 0, false, nil // as the store tells it
	}
	p, ok, err := s.linkFile(rf.Root, rf.Path, &e)
	if !ok || err != nil {
		return nil, 0, ok, err
	}
	fi, err := os.Stat(p)
	if err != nil {
		return nil, 0, true, &storage.Error{Code: storage.ErrNotFound.Code, Detail: e.Target}
	}
	data, err = os.ReadFile(p)
	return data, fi.ModTime().Unix(), true, err
}

// writeLink writes data to the file the entry rf names, if it is a link to
// one (a temporary file renamed over it).
func (s *Server) writeLink(rf storage.Ref, data []byte) (bool, error) {
	e, _, err := s.st.Stat(rf.Root, rf.Path, rf.Index, rf.Name)
	if err != nil {
		return false, nil
	}
	p, ok, err := s.linkFile(rf.Root, rf.Path, &e)
	if !ok || err != nil {
		return ok, err
	}
	if lim := s.limits(rf.Root); lim.Bytes > 0 && int64(len(data)) > lim.Bytes {
		return true, &storage.Error{Code: storage.ErrQuota.Code, Detail: fmt.Sprintf("bytes %d > %d", len(data), lim.Bytes)}
	}
	tmp := p + ".gem.tmp"
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		return true, err
	}
	if err := os.Rename(tmp, p); err != nil {
		os.Remove(tmp)
		return true, err
	}
	return true, nil
}

func (s *Server) limits(root string) storage.Limits {
	if s.cfg.Limits == nil {
		return storage.Limits{}
	}
	return s.cfg.Limits(root)
}

// setLink is SET_LINK <root> <path> <index> <name> <target>, target
// relative to BBSHOME ("~/" or not); the link keeps "~/<target>".
func (s *Server) setLink(rf storage.Ref, target string) (storage.Entry, error) {
	p, ok := s.cfg.LinkFile, false
	var file string
	if p != nil {
		file, ok = p(rf.Root, strings.TrimPrefix(target, legacy.HomePrefix))
	}
	if !ok {
		return storage.Entry{}, &storage.Error{Code: "bbs_gem_link_not_allowed", Detail: fmt.Sprintf("%s may not link to %s ([board] links)", rf.Root, target)}
	}
	// Refused now rather than shown as broken: the file must be there, in
	// BBSHOME once its symbolic links are followed.
	real, _, err := s.linkFile(rf.Root, rf.Path, &storage.Entry{Kind: storage.KindLink, Target: file})
	if err != nil {
		return storage.Entry{}, err
	}
	if fi, err := os.Stat(real); err != nil || !fi.Mode().IsRegular() {
		return storage.Entry{}, &storage.Error{Code: "bbs_gem_link_target_missing", Detail: fmt.Sprintf("%s is not a file", target)}
	}
	rel, _ := filepath.Rel(s.cfg.BBSHome, file)
	return s.st.SetLink(rf, legacy.HomePrefix+rel)
}
