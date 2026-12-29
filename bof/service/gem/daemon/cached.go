// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"crypto/sha256"
	"fmt"
	"log"
	"os"

	"bof/lib/filecache"
	"bof/service/gem/storage"
	"bof/lib/svcstats"
)

// fileCacheReport is what GET_CACHED and the file cache did, in the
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
	l := rep.Commands["LIST"]
	msg := fmt.Sprintf("%d LIST (%d us on average)", l.Count, l.Micros/max(l.Count, 1))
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
func fileKey(blob storage.BlobID, c storage.Codec) filecache.Key {
	tag := byte('b')
	if c.StorageUTF8 {
		tag = 'u'
	}
	return sha256.Sum256(append(blob[:], tag))
}

// getCached answers GET_CACHED: a file is found by the SHA-256 of its
// content, so a hit reads nothing from the store.
func (s *Server) getCached(q *request, rf storage.Ref, role storage.Role) error {
	s.cacheMu.Lock()
	s.cacheGets++
	s.cacheMu.Unlock()
	inline := func(data []byte, mtime int64) error {
		s.cacheMu.Lock()
		s.cacheInline++
		s.cacheMu.Unlock()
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
			if p, ok := s.cfg.Files.Lookup(fileKey(e.Blob, s.cfg.Codec)); ok {
				// Its size in the storage encoding.
				if fi, err := os.Stat(p); err == nil {
					q.ok("%d %d %s", fi.Size(), e.Mtime, p)
					return nil
				}
			}
		}
	}
	data, e, err := s.st.ReadFileAs(rf.Root, rf.Path, rf.Index, rf.Name, role)
	if err != nil {
		return err
	}
	data = s.cfg.Codec.EncodeContent(data)
	if s.cfg.Files != nil {
		p, ok, err := s.cfg.Files.Put(fileKey(e.Blob, s.cfg.Codec), data)
		if err != nil {
			log.Printf("[gem.svc] file cache: %v", err)
		} else if ok {
			q.ok("%d %d %s", len(data), e.Mtime, p)
			return nil
		}
	}
	return inline(data, e.Mtime)
}
