// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cockroachdb/pebble"
	"golang.org/x/sys/unix"

	"bof/lib/pebblecache"
	"bof/lib/recenc"
)

// Error is an error a client may act on; Code follows Lemmy's error names
// (couldnt_find_community), with bbs_ for what Lemmy does not have.
type Error struct {
	Code   string
	Detail string
}

func (e *Error) Error() string {
	if e.Detail == "" {
		return e.Code
	}
	return e.Code + " " + e.Detail
}

// Is matches errors by code, so errors.Is(err, ErrNotFound) works whatever
// the detail.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t.Code == e.Code
}

func errorf(base *Error, format string, args ...any) error {
	return &Error{Code: base.Code, Detail: fmt.Sprintf(format, args...)}
}

var (
	// A board without a gem area is not a missing community: these are
	// BBS errors (bbs_), not Lemmy's couldnt_find_community.
	ErrNoRoot        = &Error{Code: "bbs_couldnt_find_gem_area"}
	ErrRootExists    = &Error{Code: "bbs_gem_area_already_exists"}
	ErrNotFound      = &Error{Code: "bbs_couldnt_find_gem"}
	ErrNotDir        = &Error{Code: "bbs_gem_not_a_dir"}
	ErrNotFile       = &Error{Code: "bbs_gem_not_a_file"}
	ErrExists        = &Error{Code: "bbs_gem_already_exists"}
	ErrInvalidName   = &Error{Code: "bbs_gem_invalid_name"}
	ErrMoveIntoSelf  = &Error{Code: "bbs_gem_move_into_itself"}
	ErrQuota         = &Error{Code: "bbs_gem_quota_exceeded"}
	ErrInvalidPos    = &Error{Code: "bbs_gem_invalid_position"}
	ErrCorruptRecord = &Error{Code: "bbs_gem_corrupt"}
	// Text a client sent that is not of the encoding of the BBS.
	ErrEncoding = &Error{Code: "bbs_invalid_encoding"}
)

// Keys. Big-endian IDs keep listings in creation order.
const (
	pMeta  = 'M' // "Mnext": next listing ID
	pRoot  = 'R' // R + lower(root): uvarint root listing ID + root name
	pList  = 'L' // L + id: encoded listing
	pRef   = 'N' // N + id: uvarint references to the listing
	pBlob  = 'B' // B + sha256: uvarint references, size, serial
	pChunk = 'C' // C + be64 serial + be32 index: content (contents DB)
	pFree  = 'Q' // Q + id: listing with no reference left, to free
)

// ChunkSize is how much content one key holds.
const ChunkSize = 256 << 10

var (
	keyNextID   = []byte{pMeta, 'n', 'e', 'x', 't'}
	keyNextBlob = []byte{pMeta, 'b', 'l', 'o', 'b'}
	keyVersion  = []byte{pMeta, 'v', 'e', 'r', 's', 'i', 'o', 'n'}
	// Layout 3 only: "big5" or "utf8", the text kept (see Upgrade).
	keyEncoding = []byte{pMeta, 'e', 'n', 'c', 'o', 'd', 'i', 'n', 'g'}
	// While Upgrade runs: the database is not of either layout.
	keyUpgrading = []byte{pMeta, 'u', 'p', 'g', 'r', 'a', 'd', 'i', 'n', 'g'}
)

// schemaVersion is the layout of the keys. 2: contents keyed by a serial,
// so imports write them in order and Pebble does not keep re-merging them.
//
// 3: contents in their own Pebble (contents.pebble), so their in-order
// tables never overlap the index keys and move down whole.
//
// 4: text in UTF-8 whatever the site stores, and entries as the fields of
// fileheader_t (Meta) rather than its bytes (listingVersion 4).
const schemaVersion = 4

// oldSchemaVersion is the layout Upgrade converts from.
const oldSchemaVersion = 3

func idKey(p byte, id ListingID) []byte {
	k := make([]byte, 9)
	k[0] = p
	binary.BigEndian.PutUint64(k[1:], uint64(id))
	return k
}

func rootKey(root string) []byte {
	return append([]byte{pRoot}, strings.ToLower(root)...)
}

// Roots: the gem area of a board, of a person (their mail folder), or of
// the whole site.
const (
	RootSite        = "site"
	RootBoardPrefix = "board:"
	RootUserPrefix  = "user:"
)

// BoardRoot is the root of the gem area of board.
func BoardRoot(board string) string { return RootBoardPrefix + board }

// UserRoot is the root of the mail folder of userid.
func UserRoot(userid string) string { return RootUserPrefix + userid }

// SplitRoot returns the kind ("site", "board", "user") and the name of a
// root; ok is false when root is not one.
func SplitRoot(root string) (kind, name string, ok bool) {
	if root == RootSite {
		return RootSite, "", true
	}
	if n, found := strings.CutPrefix(root, RootBoardPrefix); found && ValidName(n) {
		return "board", n, true
	}
	if n, found := strings.CutPrefix(root, RootUserPrefix); found && ValidName(n) {
		return "user", n, true
	}
	return "", "", false
}

// ValidRoot tells whether root names a gem area.
func ValidRoot(root string) bool {
	_, _, ok := SplitRoot(root)
	return ok
}

// NormalizeRoot takes a bare board name as the root of its gem area.
func NormalizeRoot(s string) string {
	if s == RootSite || strings.Contains(s, ":") {
		return s
	}
	return BoardRoot(s)
}

func blobKey(h BlobID) []byte { return append([]byte{pBlob}, h[:]...) }

func chunkKey(serial uint64, i uint32) []byte {
	k := make([]byte, 1+8+4)
	k[0] = pChunk
	binary.BigEndian.PutUint64(k[1:], serial)
	binary.BigEndian.PutUint32(k[9:], i)
	return k
}

func chunkPrefix(serial uint64) []byte {
	k := make([]byte, 1+8)
	k[0] = pChunk
	binary.BigEndian.PutUint64(k[1:], serial)
	return k
}

// blobMeta is the value of B + hash.
type blobMeta struct {
	refs, size, serial uint64
}

func decodeBlobMeta(v []byte) (blobMeta, error) {
	d := recenc.New(v)
	m := blobMeta{refs: d.Uvarint(), size: d.Uvarint(), serial: d.Uvarint()}
	return m, corrupt(d)
}

func (m blobMeta) encode() []byte {
	v := binary.AppendUvarint(nil, m.refs)
	v = binary.AppendUvarint(v, m.size)
	return binary.AppendUvarint(v, m.serial)
}

// prefixEnd is the first key after all keys starting with p.
func prefixEnd(p []byte) []byte {
	end := append([]byte(nil), p...)
	for i := len(end) - 1; i >= 0; i-- {
		end[i]++
		if end[i] != 0 {
			return end[:i+1]
		}
	}
	return nil
}

// Options open a Store.
type Options struct {
	// Dir holds the Pebble database (e.g. $BBSHOME/db/gem.db/gem.pebble).
	Dir string
	// CacheMB is the size of Pebble's block cache (default 128).
	CacheMB int
	// Limits gives the quotas of a board; nil for no quota.
	Limits func(board string) Limits
	// NoSync commits changes without syncing the WAL (tests).
	NoSync bool
	// NoReaper does not free listings in the background; FreeAll does.
	NoReaper bool
	// MaxOpenFiles of each database (default: from RLIMIT_NOFILE, see
	// maxOpenFiles).
	MaxOpenFiles int
	// ContentsDir overrides ContentsDir(Dir), e.g. for a backup.
	ContentsDir string
	// ReadOnly opens the databases read only (backups); nothing may be
	// changed, and NoReaper is implied.
	ReadOnly bool
	// Upgrade opens a database of layout oldSchemaVersion, or one whose
	// upgrade stopped, for Upgrade only.
	Upgrade bool
}

// quietLogger drops Pebble's informational messages.
type quietLogger struct{}

func (quietLogger) Infof(string, ...interface{}) {}
func (quietLogger) Fatalf(format string, args ...interface{}) {
	pebble.DefaultLogger.Fatalf(format, args...)
}

// OpenBackup opens a backup made by Checkpoint (dir/index, dir/contents)
// read only, e.g. to Verify it.
func OpenBackup(dir string) (*Store, error) {
	o := Options{Dir: filepath.Join(dir, "index"), ContentsDir: filepath.Join(dir, "contents"),
		ReadOnly: true, CacheMB: 64}
	// Or a data directory gem.svc does not have open (gem.ctl upgrade -to).
	if fi, err := os.Stat(filepath.Join(dir, "gem.pebble")); err == nil && fi.IsDir() {
		o.Dir, o.ContentsDir = filepath.Join(dir, "gem.pebble"), ""
	}
	return Open(o)
}

// maxOpenFiles is a quarter of RLIMIT_NOFILE, from 1000 to 16384, per
// database: Pebble's default 1000 reopened tables on most reads on ptt2.
func maxOpenFiles() int {
	var rlim unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NOFILE, &rlim); err != nil {
		return 1000
	}
	return int(min(max(rlim.Cur/4, 1000), 16384))
}

// Store is the database of the gem areas: the index in Dir and the contents
// in contents.pebble. Contents are written before what refers to them and
// removed after, so a crash leaves at worst unreachable contents.
type Store struct {
	db   *pebble.DB // the index
	data *pebble.DB // the contents
	opts Options
	wmu  sync.Mutex // one writer at a time
	// dropMu: contents are removed (after the index stops referring to
	// them) under its read lock, a Checkpoint takes it: else a backup
	// could have an index from before a removal and contents from after.
	dropMu sync.RWMutex
	// dirtyLog, while DedupeDirs runs: the listings Txs have written (under
	// wmu).
	dirtyLog map[ListingID]bool
	nextID   atomic.Uint64
	nextBlob atomic.Uint64

	// Contents committed without sync, to sync before a synced index
	// commit (which may refer to them).
	dataDirty atomic.Bool

	reapWake chan struct{}
	reapStop chan struct{}
	reapDone chan struct{}
	closed   atomic.Bool

	// What each database is compacting, for Close to tell.
	dbCompacting, dataCompacting compacting

	lockMu sync.RWMutex
	locks  map[string]RootLock // lower(root): see lock.go

	// Upgrade: the layout found, and the encoding of layout 3.
	oldLayout   uint64
	oldEncoding string

	done []func() // after Close: copies of directories in use (openPebble)
}

const memTableSize = 64 << 20

// Open opens (creating if needed) the database in opts.Dir.
func Open(opts Options) (*Store, error) {
	if opts.Dir == "" {
		return nil, errors.New("storage: no directory")
	}
	if err := os.MkdirAll(filepath.Dir(opts.Dir), 0755); err != nil {
		return nil, err
	}
	if opts.CacheMB <= 0 {
		opts.CacheMB = 128
	}
	if opts.ContentsDir == "" {
		opts.ContentsDir = ContentsDir(opts.Dir)
	}
	if opts.ReadOnly {
		opts.NoReaper = true
	}
	cache := pebblecache.New(int64(opts.CacheMB)<<20, memTableSize) // shared by both
	defer cache.Unref()
	// Keys are whole (no prefix of versions): Split says so, which seeks by
	// prefix (and the bloom filters behind them, see Tx.lookupBlob) need.
	cmp := *pebble.DefaultComparer
	cmp.Split = func(k []byte) int { return len(k) }
	po := &pebble.Options{
		Comparer:                    &cmp,
		Cache:                       cache,
		MemTableSize:                memTableSize,
		MemTableStopWritesThreshold: 4,
		// zstd on every level: imports write in key order and Pebble moves
		// those tables down without rewriting them, so the flush decides.
		Levels: make([]pebble.LevelOptions, 7),
	}
	for i := range po.Levels {
		l := &po.Levels[i]
		l.BlockSize = 32 << 10
		l.FilterPolicy = bloomFilter
		l.Compression = pebble.ZstdCompression
	}
	if opts.MaxOpenFiles <= 0 {
		opts.MaxOpenFiles = maxOpenFiles()
	}
	po.MaxOpenFiles = opts.MaxOpenFiles
	po.ReadOnly = opts.ReadOnly
	if opts.ReadOnly {
		// Opening a backup replays its WAL: nothing to tell the operator.
		po.Logger = quietLogger{}
	}
	compactions := min(8, max(2, runtime.NumCPU()/2))
	po.MaxConcurrentCompactions = func() int { return compactions }
	po.L0CompactionThreshold = 4
	po.L0StopWritesThreshold = 64
	po.LBaseMaxBytes = 512 << 20
	s := &Store{
		opts:     opts,
		reapWake: make(chan struct{}, 1),
		reapStop: make(chan struct{}),
		reapDone: make(chan struct{}),
	}
	po.EventListener = s.dbCompacting.listener()
	db, dbDone, err := openPebble(opts.Dir, po)
	if err != nil {
		return nil, err
	}
	s.done = append(s.done, dbDone)
	// The contents are read by iterating their chunks (no Get): no bloom
	// filters.
	dpo := *po
	dpo.Levels = make([]pebble.LevelOptions, len(po.Levels))
	copy(dpo.Levels, po.Levels)
	// Their tables, written in order, overlap no other: L0 stays at one
	// or two sublevels, and Pebble would leave them there until 500
	// tables. Bigger tables, moved down after 64.
	for i := range dpo.Levels {
		dpo.Levels[i].FilterPolicy = nil
		dpo.Levels[i].TargetFileSize = 64 << 20
	}
	dpo.L0CompactionFileThreshold = 64
	dpo.EventListener = s.dataCompacting.listener()
	data, dataDone, err := openPebble(opts.ContentsDir, &dpo)
	if err != nil {
		db.Close()
		dbDone()
		return nil, err
	}
	s.done = append(s.done, dataDone)
	s.db, s.data = db, data
	fail := func(err error) (*Store, error) {
		db.Close()
		data.Close()
		for _, f := range s.done {
			f()
		}
		return nil, err
	}
	next := uint64(1)
	if v, closer, err := db.Get(keyNextID); err == nil {
		if n, k := binary.Uvarint(v); k > 0 && n > next {
			next = n
		}
		closer.Close()
	} else if !errors.Is(err, pebble.ErrNotFound) {
		return fail(err)
	}
	s.nextID.Store(next)
	if err := s.loadMeta(); err != nil {
		return fail(err)
	}
	if err := s.loadLocks(); err != nil {
		return fail(err)
	}
	if opts.NoReaper {
		close(s.reapDone)
	} else {
		go s.reaper()
		s.wakeReaper()
	}
	return s, nil
}

// loadMeta reads the next content serial and checks the layout of the
// keys: a database of another layout is refused (import it again).
func (s *Store) loadMeta() error {
	n, err := readUvarint(s.db, keyNextBlob)
	if err != nil {
		return err
	}
	last, err := lastChunkSerial(s.data)
	if err != nil {
		return err
	}
	s.nextBlob.Store(max(n, last+1, 1))
	v, err := readUvarint(s.db, keyVersion)
	if err != nil {
		return err
	}
	upgrading, err := s.has(keyUpgrading)
	if err != nil {
		return err
	}
	if s.opts.Upgrade && (v == oldSchemaVersion || upgrading) {
		s.oldLayout = v
		enc, err := getCopy(s.db, keyEncoding)
		switch {
		case err == nil:
			s.oldEncoding = string(enc)
		case errors.Is(err, pebble.ErrNotFound):
			s.oldEncoding = "big5" // kept since de78e4f09; Big5 before
		default:
			return err
		}
		return nil
	}
	if upgrading {
		return fmt.Errorf("storage: an upgrade to layout %d did not finish: run gem.ctl upgrade again", schemaVersion)
	}
	if v == schemaVersion {
		return nil
	}
	if v == oldSchemaVersion {
		return fmt.Errorf("storage: layout %d, not %d: stop gem.svc and run gem.ctl upgrade (UPDATING.md)", v, schemaVersion)
	}
	if v != 0 {
		return fmt.Errorf("storage: layout %d, not %d: import the gem areas again into a new database", v, schemaVersion)
	}
	// No version: a new database, or one of before versions (refused).
	// An index with chunks in it (layout 2) or anything at all.
	it, err := s.db.NewIter(nil)
	if err != nil {
		return err
	}
	used := it.First()
	if err := it.Close(); err != nil {
		return err
	}
	if used {
		return fmt.Errorf("storage: a database of an older layout: import the gem areas again into a new database")
	}
	if s.opts.ReadOnly {
		return nil
	}
	return s.db.Set(keyVersion, binary.AppendUvarint(nil, schemaVersion), pebble.Sync)
}

// Close stops the reaper and closes the database, logging what it waits
// for when slow.
func (s *Store) Close() error {
	if s.closed.Swap(true) {
		return nil
	}
	start := time.Now()
	var err error
	keep := func(e error) {
		if err == nil {
			err = e
		}
	}
	closing("waiting for the reaper", func() {
		close(s.reapStop)
		<-s.reapDone
	})
	closing("waiting for the writer", s.wmu.Lock)
	defer s.wmu.Unlock()
	// Sync the WALs rather than flush the memtables: a flush adds an L0
	// table, which may start a compaction that Close cannot cancel. The
	// next Open replays the WALs. Contents first, as the index refers to them.
	if !s.opts.ReadOnly {
		closing("syncing the contents", func() { keep(s.data.LogData(nil, pebble.Sync)) })
		closing("syncing the index", func() { keep(s.db.LogData(nil, pebble.Sync)) })
	}
	// Pebble waits for the compactions running.
	for _, d := range []struct {
		name string
		db   *pebble.DB
		c    *compacting
	}{{"contents", s.data, &s.dataCompacting}, {"index", s.db, &s.dbCompacting}} {
		what := func() string { return fmt.Sprintf("closing the %s (%s)", d.name, d.c) }
		closingf(what, func() { keep(d.db.Close()) })
	}
	if d := time.Since(start); d > time.Second {
		log.Printf("[gem.svc] closed the database in %v", d.Round(time.Millisecond))
	}
	for _, f := range s.done {
		f()
	}
	return err
}

// closing runs f, logging every 5 seconds while it runs, and how long it
// took if over a second.
func closing(what string, f func()) {
	closingf(func() string { return what }, f)
}

// closingf is closing with what asked anew each time it is logged.
func closingf(what func() string, f func()) {
	start := time.Now()
	msg := what()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-done:
			if d := time.Since(start); d > time.Second {
				log.Printf("[gem.svc] closing: %s took %v", msg, d.Round(time.Millisecond))
			}
			return
		case <-t.C:
			log.Printf("[gem.svc] closing: still %s after %v", what(), time.Since(start).Round(time.Second))
		}
	}
}

// compacting counts the compactions a database runs and the bytes they
// read, from Pebble's events (Metrics may not be called while it closes).
type compacting struct {
	n, bytes atomic.Int64
}

func (c *compacting) listener() *pebble.EventListener {
	size := func(info pebble.CompactionInfo) (n int64) {
		for _, l := range info.Input {
			for _, t := range l.Tables {
				n += int64(t.Size)
			}
		}
		return n
	}
	return &pebble.EventListener{
		CompactionBegin: func(info pebble.CompactionInfo) {
			c.n.Add(1)
			c.bytes.Add(size(info))
		},
		CompactionEnd: func(info pebble.CompactionInfo) {
			c.n.Add(-1)
			c.bytes.Add(-size(info))
		},
	}
}

func (c *compacting) String() string {
	return fmt.Sprintf("%d compactions of %d MB", c.n.Load(), c.bytes.Load()>>20)
}

// ContentsDir is where the contents are kept, next to the index in dir.
func ContentsDir(dir string) string {
	return filepath.Join(filepath.Dir(dir), "contents.pebble")
}

// Metrics are Pebble's metrics of the index and of the contents.
func (s *Store) Metrics() string {
	return "index:\n" + s.db.Metrics().String() + "\ncontents:\n" + s.data.Metrics().String()
}

// Compact compacts the index, the contents or both ("index", "contents",
// "" for both), e.g. to give back at once the space of what was removed;
// it rewrites them, which takes long for the contents.
func (s *Store) Compact(which string) error {
	start, end := []byte{0}, []byte{0xff, 0xff}
	if which == "" || which == "index" {
		if err := s.db.Compact(start, end, true); err != nil {
			return err
		}
	}
	if which == "" || which == "contents" {
		return s.data.Compact(start, end, true)
	}
	return nil
}

// Checkpoint writes a backup (Pebble checkpoints) into dest/index and
// dest/contents, the contents after the index so that all it refers to is
// there.
func (s *Store) Checkpoint(dest string) error {
	if err := os.MkdirAll(dest, 0755); err != nil {
		return err
	}
	s.dropMu.Lock()
	defer s.dropMu.Unlock()
	if err := s.db.Checkpoint(filepath.Join(dest, "index"), pebble.WithFlushedWAL()); err != nil {
		return err
	}
	return s.data.Checkpoint(filepath.Join(dest, "contents"), pebble.WithFlushedWAL())
}

// dropContents removes the chunks of the contents serials, which nothing
// refers to any more.
func (s *Store) dropContents(serials []uint64, wo *pebble.WriteOptions) error {
	if len(serials) == 0 {
		return nil
	}
	s.dropMu.RLock()
	defer s.dropMu.RUnlock()
	b := s.data.NewBatch()
	defer b.Close()
	// Point deletions: a range deletion per content makes every iterator
	// and read of the memtable go over all of them (quadratic).
	it, err := s.data.NewIter(&pebble.IterOptions{LowerBound: []byte{pChunk}, UpperBound: []byte{pChunk + 1}})
	if err != nil {
		return err
	}
	defer it.Close()
	for _, serial := range serials {
		p := chunkPrefix(serial)
		for it.SeekGE(p); it.Valid() && bytes.HasPrefix(it.Key(), p); it.Next() {
			if err := b.Delete(it.Key(), nil); err != nil {
				return err
			}
		}
		if err := it.Error(); err != nil {
			return err
		}
	}
	return b.Commit(wo)
}

// syncContents syncs the WAL of the contents if anything was committed to it
// without sync.
func (s *Store) syncContents() error {
	if !s.dataDirty.Swap(false) {
		return nil
	}
	if err := s.data.LogData(nil, pebble.Sync); err != nil {
		s.dataDirty.Store(true)
		return err
	}
	return nil
}

func (s *Store) writeOpts() *pebble.WriteOptions {
	if s.opts.NoSync {
		return pebble.NoSync
	}
	return pebble.Sync
}

func (s *Store) limits(board string) Limits {
	if s.opts.Limits == nil {
		return Limits{}
	}
	return s.opts.Limits(board)
}

// reader is a consistent view for reads: a snapshot, or the database.
type reader interface {
	Get(key []byte) ([]byte, io.Closer, error)
	NewIter(o *pebble.IterOptions) (*pebble.Iterator, error)
}

func getCopy(r reader, key []byte) ([]byte, error) {
	v, closer, err := r.Get(key)
	if err != nil {
		return nil, err
	}
	defer closer.Close()
	return append([]byte(nil), v...), nil
}

// has tells whether the index has key.
func (s *Store) has(key []byte) (bool, error) {
	_, closer, err := s.db.Get(key)
	if errors.Is(err, pebble.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	closer.Close()
	return true, nil
}

func readRoot(r reader, board string) (ListingID, string, error) {
	v, err := getCopy(r, rootKey(board))
	if errors.Is(err, pebble.ErrNotFound) {
		return 0, "", errorf(ErrNoRoot, "%s", board)
	}
	if err != nil {
		return 0, "", err
	}
	id, n := binary.Uvarint(v)
	if n <= 0 {
		return 0, "", errorf(ErrCorruptRecord, "root of %s", board)
	}
	return ListingID(id), string(v[n:]), nil
}

func readListing(r reader, id ListingID) (*Listing, error) {
	v, closer, err := r.Get(idKey(pList, id))
	if errors.Is(err, pebble.ErrNotFound) {
		return nil, errorf(ErrCorruptRecord, "listing %d is gone", id)
	}
	if err != nil {
		return nil, err
	}
	defer closer.Close()
	l, err := decodeListing(v)
	if err != nil {
		return nil, errorf(ErrCorruptRecord, "listing %d: %v", id, err)
	}
	return l, nil
}

func readUvarint(r reader, key []byte) (uint64, error) {
	v, closer, err := r.Get(key)
	if errors.Is(err, pebble.ErrNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer closer.Close()
	n, k := binary.Uvarint(v)
	if k <= 0 {
		return 0, errorf(ErrCorruptRecord, "counter %x", key)
	}
	return n, nil
}

// SplitPath splits "a/b/c" into its names; "", "." and "/" are the root.
func SplitPath(p string) ([]string, error) {
	p = strings.Trim(p, "/")
	if p == "" || p == "." {
		return nil, nil
	}
	names := strings.Split(p, "/")
	for _, n := range names {
		if !ValidName(n) {
			return nil, errorf(ErrInvalidName, "%q", n)
		}
	}
	return names, nil
}

// walk follows path from the root listing of board.
func walk(r reader, board string, path []string) (*Listing, error) {
	return walkAs(r, board, path, RoleAll)
}

// walkAs is walk as role sees the area: the listing returned is filtered.
func walkAs(r reader, board string, path []string, role Role) (*Listing, error) {
	if !role.canRead(board) {
		return nil, errorf(ErrNoRoot, "%s", board)
	}
	id, _, err := readRoot(r, board)
	if err != nil {
		return nil, err
	}
	l, err := readListing(r, id)
	if err != nil {
		return nil, err
	}
	l = role.filter(l)
	for i, name := range path {
		j := l.Find(-1, name)
		if j < 0 {
			return nil, errorf(ErrNotFound, "%s/%s", board, strings.Join(path[:i+1], "/"))
		}
		e := &l.Entries[j]
		if e.Kind != KindDir {
			return nil, errorf(ErrNotDir, "%s/%s", board, strings.Join(path[:i+1], "/"))
		}
		if l, err = readListing(r, e.Child); err != nil {
			return nil, err
		}
		l = role.filter(l)
	}
	return l, nil
}

// List returns the listing of the directory path of board's gem area.
func (s *Store) List(board string, path []string) (*Listing, error) {
	return s.ListAs(board, path, RoleAll)
}

// ListAs is List as role sees it.
func (s *Store) ListAs(board string, path []string, role Role) (*Listing, error) {
	snap := s.db.NewSnapshot()
	defer snap.Close()
	return walkAs(snap, board, path, role)
}

// View reads the store as it was when it was made (a Pebble snapshot), e.g.
// to walk a whole tree consistently, reading each directory once.
type View struct {
	snap *pebble.Snapshot
}

// View makes a View; Close it when done.
func (s *Store) View() *View { return &View{snap: s.db.NewSnapshot()} }

// Close releases the View.
func (v *View) Close() { v.snap.Close() }

// List returns the listing of the directory path of root.
func (v *View) List(root string, path []string) (*Listing, error) {
	return walk(v.snap, root, path)
}

// Dir returns the listing of the directory e (an entry of a listing of v).
func (v *View) Dir(e *Entry) (*Listing, error) {
	if e.Kind != KindDir {
		return nil, errorf(ErrNotDir, "%s is a %s", e.Name(), e.Kind)
	}
	return readListing(v.snap, e.Child)
}

// Stat returns the entry name (hint: its index last seen) in directory path.
func (s *Store) Stat(board string, path []string, hint int, name string) (Entry, int, error) {
	return s.StatAs(board, path, hint, name, RoleAll)
}

// StatAs is Stat as role sees it.
func (s *Store) StatAs(board string, path []string, hint int, name string, role Role) (Entry, int, error) {
	l, err := s.ListAs(board, path, role)
	if err != nil {
		return Entry{}, -1, err
	}
	i := l.Find(hint, name)
	if i < 0 {
		return Entry{}, -1, errorf(ErrNotFound, "%s/%s", board, strings.Join(append(path, name), "/"))
	}
	return l.Entries[i], i, nil
}

// RootTotals returns the totals of board's whole gem area.
func (s *Store) RootTotals(board string) (Totals, error) {
	id, _, err := readRoot(s.db, board)
	if err != nil {
		return Totals{}, err
	}
	v, err := getCopy(s.db, idKey(pList, id))
	if err != nil {
		return Totals{}, err
	}
	return decodeTotals(v)
}

// HasRoot tells whether board has a gem area here.
func (s *Store) HasRoot(board string) bool {
	_, _, err := readRoot(s.db, board)
	return err == nil
}

// Roots lists the gem areas (not their trashes), as roots.
func (s *Store) Roots() ([]string, error) {
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: []byte{pRoot}, UpperBound: []byte{pRoot + 1}})
	if err != nil {
		return nil, err
	}
	defer it.Close()
	var out []string
	for it.First(); it.Valid(); it.Next() {
		v := it.Value()
		// Not the trash of a root (see TrashRoot).
		if _, n := binary.Uvarint(v); n > 0 && ValidRoot(string(v[n:])) {
			out = append(out, string(v[n:]))
		}
	}
	return out, it.Error()
}

// ReadBlob returns the content of a blob.
func (s *Store) ReadBlob(h BlobID) ([]byte, error) {
	return s.readBlob(s.db, h)
}

// readBlob finds the content h in the index r and reads it.
func (s *Store) readBlob(r reader, h BlobID) ([]byte, error) {
	v, err := getCopy(r, blobKey(h))
	if errors.Is(err, pebble.ErrNotFound) {
		return nil, errorf(ErrCorruptRecord, "blob %s is gone", h)
	}
	if err != nil {
		return nil, err
	}
	m, err := decodeBlobMeta(v)
	if err != nil {
		return nil, errorf(ErrCorruptRecord, "blob %s", h)
	}
	size := m.size
	out := make([]byte, 0, size)
	// Gets, not an iterator: cheaper for the one chunk most contents have.
	for i := uint32(0); uint64(len(out)) < size; i++ {
		v, closer, err := s.data.Get(chunkKey(m.serial, i))
		if errors.Is(err, pebble.ErrNotFound) {
			break
		}
		if err != nil {
			return nil, err
		}
		out = append(out, v...)
		closer.Close()
	}
	if uint64(len(out)) != size {
		return nil, errorf(ErrCorruptRecord, "blob %s has %d of %d bytes", h, len(out), size)
	}
	return out, nil
}

// ReadFile returns the content of the file name (hint: its index last seen)
// in directory path.
func (s *Store) ReadFile(board string, path []string, hint int, name string) ([]byte, Entry, error) {
	return s.ReadFileAs(board, path, hint, name, RoleAll)
}

// ReadFileAs is ReadFile as role sees it.
func (s *Store) ReadFileAs(board string, path []string, hint int, name string, role Role) ([]byte, Entry, error) {
	snap := s.db.NewSnapshot()
	defer snap.Close()
	l, err := walkAs(snap, board, path, role)
	if err != nil {
		return nil, Entry{}, err
	}
	i := l.Find(hint, name)
	if i < 0 {
		return nil, Entry{}, errorf(ErrNotFound, "%s/%s", board, strings.Join(append(path, name), "/"))
	}
	e := l.Entries[i]
	if e.Kind != KindFile {
		return nil, e, errorf(ErrNotFile, "%s/%s is a %s", board, strings.Join(append(path, name), "/"), e.Kind)
	}
	data, err := s.readBlob(snap, e.Blob)
	return data, e, err
}

// HashContent is the BlobID of data.
func HashContent(data []byte) BlobID { return sha256.Sum256(data) }

// ListingTotals returns the totals of listing id.
func (s *Store) ListingTotals(id ListingID) (Totals, error) {
	v, err := getCopy(s.db, idKey(pList, id))
	if err != nil {
		return Totals{}, err
	}
	return decodeTotals(v)
}
