// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package store keeps the read marks in Pebble, under
// $BBSHOME/db/readmark.db/:
//
//	'm' userid 0x00 bid(u32 BE) -> a board (marks encoding)
//	'p' userid                  -> published, bytes, brc (u32 LE each): the
//	                               account's, the size of its boards, and
//	                               the time of the .brc3 merged last
//	'v'                         -> layout (u32 LE)
//
// userid is lower case. A board is a row of its own so that a save merges
// only the boards changed, and a load is one prefix scan. A person keeps
// at most MaxBytes: a save drops the boards read least lately beyond. The
// boards of the persons seen lately are kept in memory (personCache), as
// people come back often. Saves are synced every Options.SyncEvery, as
// brc.c never syncs. The WAL may be on a tmpfs (Options.WALDir) so that
// other writers to the disk do not stall commits; the memtable is then
// flushed every Options.FlushEvery, bounding what a machine crash loses. The read records of brc.c (.brc3) newer than those
// merged are merged as a person comes (Unread, Load), so people move
// between the two at any time.
package store

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/cockroachdb/pebble"
	"github.com/cockroachdb/pebble/bloom"
	"github.com/cockroachdb/pebble/vfs"

	"pttbbs/readmark/marks"
)

// Keep drops marks whose newest time is older than this: posts made a
// year before login count as read anyway (with a margin for long sessions).
const Keep = marks.Year + 35*24*3600

// MaxBytes is how much of the marks encoding a person keeps.
const MaxBytes = 256 << 10

// layout 2 has when ranges were read (layout 1 did not).
const layout = 2

var keyLayout = []byte{'v'}

var ErrBadUser = errors.New("bad userid")

// Dir is where the database is.
func Dir(bbsHome string) string {
	return filepath.Join(bbsHome, "db", "readmark.db")
}

type Store struct {
	opts    Options
	dir     string
	db      *pebble.DB
	fs      io.Closer
	locks   [256]sync.Mutex
	now     func() time.Time
	persons personCache
	dirty   atomic.Bool // written, not synced
	written atomic.Bool // written, not flushed
	stop    chan struct{}
	stopped chan struct{}
	// Unread and LoadBoard calls answered from the cache, and in all.
	UnreadHits, UnreadCalls atomic.Int64
	BoardHits, BoardCalls   atomic.Int64
}

// Options open a Store; zero values take the defaults.
type Options struct {
	CacheMB        int // Pebble's block cache (default 512)
	CacheUsers     int // persons whose boards are kept (default 100000)
	CachePersonsMB int // memory of the boards kept (default 1024)
	// SyncEvery is how often saves are synced (default 1s); below 0, each.
	SyncEvery time.Duration
	// WALDir keeps the WAL ("": with the database). The WALs of OldWALDirs
	// (and of the database, if WALDir is elsewhere) are moved there first.
	WALDir     string
	OldWALDirs []string
	// FlushEvery flushes the memtable if written (0: when full only).
	FlushEvery time.Duration
	// BRCFile is the .brc3 of userid (as registered) that brc.c reads, ""
	// if none; nil merges none.
	BRCFile func(userid string) string
	// OnBRCMerge, if not nil, is told each .brc3 merged as a person comes:
	// how long it took, its boards and bytes.
	OnBRCMerge func(d time.Duration, boards, bytes int)
}

// Open opens the database in dir with the default options.
func Open(dir string) (*Store, error) { return OpenWith(dir, Options{}) }

func OpenWith(dir string, opts Options) (*Store, error) {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}
	if opts.CacheMB <= 0 {
		opts.CacheMB = 512
	}
	if opts.CacheUsers <= 0 {
		opts.CacheUsers = 100000
	}
	if opts.CachePersonsMB <= 0 {
		opts.CachePersonsMB = 1024
	}
	if opts.SyncEvery == 0 {
		opts.SyncEvery = time.Second
	}
	cache := pebble.NewCache(int64(opts.CacheMB) << 20)
	defer cache.Unref()
	cmp := comparer()
	// What the slow requests wait for: stalls and disk ops of 500ms.
	fs, fsCloser := vfs.WithDiskHealthChecks(vfs.Default, 500*time.Millisecond,
		func(i vfs.DiskSlowInfo) { log.Printf("[readmark.svc] pebble: slow disk: %s", i) })
	openFiles := maxOpenFiles()
	log.Printf("[readmark.svc] pebble: up to %d open files", openFiles)
	po := &pebble.Options{
		Comparer:     cmp,
		Cache:        cache,
		FS:           fs,
		MemTableSize: 64 << 20,
		MaxOpenFiles: openFiles,
		Levels:       make([]pebble.LevelOptions, 7),
		EventListener: &pebble.EventListener{
			WriteStallBegin: func(i pebble.WriteStallBeginInfo) {
				log.Printf("[readmark.svc] pebble: write stall: %s", i)
			},
			WriteStallEnd: func() { log.Printf("[readmark.svc] pebble: write stall ends") },
		},
	}
	for i := range po.Levels {
		po.Levels[i].BlockSize = 32 << 10
		po.Levels[i].FilterPolicy = bloom.FilterPolicy(10)
	}
	if opts.WALDir != "" && opts.WALDir != dir {
		if err := os.MkdirAll(opts.WALDir, 0755); err != nil {
			fsCloser.Close()
			return nil, err
		}
		po.WALDir = opts.WALDir
	}
	if err := moveWALs(append([]string{dir}, opts.OldWALDirs...), cmpOr(opts.WALDir, dir)); err != nil {
		fsCloser.Close()
		return nil, err
	}
	db, err := pebble.Open(dir, po)
	if err != nil {
		fsCloser.Close()
		return nil, err
	}
	if err := checkLayout(db); err != nil {
		db.Close()
		fsCloser.Close()
		return nil, err
	}
	st := &Store{opts: opts, dir: dir, db: db, fs: fsCloser, now: time.Now,
		stop: make(chan struct{}), stopped: make(chan struct{})}
	st.persons.init(opts.CacheUsers, opts.CachePersonsMB<<20)
	go st.syncLoop()
	return st, nil
}

// maxOpenFiles keeps every table open (a table reopened reads its index
// and filter again), leaving room in RLIMIT_NOFILE for the connections.
func maxOpenFiles() int {
	const want, spare = 20000, 4096
	var rl syscall.Rlimit
	if syscall.Getrlimit(syscall.RLIMIT_NOFILE, &rl) != nil || rl.Cur <= 2*spare {
		return 1000 // Pebble's default
	}
	return int(min(want, rl.Cur-spare))
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// moveWALs moves the WALs (<n>.log) in dirs to dst, where Pebble replays
// them: the WAL dir was changed, or a tmpfs one is not where it was.
func moveWALs(dirs []string, dst string) error {
	for _, dir := range dirs {
		if dir == "" || filepath.Clean(dir) == filepath.Clean(dst) {
			continue
		}
		ents, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range ents {
			n := e.Name()
			if !e.Type().IsRegular() || !strings.HasSuffix(n, ".log") ||
				strings.Trim(strings.TrimSuffix(n, ".log"), "0123456789") != "" {
				continue
			}
			if err := moveFile(filepath.Join(dir, n), filepath.Join(dst, n)); err != nil {
				return fmt.Errorf("move WAL %s to %s: %w", n, dst, err)
			}
			log.Printf("[readmark.svc] moved WAL %s from %s to %s", n, dir, dst)
		}
	}
	return nil
}

// moveFile renames, else copies (to another file system) and removes.
func moveFile(src, dst string) error {
	if os.Rename(src, dst) == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Remove(src)
}

func (s *Store) syncLoop() {
	defer close(s.stopped)
	var syncs, flushes <-chan time.Time
	if s.opts.SyncEvery > 0 {
		t := time.NewTicker(s.opts.SyncEvery)
		defer t.Stop()
		syncs = t.C
	}
	if s.opts.FlushEvery > 0 {
		t := time.NewTicker(s.opts.FlushEvery)
		defer t.Stop()
		flushes = t.C
	}
	for {
		select {
		case <-s.stop:
			return
		case <-syncs:
			if s.dirty.Swap(false) {
				s.db.LogData(nil, pebble.Sync)
			}
		case <-flushes:
			if s.written.Swap(false) {
				if err := s.db.Flush(); err != nil {
					log.Printf("[readmark.svc] flush: %v", err)
				}
			}
		}
	}
}

// saveOpts is how a save is written: synced by syncLoop unless SyncEvery < 0.
func (s *Store) saveOpts() *pebble.WriteOptions {
	if s.opts.SyncEvery < 0 {
		return pebble.Sync
	}
	return pebble.NoSync
}

func (s *Store) commit(b *pebble.Batch, wo *pebble.WriteOptions) error {
	err := b.Commit(wo)
	if err == nil {
		s.written.Store(true)
		if wo == pebble.NoSync {
			s.dirty.Store(true)
		}
	}
	return err
}

// CacheStats are the persons and bytes kept in memory.
func (s *Store) CacheStats() (persons, bytes int) { return s.persons.stats() }

// Metrics are Pebble's metrics.
func (s *Store) Metrics() string { return s.db.Metrics().String() }

func checkLayout(db *pebble.DB) error {
	v, closer, err := db.Get(keyLayout)
	if err == nil {
		got := uint32(0)
		if len(v) == 4 {
			got = binary.LittleEndian.Uint32(v)
		}
		closer.Close()
		if got != layout {
			return fmt.Errorf("readmark: layout %d, not %d", got, layout)
		}
		return nil
	}
	if err != pebble.ErrNotFound {
		return err
	}
	it, err := db.NewIter(nil)
	if err != nil {
		return err
	}
	empty := !it.First()
	it.Close()
	if !empty {
		return fmt.Errorf("readmark: layout 1: move the database away and import again")
	}
	return db.Set(keyLayout, binary.LittleEndian.AppendUint32(nil, layout), pebble.Sync)
}

func (s *Store) Close() error {
	close(s.stop)
	<-s.stopped
	// Flushed, the WAL is not needed: its dir may change, or be lost.
	if s.opts.FlushEvery > 0 && s.written.Load() {
		if err := s.db.Flush(); err != nil {
			log.Printf("[readmark.svc] flush: %v", err)
		}
	}
	if s.dirty.Load() {
		s.db.LogData(nil, pebble.Sync)
	}
	err := s.db.Close()
	s.fs.Close()
	return err
}

// ValidUser tells whether id can be a userid (as is_validuserid()).
func ValidUser(id string) bool {
	if len(id) < 2 || len(id) > 12 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return c0alpha(id[0])
}

func c0alpha(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

func (s *Store) lock(id string) *sync.Mutex { return &s.locks[s.lockIndex(id)] }

func (s *Store) lockIndex(id string) uint32 {
	h := fnv.New32a()
	h.Write([]byte(id))
	return h.Sum32() % uint32(len(s.locks))
}

func boardPrefix(id string) []byte { return append([]byte{'m'}, append([]byte(id), 0)...) }

func boardKey(id string, bid uint32) []byte {
	return binary.BigEndian.AppendUint32(boardPrefix(id), bid)
}

func personKey(id string) []byte { return append([]byte{'p'}, id...) }

// person is the 'p' row: bytes is -1 if not known.
type person struct {
	published uint32
	bytes     int
	brc       uint32
}

func (p person) encode() []byte {
	v := binary.LittleEndian.AppendUint32(nil, p.published)
	v = binary.LittleEndian.AppendUint32(v, uint32(int32(p.bytes))) // -1: not known
	return binary.LittleEndian.AppendUint32(v, p.brc)
}

func decodePerson(v []byte) person {
	p := person{bytes: -1}
	if len(v) >= 4 {
		p.published = binary.LittleEndian.Uint32(v)
	}
	if len(v) >= 8 {
		p.bytes = int(int32(binary.LittleEndian.Uint32(v[4:])))
	}
	if len(v) >= 12 {
		p.brc = binary.LittleEndian.Uint32(v[8:])
	}
	return p
}

func prefixEnd(p []byte) []byte {
	end := append([]byte(nil), p...)
	end[len(end)-1]++
	return end
}

func (s *Store) expire() uint32 {
	now := s.now().Unix()
	if now <= Keep {
		return 0
	}
	return uint32(now - Keep)
}

// checkPerson drops the marks of another account of the same name (a
// different published) into b; published 0 is not known.
func (s *Store) checkPerson(b *pebble.Batch, id string, published uint32) (person, error) {
	v, closer, err := s.db.Get(personKey(id))
	if err == pebble.ErrNotFound {
		p := person{published: published, bytes: -1}
		if published != 0 {
			return p, b.Set(personKey(id), p.encode(), nil)
		}
		return p, nil
	}
	if err != nil {
		return person{}, err
	}
	p := decodePerson(v)
	closer.Close()
	switch {
	case published == 0 || p.published == published:
		return p, nil
	case p.published == 0: // imported: now known
		p.published = published
		return p, b.Set(personKey(id), p.encode(), nil)
	}
	pre := boardPrefix(id)
	if err := b.DeleteRange(pre, prefixEnd(pre), nil); err != nil {
		return p, err
	}
	p = person{published: published}
	return p, b.Set(personKey(id), p.encode(), nil)
}

func (s *Store) load(id string) (map[uint32]*marks.Board, error) {
	p := boardPrefix(id)
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: p, UpperBound: prefixEnd(p)})
	if err != nil {
		return nil, err
	}
	defer it.Close()
	out := map[uint32]*marks.Board{}
	for it.First(); it.Valid(); it.Next() {
		bs, err := marks.Decode(it.Value())
		if err != nil || len(bs) != 1 {
			continue
		}
		b := bs[0]
		out[b.BID] = &b
	}
	return out, it.Error()
}

// scanBoards is how many boards a save reads by a scan of the person.
const scanBoards = 32

// loadRaw returns the encoded boards of id by bid.
func (s *Store) loadRaw(id string) (map[uint32][]byte, error) {
	p := boardPrefix(id)
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: p, UpperBound: prefixEnd(p)})
	if err != nil {
		return nil, err
	}
	defer it.Close()
	out := map[uint32][]byte{}
	for it.First(); it.Valid(); it.Next() {
		k := it.Key()
		if len(k) != len(p)+4 {
			continue
		}
		out[binary.BigEndian.Uint32(k[len(p):])] = append([]byte(nil), it.Value()...)
	}
	return out, it.Error()
}

// begin locks userid (lower case, returned) and drops the marks of
// another account of that name.
func (s *Store) begin(id string, published uint32) (string, person, func(), error) {
	if !ValidUser(id) {
		return "", person{}, nil, ErrBadUser
	}
	id = strings.ToLower(id)
	mu := s.lock(id)
	mu.Lock()
	b := s.db.NewBatch()
	defer b.Close()
	p, err := s.checkPerson(b, id, published)
	if err == nil && !b.Empty() {
		// Not synced under the lock: syncLoop does (as for saves).
		err = s.commit(b, s.saveOpts())
		s.persons.drop(id)
	}
	if err != nil {
		mu.Unlock()
		return "", p, nil, err
	}
	return id, p, mu.Unlock, nil
}

// Load returns the marks of userid, dropping those expired, at most
// MaxBytes of them.
func (s *Store) Load(id string, published uint32) ([]marks.Board, error) {
	if err := s.syncBRC(id, published); err != nil {
		return nil, err
	}
	id, _, unlock, err := s.begin(id, published)
	if err != nil {
		return nil, err
	}
	defer unlock()
	return s.loadLocked(id)
}

func (s *Store) loadLocked(id string) ([]marks.Board, error) {
	all, err := s.load(id)
	if err != nil {
		return nil, err
	}
	exp := s.expire()
	gc := s.db.NewBatch()
	defer gc.Close()
	out := make([]marks.Board, 0, len(all))
	for bid, bd := range all {
		if bd.Newest() <= exp {
			gc.Delete(boardKey(id, bid), nil)
			continue
		}
		out = append(out, *bd)
	}
	if !gc.Empty() {
		s.commit(gc, pebble.NoSync)
	}
	return marks.Trim(out, MaxBytes), nil
}

// LoadBoard returns the marks of userid on a board, nil if none.
func (s *Store) LoadBoard(id string, published, bid uint32) (*marks.Board, error) {
	id, _, unlock, err := s.begin(id, published)
	if err != nil {
		return nil, err
	}
	defer unlock()
	s.BoardCalls.Add(1)
	if e := s.persons.get(id, published, uint32(s.now().Unix())); e != nil {
		s.BoardHits.Add(1)
		if b := e.boards[bid]; b != nil && b.Newest() > s.expire() {
			c := *b
			return &c, nil
		}
		return nil, nil
	}
	v, closer, err := s.db.Get(boardKey(id, bid))
	if err == pebble.ErrNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer closer.Close()
	bs, err := marks.Decode(v)
	if err != nil || len(bs) != 1 || bs[0].Newest() <= s.expire() {
		return nil, nil
	}
	return &bs[0], nil
}

// Save merges boards into the marks of userid.
func (s *Store) Save(id string, published uint32, boards []marks.Board) error {
	return s.save(id, published, boards, s.saveOpts(), 0)
}

// Import is Save without a sync, for bulk imports that call Sync at the end.
func (s *Store) Import(id string, published uint32, boards []marks.Board) error {
	return s.save(id, published, boards, pebble.NoSync, 0)
}

// ImportBRC3 merges read records of brc.c (as a .brc3), counted as the
// .brc3 of now so that the file is not merged again. Not synced: the
// .brc3 is the original, merged again if a crash loses this.
// It returns the boards merged.
func (s *Store) ImportBRC3(id string, published uint32, brc3 []byte) (int, error) {
	boards := marks.FromBRC3(brc3, s.expire())
	return len(boards), s.save(id, published, boards, pebble.NoSync, uint32(s.now().Unix()))
}

// syncBRC merges the .brc3 of userid if newer than the one merged last
// (not synced, as ImportBRC3).
func (s *Store) syncBRC(id string, published uint32) error {
	if s.opts.BRCFile == nil || !ValidUser(id) {
		return nil
	}
	path := s.opts.BRCFile(id)
	if path == "" {
		return nil
	}
	st, err := os.Stat(path)
	if err != nil {
		return nil
	}
	mtime := uint32(st.ModTime().Unix())
	v, closer, err := s.db.Get(personKey(strings.ToLower(id)))
	if err == nil {
		p := decodePerson(v)
		closer.Close()
		if mtime <= p.brc {
			return nil
		}
	} else if err != pebble.ErrNotFound {
		return err
	}
	start := time.Now()
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	boards := marks.FromBRC3(data, s.expire())
	err = s.save(id, published, boards, pebble.NoSync, mtime)
	if s.opts.OnBRCMerge != nil {
		s.opts.OnBRCMerge(time.Since(start), len(boards), len(data))
	}
	return err
}

// Sync makes the writes so far durable.
func (s *Store) Sync() error { return s.db.LogData(nil, pebble.Sync) }

// save merges boards; brc, if not 0, is the time of the .brc3 they are.
func (s *Store) save(id string, published uint32, boards []marks.Board, wo *pebble.WriteOptions, brc uint32) error {
	id, p, unlock, err := s.begin(id, published)
	if err != nil {
		return err
	}
	defer unlock()
	// The boards as saved, nil if dropped: for the cache, once committed.
	saved := make(map[uint32]*marks.Board, len(boards))
	ok := false
	defer func() {
		if !ok {
			s.persons.drop(id)
		} else if e := s.persons.get(id, published, uint32(s.now().Unix())); e != nil {
			for bid, bd := range saved {
				if bd == nil {
					delete(e.boards, bid)
				} else {
					e.boards[bid] = bd
				}
			}
			s.persons.changed(e)
		}
	}()
	p.brc = max(p.brc, brc)
	if p.bytes < 0 {
		if p.bytes, err = s.size(id); err != nil {
			return err
		}
	}
	// Many boards (a .brc3): one scan of the person beats a Get each.
	var kept map[uint32][]byte
	if len(boards) > scanBoards {
		if kept, err = s.loadRaw(id); err != nil {
			return err
		}
	}
	b := s.db.NewBatch()
	defer b.Close()
	exp := s.expire()
	for i := range boards {
		src := &boards[i]
		dst := &marks.Board{BID: src.BID}
		var old []byte
		if kept != nil {
			old = kept[src.BID]
		} else if v, closer, err := s.db.Get(boardKey(id, src.BID)); err == nil {
			old = append([]byte(nil), v...)
			closer.Close()
		} else if err != pebble.ErrNotFound {
			return err
		}
		if old != nil {
			p.bytes -= len(old)
			if bs, err := marks.Decode(old); err == nil && len(bs) == 1 {
				dst = &bs[0]
			}
		}
		marks.Merge(dst, src)
		if dst.HasExpired(exp) {
			dst.Normalize(exp, marks.MaxRanges)
		}
		if dst.Newest() <= exp {
			saved[src.BID] = nil
			if old != nil {
				b.Delete(boardKey(id, src.BID), nil)
			}
			continue
		}
		saved[src.BID] = dst
		enc := dst.Append(nil)
		p.bytes += len(enc)
		// Most boards of a .brc3 merged are as kept: rewriting them all
		// costs a write amplification (and CPU) of compactions.
		if old != nil && bytes.Equal(old, enc) {
			continue
		}
		if err := b.Set(boardKey(id, src.BID), enc, nil); err != nil {
			return err
		}
	}
	if p.bytes > MaxBytes {
		if err := s.commit(b, wo); err != nil {
			return err
		}
		return s.trim(id, p, wo) // and drop from the cache
	}
	b.Set(personKey(id), p.encode(), nil)
	if err := s.commit(b, wo); err != nil {
		return err
	}
	ok = true
	return nil
}

// size is the bytes of the boards of id.
func (s *Store) size(id string) (int, error) {
	pre := boardPrefix(id)
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: pre, UpperBound: prefixEnd(pre)})
	if err != nil {
		return 0, err
	}
	defer it.Close()
	n := 0
	for it.First(); it.Valid(); it.Next() {
		n += len(it.Value())
	}
	return n, it.Error()
}

// trim drops the boards of id read least lately beyond MaxBytes.
func (s *Store) trim(id string, p person, wo *pebble.WriteOptions) error {
	all, err := s.load(id)
	if err != nil {
		return err
	}
	bs := make([]marks.Board, 0, len(all))
	for _, bd := range all {
		bs = append(bs, *bd)
	}
	kept := marks.Trim(bs, MaxBytes)
	b := s.db.NewBatch()
	defer b.Close()
	for _, bd := range bs[len(kept):] {
		b.Delete(boardKey(id, bd.BID), nil)
	}
	p.bytes = 0
	for _, bd := range kept {
		p.bytes += bd.Size()
	}
	b.Set(personKey(id), p.encode(), nil)
	return s.commit(b, wo)
}

// Delete drops all the marks of userid.
func (s *Store) Delete(id string) error {
	if !ValidUser(id) {
		return ErrBadUser
	}
	id = strings.ToLower(id)
	mu := s.lock(id)
	mu.Lock()
	defer mu.Unlock()
	defer s.persons.drop(id)
	b := s.db.NewBatch()
	defer b.Close()
	p := boardPrefix(id)
	b.DeleteRange(p, prefixEnd(p), nil)
	b.Delete(personKey(id), nil)
	return s.commit(b, pebble.Sync)
}

// Rename moves the marks of userid from to to (an account renamed; its
// published stays), replacing whatever to had.
func (s *Store) Rename(from, to string) error {
	if !ValidUser(from) || !ValidUser(to) {
		return ErrBadUser
	}
	from, to = strings.ToLower(from), strings.ToLower(to)
	if from == to {
		return nil
	}
	// In the order of the locks, so that two renames never wait on each other.
	i, j := s.lockIndex(from), s.lockIndex(to)
	if j < i {
		i, j = j, i
	}
	s.locks[i].Lock()
	defer s.locks[i].Unlock()
	if j != i {
		s.locks[j].Lock()
		defer s.locks[j].Unlock()
	}
	defer s.persons.drop(from)
	defer s.persons.drop(to)

	b := s.db.NewBatch()
	defer b.Close()
	src, dst := boardPrefix(from), boardPrefix(to)
	b.DeleteRange(dst, prefixEnd(dst), nil)
	b.Delete(personKey(to), nil)
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: src, UpperBound: prefixEnd(src)})
	if err != nil {
		return err
	}
	for it.First(); it.Valid(); it.Next() {
		k := append(append([]byte(nil), dst...), it.Key()[len(src):]...)
		b.Set(k, it.Value(), nil)
	}
	if err := it.Close(); err != nil {
		return err
	}
	v, closer, err := s.db.Get(personKey(from))
	switch {
	case err == nil:
		b.Set(personKey(to), v, nil)
		closer.Close()
	case !errors.Is(err, pebble.ErrNotFound):
		return err
	}
	b.DeleteRange(src, prefixEnd(src), nil)
	b.Delete(personKey(from), nil)
	return s.commit(b, pebble.Sync)
}

// Unread tells which boards have their last post unread for userid: bit
// (bid - 1) of the result is set if so; last[i] is the time of the last
// post of board i + 1 at t0. Posts made since t0 are the caller's (none
// of them was read before t0). The result is kept until userid saves, and
// the boards after (personCache).
// Deviation: Lemmy has no unread per community; the BBS lists them.
func (s *Store) Unread(id string, published uint32, last []uint32, t0 uint32) (uint32, int, []byte, error) {
	s.UnreadCalls.Add(1)
	if !ValidUser(id) {
		return 0, 0, nil, ErrBadUser
	}
	if err := s.syncBRC(id, published); err != nil {
		return 0, 0, nil, err
	}
	if t, n, bits, ok := s.persons.unread(strings.ToLower(id), published, t0); ok {
		s.UnreadHits.Add(1)
		return t, n, bits, nil
	}
	id, _, unlock, err := s.begin(id, published)
	if err != nil {
		return 0, 0, nil, err
	}
	defer unlock()
	e := s.persons.get(id, published, t0)
	if e != nil {
		s.UnreadHits.Add(1)
	} else {
		boards, err := s.loadLocked(id)
		if err != nil {
			return 0, 0, nil, err
		}
		e = &personEntry{id: id, published: published, loaded: t0,
			boards: make(map[uint32]*marks.Board, len(boards))}
		for i := range boards {
			e.boards[boards[i].BID] = &boards[i]
		}
		s.persons.put(e)
	}
	expire := uint32(0)
	if t0 > marks.Year {
		expire = t0 - marks.Year
	}
	bits := make([]byte, (len(last)+7)/8)
	for i, t := range last {
		if t == 0 || t <= expire {
			continue
		}
		if b := e.boards[uint32(i+1)]; b == nil || !b.Covered(t) {
			bits[i/8] |= 1 << (i % 8)
		}
	}
	s.persons.setUnread(e, t0, len(last), bits)
	return t0, len(last), bits, nil
}
