// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"crypto/sha256"
	"fmt"
	"log"
	"os"

	"bof/lib/filecache"
	"bof/lib/svcmsg"
	"bof/lib/svcstats"
	"bof/lib/svctext"
	"bof/service/gem/protocol"
	"bof/service/gem/storage"
	"bof/siteapi"
)

// fileCacheReport is what BBS_GET_CACHED_GEM and the file cache did, in the
// extra of STATS and of the stats log: what to size file_cache_size by.
type fileCacheReport struct {
	Gets int64 `json:"gets"`
	// Answered with the content: links, too big, no cache, errors.
	Inline int64 `json:"inline"`
	filecache.Counters
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
	Max   int64 `json:"max"`
}

// report is the reply of STATS and a line of cfg.StatsLog.
func (s *Server) report(take bool) svcstats.Report {
	rep := s.stats.Report(take)
	if s.cfg.Files == nil {
		return rep
	}
	s.cacheMu.Lock()
	fc := fileCacheReport{Gets: s.cacheGets, Inline: s.cacheInline,
		Counters: s.cfg.Files.Counters(take), Max: s.cfg.Files.Max}
	if take {
		s.cacheGets, s.cacheInline = 0, 0
	}
	s.cacheMu.Unlock()
	fc.Files, fc.Bytes = s.cfg.Files.Stats()
	rep.Extra = map[string]any{"file_cache": fc}
	return rep
}

func (s *Server) writeReport() {
	rep := s.report(true)
	l := rep.Commands[protocol.CmdBBSGetGems]
	msg := fmt.Sprintf("%d lists (%d us on average)", l.Count, l.Micros/max(l.Count, 1))
	if fc, ok := rep.Extra["file_cache"].(fileCacheReport); ok {
		msg += fmt.Sprintf("; file cache: %d gets, %d hits, %d misses (%d again), "+
			"%d written (%d bytes), %d removed; %d files, %d of %d bytes",
			fc.Gets, fc.Hits, fc.Misses, fc.Refetches, fc.Writes, fc.WriteBytes,
			fc.Evictions, fc.Files, fc.Bytes, fc.Max)
	}
	log.Printf("[gem.svc] stats: %s", msg)
	if err := svcstats.Append(s.cfg.StatsLog, rep); err != nil {
		log.Printf("[gem.svc] stats log: %v", err)
	}
}

// fileKey names the file of the content blob as the cache keeps it: in the
// storage encoding, so the codec is part of the key.
func fileKey(blob storage.BlobID, c siteapi.Codec) filecache.Key {
	tag := byte('b')
	if svctext.IsUTF8(c) {
		tag = 'u'
	}
	return sha256.Sum256(append(blob[:], tag))
}

// getCached answers with a file (shared: not to change or remove), found by
// the SHA-256 of its content, so a hit reads nothing from the store; or with
// the content (links, no cache). Both are in the storage encoding.
func (s *Server) getCached(q *request) (svcmsg.Msg, error) {
	rf, role := q.readRef(), q.role()
	if err := q.check(); err != nil {
		return nil, err
	}
	s.cacheMu.Lock()
	s.cacheGets++
	s.cacheMu.Unlock()
	inline := func(data []byte, mtime int64) (svcmsg.Msg, error) {
		s.cacheMu.Lock()
		s.cacheInline++
		s.cacheMu.Unlock()
		return content(data, mtime), nil
	}
	file := func(path string, size, mtime int64) (m svcmsg.Msg, _ error) {
		m.Add("path", path)
		m.AddInt("bbs_bytes", size)
		m.AddInt("bbs_changed_at", mtime)
		return m, nil
	}
	if data, mtime, ok, err := s.readLink(rf, role); ok || err != nil {
		if err != nil {
			return nil, err
		}
		return inline(data, mtime)
	}
	if s.cfg.Files != nil {
		e, _, err := s.st.StatAs(rf.Root, rf.Path, rf.Index, rf.Name, role)
		if err == nil && e.Kind == storage.KindFile {
			if p, ok := s.cfg.Files.Lookup(fileKey(e.Blob, s.cfg.Codec)); ok {
				// Its size in the storage encoding.
				if fi, err := os.Stat(p); err == nil {
					return file(p, fi.Size(), e.Mtime)
				}
			}
		}
	}
	data, e, err := s.st.ReadFileAs(rf.Root, rf.Path, rf.Index, rf.Name, role)
	if err != nil {
		return nil, err
	}
	data = s.cfg.Codec.EncodeContent(data)
	if s.cfg.Files != nil {
		p, ok, err := s.cfg.Files.Put(fileKey(e.Blob, s.cfg.Codec), data)
		if err != nil {
			log.Printf("[gem.svc] file cache: %v", err)
		} else if ok {
			return file(p, int64(len(data)), e.Mtime)
		}
	}
	return inline(data, e.Mtime)
}
