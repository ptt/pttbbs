// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package store keeps the mailboxes of mailbox.svc (CONFIG_MAILBOX) in a
// Pebble database, with home/<c>/<id>/.DIR and its M.* files as the cache
// (see ../README.md).
//
// A record is Lemmy's private_message in one mailbox (bbs_mailbox): the
// recipient's and the sender's copies are records of their own, sharing
// the content (by SHA-256, with a reference count). Keys:
//
//	Mnext, Mversion          next id (of records and contents), layout
//	E box \0 be64(id)        record (inbox and trash)
//	F box \0 filename        be64(id)
//	S box                    counts (stats.go)
//	I be64(id)               box
//	B sha256                 uvarint references, size, content id
//	C be64(content id) be32(index)  content, ChunkSize per key
//	L lower(mailbox)         a lock (lock.go)
//
// box is lower(userid) "#" hex32(published), published being the
// firstlogin of the account: a new account of the same userid never sees
// the mails of the one before. Contents are keyed by an id rather than
// their hash, so that the bulk of the data is written in order.
//
// Writes to a mailbox (with its cache) hold its striped lock throughout;
// the reference counts and the batch are committed under a short global
// lock.
package store

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/fnv"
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
	"github.com/cockroachdb/pebble/bloom"
	"golang.org/x/sys/unix"

	"bof/lib/pebblecache"
	"bof/lib/recenc"
	"bof/siteapi"
)

// Error is an error a client may act on, with Lemmy's names (bbs_ for
// what Lemmy does not have).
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

// Is matches errors by code.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t.Code == e.Code
}

func errorf(base *Error, format string, args ...any) error {
	return &Error{Code: base.Code, Detail: fmt.Sprintf(format, args...)}
}

var (
	ErrNotFound      = &Error{Code: "couldnt_find_private_message"}
	ErrCreate        = &Error{Code: "couldnt_create_private_message"}
	ErrUpdate        = &Error{Code: "couldnt_update_private_message"}
	ErrInvalidBody   = &Error{Code: "invalid_body_field"}
	ErrNoMailbox     = &Error{Code: "bbs_couldnt_find_mailbox"}
	ErrMailboxExists = &Error{Code: "bbs_mailbox_exists"}
	ErrStorage       = &Error{Code: "bbs_storage_error"}
	ErrBadRequest    = &Error{Code: "bbs_bad_request"}
	// Text a client sent that is not of the encoding of the BBS.
	ErrEncoding = &Error{Code: "bbs_invalid_encoding"}
)

const (
	pMeta  = 'M'
	pEntry = 'E'
	pFile  = 'F'
	pID    = 'I'
	pBlob  = 'B'
	pChunk = 'C'
)

// ChunkSize is how much content one key holds.
const ChunkSize = 256 << 10

// Layout 3 keys mailboxes by account and contents by id (layout 2 kept
// UTF-8 and the flags as fields, layout 1 fileheader_t and the files).
const schemaVersion = 3

var (
	keyNext    = []byte("Mnext")
	keyVersion = []byte("Mversion")
)

var bloomFilter = bloom.FilterPolicy(10)

const memTableSize = 32 << 20

func lower(mailbox string) string { return strings.ToLower(mailbox) }

// boxKey names the mailbox of an account in the keys.
func boxKey(mailbox string, published uint32) string {
	return fmt.Sprintf("%s#%08x", lower(mailbox), published)
}

// boxName is the lower case userid of a box.
func boxName(lbox string) string {
	if i := strings.LastIndexByte(lbox, '#'); i >= 0 {
		return lbox[:i]
	}
	return lbox
}

func be64(v uint64) []byte { return binary.BigEndian.AppendUint64(nil, v) }

func entryPrefix(lbox string) []byte {
	k := append([]byte{pEntry}, lbox...)
	return append(k, 0)
}

func entryKey(lbox string, id uint64) []byte {
	return binary.BigEndian.AppendUint64(entryPrefix(lbox), id)
}

func fileKey(lbox, filename string) []byte {
	k := append([]byte{pFile}, lbox...)
	k = append(k, 0)
	return append(k, filename...)
}

func idKey(id uint64) []byte { return binary.BigEndian.AppendUint64([]byte{pID}, id) }

func blobKey(h BlobID) []byte { return append([]byte{pBlob}, h[:]...) }

func chunkPrefix(id uint64) []byte { return binary.BigEndian.AppendUint64([]byte{pChunk}, id) }

func chunkKey(id uint64, i uint32) []byte {
	return binary.BigEndian.AppendUint32(chunkPrefix(id), i)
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
	// Dir is the Pebble database ($BBSHOME/db/mailbox.db/mailbox.pebble).
	Dir string
	// CacheMB is the size of Pebble's block cache (default 256).
	CacheMB int
	// Cache is the file cache; nil for none (tools reading a backup).
	Cache Cache
	// NoMailFiles keeps only .DIR in the cache: the mail files are not
	// written, readers get them by BBS_GET_CACHED_PRIVATE_MESSAGE.
	NoMailFiles bool
	// ImportOnUse imports a mailbox never imported on its first command,
	// from its files (while moving a running site to mailbox.svc; see
	// state.go). Off, such a mailbox starts empty.
	ImportOnUse bool
	// NoSync commits without syncing the WAL (tests).
	NoSync bool
	// ReadOnly opens the database read only.
	ReadOnly bool
	// MaxOpenFiles (default: from RLIMIT_NOFILE).
	MaxOpenFiles int
	// Logf logs problems of the cache (default log.Printf).
	Logf func(format string, args ...any)
	// Now is the clock (tests).
	Now func() time.Time
	// Codec is of the files of the cache; it must be set but for ReadOnly.
	Codec siteapi.Codec
	// Published finds the firstlogin of the account of a mailbox, or
	// ErrNoMailbox; nil takes 0 for all (tests, backups).
	Published func(mailbox string) (uint32, error)
}

var errNoCodec = errors.New("mailbox: Options.Codec is not set")

// DefaultDir is the directory of the database under BBSHOME.
func DefaultDir(bbsHome string) string { return filepath.Join(bbsHome, "db", "mailbox.db") }

// DBPath is the Pebble database in dir.
func DBPath(dir string) string { return filepath.Join(dir, "mailbox.pebble") }

const nStripes = 64

// Store is the database of the mailboxes.
type Store struct {
	db          *pebble.DB
	opts        Options
	cache       Cache
	boxes       [nStripes]sync.Mutex
	wmu         sync.Mutex // reference counts and commits
	nextID      atomic.Uint64
	closed      atomic.Bool
	locks       lockSet
	counts      cacheCounts
	live        sync.Map // lbox: live (see state.go)
	stop        chan struct{}
	bg          sync.WaitGroup
	searchReady atomic.Bool
}

type quietLogger struct{}

func (quietLogger) Infof(string, ...interface{}) {}
func (quietLogger) Fatalf(format string, args ...interface{}) {
	pebble.DefaultLogger.Fatalf(format, args...)
}

func maxOpenFiles() int {
	var rlim unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NOFILE, &rlim); err != nil {
		return 1000
	}
	return int(min(max(rlim.Cur/4, 1000), 16384))
}

// Open opens (creating if needed) the database in opts.Dir.
func Open(opts Options) (*Store, error) {
	if opts.Codec == nil && !opts.ReadOnly {
		return nil, errNoCodec
	}
	if opts.Dir == "" {
		return nil, errors.New("mailbox: no directory")
	}
	if err := os.MkdirAll(filepath.Dir(opts.Dir), 0755); err != nil {
		return nil, err
	}
	if opts.CacheMB <= 0 {
		opts.CacheMB = 256
	}
	if opts.Logf == nil {
		opts.Logf = log.Printf
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.MaxOpenFiles <= 0 {
		opts.MaxOpenFiles = maxOpenFiles()
	}
	cache := pebblecache.New(int64(opts.CacheMB)<<20, memTableSize)
	defer cache.Unref()
	// Keys are whole: Split lets seeks by prefix use the bloom filters.
	cmp := *pebble.DefaultComparer
	cmp.Split = func(k []byte) int { return len(k) }
	po := &pebble.Options{
		Comparer:                    &cmp,
		Cache:                       cache,
		MemTableSize:                memTableSize,
		MemTableStopWritesThreshold: 4,
		Levels:                      make([]pebble.LevelOptions, 7),
		MaxOpenFiles:                opts.MaxOpenFiles,
		ReadOnly:                    opts.ReadOnly,
		L0CompactionThreshold:       4,
		L0StopWritesThreshold:       64,
		LBaseMaxBytes:               512 << 20,
	}
	for i := range po.Levels {
		l := &po.Levels[i]
		l.BlockSize = 32 << 10
		l.FilterPolicy = bloomFilter
		l.Compression = pebble.ZstdCompression
	}
	if opts.ReadOnly {
		po.Logger = quietLogger{}
	}
	compactions := min(4, max(1, runtime.NumCPU()/2))
	po.MaxConcurrentCompactions = func() int { return compactions }
	db, err := pebble.Open(opts.Dir, po)
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, opts: opts, stop: make(chan struct{})}
	if opts.Cache != nil {
		s.cache = countingCache{Cache: opts.Cache, n: &s.counts}
	}
	if err := s.loadMeta(); err != nil {
		db.Close()
		return nil, err
	}
	if err := s.initSearchIndex(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// backupCacheMB is the block cache of a backup: verify-backup reads it all.
const backupCacheMB = 1024

// OpenBackup opens a backup made by Checkpoint read only.
func OpenBackup(dir string) (*Store, error) {
	return Open(Options{Dir: dir, ReadOnly: true, CacheMB: backupCacheMB})
}

func (s *Store) loadMeta() error {
	next, err := readUvarint(s.db, keyNext)
	if err != nil {
		return err
	}
	// Never below an id in use, whatever Mnext says.
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: []byte{pID}, UpperBound: []byte{pID + 1}})
	if err != nil {
		return err
	}
	if it.Last() && len(it.Key()) == 9 {
		next = max(next, binary.BigEndian.Uint64(it.Key()[1:])+1)
	}
	if err := it.Close(); err != nil {
		return err
	}
	it, err = s.db.NewIter(&pebble.IterOptions{LowerBound: []byte{pChunk}, UpperBound: []byte{pChunk + 1}})
	if err != nil {
		return err
	}
	if it.Last() && len(it.Key()) == 13 {
		next = max(next, binary.BigEndian.Uint64(it.Key()[1:])+1)
	}
	if err := it.Close(); err != nil {
		return err
	}
	s.nextID.Store(max(next, 1))
	if err := s.loadLocks(); err != nil {
		return err
	}
	v, err := readUvarint(s.db, keyVersion)
	if err != nil {
		return err
	}
	if v == schemaVersion {
		return nil
	}
	if v != 0 {
		return fmt.Errorf("mailbox: layout %d, not %d: move the database away "+
			"and run mailbox.ctl import-all (the trash is lost)", v, schemaVersion)
	}
	if s.opts.ReadOnly {
		return nil
	}
	return s.db.Set(keyVersion, binary.AppendUvarint(nil, schemaVersion), pebble.Sync)
}

// Close closes the database.
func (s *Store) Close() error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	if s.closed.Swap(true) {
		return nil
	}
	close(s.stop)
	s.wmu.Unlock()
	s.bg.Wait()
	s.wmu.Lock()
	// Sync the WAL rather than flush the memtable: a flush adds an L0
	// table, which may start a compaction that Close cannot cancel but
	// waits for. The next Open replays the WAL.
	var err error
	if !s.opts.ReadOnly {
		err = s.db.LogData(nil, pebble.Sync)
	}
	if err2 := s.db.Close(); err == nil {
		err = err2
	}
	return err
}

// Checkpoint writes a backup (a Pebble checkpoint) into dest.
func (s *Store) Checkpoint(dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		return err
	}
	return s.db.Checkpoint(dest, pebble.WithFlushedWAL())
}

// Metrics are Pebble's metrics.
func (s *Store) Metrics() string { return s.db.Metrics().String() }

func (s *Store) writeOpts() *pebble.WriteOptions {
	if s.opts.NoSync {
		return pebble.NoSync
	}
	return pebble.Sync
}

// Sync makes the commits so far durable (after imports without a sync).
func (s *Store) Sync() error { return s.db.LogData(nil, pebble.Sync) }

// key is the box of the account of mailbox, and its published.
func (s *Store) key(mailbox string) (string, uint32, error) {
	if s.opts.Published == nil {
		return boxKey(mailbox, 0), 0, nil
	}
	pub, err := s.opts.Published(mailbox)
	if err != nil {
		return "", 0, err
	}
	return boxKey(mailbox, pub), pub, nil
}

func (s *Store) now() int64 { return s.opts.Now().Unix() }

func (s *Store) logf(format string, args ...any) { s.opts.Logf("[mailbox.svc] "+format, args...) }

func stripe(mailbox string) int {
	h := fnv.New32a()
	h.Write([]byte(lower(mailbox)))
	return int(h.Sum32() % nStripes)
}

// lock holds the lock of the mailboxes given (a write to them and their
// cache).
func (s *Store) lock(mailboxes ...string) func() {
	var held [nStripes]bool
	for _, m := range mailboxes {
		held[stripe(m)] = true
	}
	for i := range held {
		if held[i] {
			s.boxes[i].Lock()
		}
	}
	return func() {
		for i := range held {
			if held[i] {
				s.boxes[i].Unlock()
			}
		}
	}
}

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

func readUvarint(r reader, key []byte) (uint64, error) {
	v, err := getCopy(r, key)
	if errors.Is(err, pebble.ErrNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	n, k := binary.Uvarint(v)
	if k <= 0 {
		return 0, errorf(ErrStorage, "counter %q", key)
	}
	return n, nil
}

type blobMeta struct{ refs, size, id uint64 }

func readBlobMeta(r reader, h BlobID) (blobMeta, bool, error) {
	v, err := getCopy(r, blobKey(h))
	if errors.Is(err, pebble.ErrNotFound) {
		return blobMeta{}, false, nil
	}
	if err != nil {
		return blobMeta{}, false, err
	}
	d := recenc.New(v)
	m := decodeBlobMeta(d)
	if d.Err != nil {
		return m, false, errorf(ErrStorage, "blob %s", h)
	}
	return m, true, nil
}

func decodeBlobMeta(d *recenc.Decoder) blobMeta {
	return blobMeta{refs: d.Uvarint(), size: d.Uvarint(), id: d.Uvarint()}
}

func (m blobMeta) encode() []byte {
	b := binary.AppendUvarint(binary.AppendUvarint(nil, m.refs), m.size)
	return binary.AppendUvarint(b, m.id)
}

// readContent reads the content h of size bytes.
func readContent(r reader, h BlobID, size uint64) ([]byte, error) {
	meta, ok, err := readBlobMeta(r, h)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errorf(ErrStorage, "content %s is gone", h)
	}
	return readChunks(r, h, meta.id, size)
}

func readChunks(r reader, h BlobID, id, size uint64) ([]byte, error) {
	p := chunkPrefix(id)
	it, err := r.NewIter(&pebble.IterOptions{LowerBound: p, UpperBound: prefixEnd(p)})
	if err != nil {
		return nil, err
	}
	defer it.Close()
	out := make([]byte, 0, size)
	for it.First(); it.Valid(); it.Next() {
		out = append(out, it.Value()...)
	}
	if err := it.Error(); err != nil {
		return nil, err
	}
	if uint64(len(out)) != size {
		return nil, errorf(ErrStorage, "content %s has %d of %d bytes", h, len(out), size)
	}
	return out, nil
}

func readMail(r reader, key []byte) (*Mail, error) {
	v, closer, err := r.Get(key)
	if err != nil {
		return nil, err
	}
	defer closer.Close()
	m, err := decodeMail(v)
	if err != nil {
		return nil, errorf(ErrStorage, "record %x: %v", key, err)
	}
	return m, nil
}

// find returns the mail filename of a box (in the trash too).
func find(r reader, lbox, filename string) (*Mail, error) {
	v, err := getCopy(r, fileKey(lbox, filename))
	if errors.Is(err, pebble.ErrNotFound) {
		return nil, errorf(ErrNotFound, "%s %s", boxName(lbox), filename)
	}
	if err != nil {
		return nil, err
	}
	if len(v) != 8 {
		return nil, errorf(ErrStorage, "file key of %s %s", lbox, filename)
	}
	m, err := readMail(r, entryKey(lbox, binary.BigEndian.Uint64(v)))
	if errors.Is(err, pebble.ErrNotFound) {
		return nil, errorf(ErrStorage, "%s %s: record gone", lbox, filename)
	}
	return m, err
}

// records returns the mails of a box (inbox and trash) by id.
func records(r reader, lbox string) ([]*Mail, error) {
	p := entryPrefix(lbox)
	it, err := r.NewIter(&pebble.IterOptions{LowerBound: p, UpperBound: prefixEnd(p)})
	if err != nil {
		return nil, err
	}
	defer it.Close()
	var out []*Mail
	for it.First(); it.Valid(); it.Next() {
		m, err := decodeMail(it.Value())
		if err != nil {
			return nil, errorf(ErrStorage, "record %x: %v", it.Key(), err)
		}
		out = append(out, m)
	}
	return out, it.Error()
}

// canonical is mailbox as the records of box spell it, or as given.
func (s *Store) canonical(lbox, mailbox string) (string, error) {
	p := entryPrefix(lbox)
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: p, UpperBound: prefixEnd(p)})
	if err != nil {
		return "", err
	}
	defer it.Close()
	if !it.First() {
		return mailbox, it.Error()
	}
	m, err := decodeMail(it.Value())
	if err != nil {
		return "", errorf(ErrStorage, "record %x: %v", it.Key(), err)
	}
	return m.Mailbox, nil
}

// change is a batch of records and the reference counts it changes.
type change struct {
	b      *pebble.Batch   // indexed: the counts are read through it
	boxes  map[string]bool // boxes of the records changed
	refs   map[BlobID]int64
	data   map[BlobID][]byte
	newID  bool
	noSync bool
	bytes  int
	n      int
}

func (s *Store) newChange() *change {
	return &change{b: s.db.NewIndexedBatch(), boxes: map[string]bool{},
		refs: map[BlobID]int64{}, data: map[BlobID][]byte{}}
}

func (c *change) close() { c.b.Close() }

func (s *Store) newID(c *change) uint64 {
	c.newID = true
	return s.nextID.Add(1) - 1
}

func (c *change) putRecord(m *Mail) {
	lbox := m.box()
	c.b.Set(entryKey(lbox, m.ID), m.encode(), nil)
	c.b.Set(fileKey(lbox, m.Filename()), be64(m.ID), nil)
	c.b.Set(idKey(m.ID), []byte(lbox), nil)
	c.b.Set(timeKey(m.Published, m.ID), nil, nil)
	if m.Creator != "" {
		c.b.Set(creatorKey(m.Creator, m.Published, m.ID), nil, nil)
	}
	c.boxes[lbox] = true
	c.n++
}

func (c *change) deleteRecord(m *Mail) {
	lbox := m.box()
	c.b.Delete(entryKey(lbox, m.ID), nil)
	c.b.Delete(fileKey(lbox, m.Filename()), nil)
	c.b.Delete(idKey(m.ID), nil)
	c.b.Delete(timeKey(m.Published, m.ID), nil)
	if m.Creator != "" {
		c.b.Delete(creatorKey(m.Creator, m.Published, m.ID), nil)
	}
	c.boxes[lbox] = true
	c.n++
}

// ref changes the references to content h by d; data is the content if
// it may be new.
func (c *change) ref(h BlobID, d int64, data []byte) {
	c.refs[h] += d
	if data != nil {
		if _, ok := c.data[h]; !ok {
			c.data[h] = data
			c.bytes += len(data)
		}
	}
}

// commit applies c: contents are written, or dropped with their last
// reference.
func (s *Store) commit(c *change) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	if s.closed.Load() {
		return errors.New("mailbox: closed")
	}
	if s.opts.ReadOnly {
		return errors.New("mailbox: read only")
	}
	for h, d := range c.refs {
		if d == 0 {
			continue
		}
		m, exists, err := readBlobMeta(s.db, h)
		if err != nil {
			return err
		}
		n := int64(m.refs) + d
		switch {
		case n < 0:
			return errorf(ErrStorage, "content %s would have %d references", h, n)
		case n == 0:
			if exists {
				c.b.Delete(blobKey(h), nil)
				p := chunkPrefix(m.id)
				c.b.DeleteRange(p, prefixEnd(p), nil)
			}
			continue
		case !exists:
			data, ok := c.data[h]
			if !ok {
				return errorf(ErrStorage, "content %s is gone", h)
			}
			m.id = s.nextID.Add(1) - 1
			c.newID = true
			writeChunks(c.b, m.id, data)
			m.size = uint64(len(data))
		}
		m.refs = uint64(n)
		c.b.Set(blobKey(h), m.encode(), nil)
	}
	if c.newID {
		c.b.Set(keyNext, binary.AppendUvarint(nil, s.nextID.Load()), nil)
	}
	if c.b.Empty() {
		return nil
	}
	for lbox := range c.boxes {
		if err := saveStats(c.b, lbox); err != nil {
			return err
		}
	}
	wo := s.writeOpts()
	if c.noSync {
		wo = pebble.NoSync
	}
	return c.b.Commit(wo)
}

func writeChunks(b *pebble.Batch, id uint64, data []byte) {
	for i := 0; i*ChunkSize < len(data) || i == 0; i++ {
		end := min((i+1)*ChunkSize, len(data))
		b.Set(chunkKey(id, uint32(i)), data[i*ChunkSize:end], nil)
		if end == len(data) {
			break
		}
	}
}
