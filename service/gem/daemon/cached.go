// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package daemon

import (
	"log"

	"pttbbs/filecache"
	"pttbbs/gem/storage"
)

// getCached answers GET_CACHED: a file is found by the SHA-256 of its
// content, so a hit reads nothing from the store.
func (s *Server) getCached(q *request, rf storage.Ref, role storage.Role) error {
	inline := func(data []byte, mtime int64) error {
		q.ok("%d %d -", len(data), mtime)
		q.w.Write(data)
		return nil
	}
	if data, mtime, ok, err := s.readLink(rf, role); ok || err != nil {
		if err != nil {
			return err
		}
		return inline(data, mtime)
	}
	if s.cfg.Files != nil {
		e, _, err := s.st.StatAs(rf.Root, rf.Path, rf.Index, rf.Name, role)
		if err == nil && e.Kind == storage.KindFile {
			if p, ok := s.cfg.Files.Lookup(filecache.Key(e.Blob)); ok {
				q.ok("%d %d %s", e.Size, e.Mtime, p)
				return nil
			}
		}
	}
	data, e, err := s.st.ReadFileAs(rf.Root, rf.Path, rf.Index, rf.Name, role)
	if err != nil {
		return err
	}
	if s.cfg.Files != nil {
		p, ok, err := s.cfg.Files.Put(filecache.Key(e.Blob), data)
		if err != nil {
			log.Printf("[gem.svc] file cache: %v", err)
		} else if ok {
			q.ok("%d %d %s", len(data), e.Mtime, p)
			return nil
		}
	}
	return inline(data, e.Mtime)
}
