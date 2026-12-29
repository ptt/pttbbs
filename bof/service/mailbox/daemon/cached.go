// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"crypto/sha256"
	"log"

	"bof/lib/filecache"
	"bof/lib/svcmsg"
	"bof/lib/svctext"
	"bof/service/mailbox/store"
	"bof/siteapi"
)

// fileCacheReport is what BBS_GET_CACHED_PRIVATE_MESSAGE and the file cache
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
func fileKey(m *store.Mail, c siteapi.Codec) filecache.Key {
	tag := byte('b')
	if svctext.IsUTF8(c) {
		tag = 'u'
	}
	return sha256.Sum256(append(m.Blob[:], tag))
}

// getCached answers BBS_GET_CACHED_PRIVATE_MESSAGE: the content of a mail as
// a file shared by every reader, found by its hash (a hit reads nothing
// from the database but the record).
func (s *Server) getCached(mailbox, filename string) (m svcmsg.Msg, _ error) {
	st, codec := s.cfg.Store, s.cfg.Store.Codec()
	file := func(path string, n uint64) (svcmsg.Msg, error) {
		m.Add("path", path)
		m.AddInt("bbs_bytes", int64(n))
		return m, nil
	}
	s.cacheMu.Lock()
	s.cacheGets++
	s.cacheMu.Unlock()
	if files := s.cfg.Files; files != nil {
		v, err := st.Find(mailbox, filename)
		if err != nil {
			return nil, err
		}
		if p, ok := files.Lookup(fileKey(v, codec)); ok {
			return file(p, v.FileSize)
		}
	}
	v, data, err := st.Get(mailbox, filename)
	if err != nil {
		return nil, err
	}
	data = codec.EncodeContent(data)
	if files := s.cfg.Files; files != nil {
		p, ok, err := files.Put(fileKey(v, codec), data)
		if err != nil {
			log.Printf("[mailbox.svc] File cache: %v", err)
		} else if ok {
			return file(p, uint64(len(data)))
		}
	}
	s.cacheMu.Lock()
	s.cacheInline++
	s.cacheMu.Unlock()
	m.AddBytes("content", data)
	return m, nil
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
