// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package daemon

import (
	"crypto/sha256"
	"log"

	"pttbbs/filecache"
	"pttbbs/mailbox/store"
)

// fileCacheReport is what GET_PRIVATE_MESSAGE_CACHED and the file cache
// did, in the extra of STATS and of the stats log.
type fileCacheReport struct {
	Gets int64 `json:"gets"`
	// Answered with the content: too big, no cache, errors.
	Inline int64 `json:"inline"`
	filecache.Counters
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
	Max   int64 `json:"max"`
}

// fileKey names the file of the content of m as the cache keeps it: in
// the storage encoding, so the codec is part of the key.
func fileKey(m *store.Mail, c store.Codec) filecache.Key {
	tag := byte('b')
	if c.StorageUTF8 {
		tag = 'u'
	}
	return sha256.Sum256(append(m.Blob[:], tag))
}

// getCached answers GET_PRIVATE_MESSAGE_CACHED: the content of a mail as
// a file shared by every reader, found by its hash (a hit reads nothing
// from the database but the record).
func (s *Server) getCached(q *boxRequest, mailbox, filename string) error {
	st := s.cfg.Store
	s.cacheMu.Lock()
	s.cacheGets++
	s.cacheMu.Unlock()
	if files := s.cfg.Files; files != nil {
		m, err := st.Find(mailbox, filename)
		if err != nil {
			return err
		}
		if p, ok := files.Lookup(fileKey(m, q.codec)); ok {
			q.ok("%d %s", m.FileSize, p)
			return nil
		}
	}
	m, data, err := st.Get(mailbox, filename)
	if err != nil {
		return err
	}
	data = q.codec.ContentOut(data)
	if files := s.cfg.Files; files != nil {
		p, ok, err := files.Put(fileKey(m, q.codec), data)
		if err != nil {
			log.Printf("[mailbox.svc] File cache: %v", err)
		} else if ok {
			q.ok("%d %s", len(data), p)
			return nil
		}
	}
	s.cacheMu.Lock()
	s.cacheInline++
	s.cacheMu.Unlock()
	q.ok("%d -", len(data))
	q.w.Write(data)
	return nil
}

func (s *Server) fileCacheReport(take bool) *fileCacheReport {
	files := s.cfg.Files
	if files == nil {
		return nil
	}
	s.cacheMu.Lock()
	fc := &fileCacheReport{Gets: s.cacheGets, Inline: s.cacheInline,
		Counters: files.Counters(take), Max: files.Max}
	if take {
		s.cacheGets, s.cacheInline = 0, 0
	}
	s.cacheMu.Unlock()
	fc.Files, fc.Bytes = files.Stats()
	return fc
}
