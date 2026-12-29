// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package store persists flat (root, name) -> value entries for stash.svc in
// a single Pebble database under $BBSHOME/db/stash.db/.
package store

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/cockroachdb/pebble"

	"bof/lib/pebblecache"
	"bof/service/stash/config"
)

const (
	valueHeaderLen = 16 // updated (int64 BE) + expires (int64 BE)
	quotaRecordLen = 16 // count (int64 BE) + bytes (int64 BE)
	keyPrefixValue = "V\x00"
	keyPrefixQuota = "Q\x00"
)

var (
	ErrTooLarge      = errors.New("value_too_large")
	ErrQuotaExceeded = errors.New("quota_exceeded")
	ErrConflict      = errors.New("conflict")
)

// Options configures per-entry and per-root limits.
type Options struct {
	MaxValueBytes     int
	MaxEntriesPerRoot int64
	MaxBytesPerRoot   int64
	Now               func() int64
}

func (o *Options) withDefaults() Options {
	out := *o
	if out.MaxValueBytes <= 0 {
		out.MaxValueBytes = config.DefaultMaxValueBytes
	}
	if out.MaxEntriesPerRoot <= 0 {
		out.MaxEntriesPerRoot = config.DefaultMaxEntriesPerRoot
	}
	if out.MaxBytesPerRoot <= 0 {
		out.MaxBytesPerRoot = config.DefaultMaxBytesPerRoot
	}
	if out.Now == nil {
		out.Now = func() int64 { return time.Now().Unix() }
	}
	return out
}

// Item represents one stored entry under a root.
type Item struct {
	Name    string `json:"name"`
	Value   []byte `json:"value,omitempty"`
	Size    int    `json:"size"`
	Updated int64  `json:"updated"`
	Expires int64  `json:"expires,omitempty"`
}

// RootInfo summarizes one root's quota record.
type RootInfo struct {
	Root  string `json:"root"`
	Count int64  `json:"count"`
	Bytes int64  `json:"bytes"`
}

// Store wraps the Pebble database with serialized writes for quota accuracy.
type Store struct {
	db   *pebble.DB
	opts Options
	mu   sync.Mutex
}

// Dir returns $BBSHOME/db/stash.db.
func Dir(bbsHome string) string {
	return filepath.Join(bbsHome, "db", "stash.db")
}

// Path returns $BBSHOME/db/stash.db/stash.pebble.
func Path(bbsHome string) string {
	return filepath.Join(Dir(bbsHome), "stash.pebble")
}

// Open opens or creates the Pebble database at path.
func Open(path string, opts Options) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return nil, err
	}
	memTable := int64(8 << 20)
	cache := pebblecache.New(16<<20, memTable)
	defer cache.Unref()
	db, err := pebble.Open(path, &pebble.Options{
		Cache:        cache,
		MemTableSize: uint64(memTable),
	})
	if err != nil {
		return nil, err
	}
	return &Store{db: db, opts: opts.withDefaults()}, nil
}

// Close closes the underlying Pebble database.
func (s *Store) Close() error {
	return s.db.Close()
}

func valueKey(root, name string) []byte {
	return []byte(keyPrefixValue + root + "\x00" + name)
}

func valuePrefix(root, prefix string) []byte {
	return []byte(keyPrefixValue + root + "\x00" + prefix)
}

func quotaKey(root string) []byte {
	return []byte(keyPrefixQuota + root)
}

func upperBound(prefix []byte) []byte {
	out := make([]byte, len(prefix))
	copy(out, prefix)
	for i := len(out) - 1; i >= 0; i-- {
		if out[i] < 0xff {
			out[i]++
			return out[:i+1]
		}
	}
	return nil
}

func encodeValue(updated, expires int64, val []byte) []byte {
	buf := make([]byte, valueHeaderLen+len(val))
	binary.BigEndian.PutUint64(buf[0:8], uint64(updated))
	binary.BigEndian.PutUint64(buf[8:16], uint64(expires))
	copy(buf[valueHeaderLen:], val)
	return buf
}

func decodeValue(raw []byte) (updated, expires int64, val []byte, ok bool) {
	if len(raw) < valueHeaderLen {
		return 0, 0, nil, false
	}
	updated = int64(binary.BigEndian.Uint64(raw[0:8]))
	expires = int64(binary.BigEndian.Uint64(raw[8:16]))
	val = make([]byte, len(raw)-valueHeaderLen)
	copy(val, raw[valueHeaderLen:])
	return updated, expires, val, true
}

func encodeQuota(count, bytes int64) []byte {
	var buf [quotaRecordLen]byte
	binary.BigEndian.PutUint64(buf[0:8], uint64(count))
	binary.BigEndian.PutUint64(buf[8:16], uint64(bytes))
	return buf[:]
}

func (s *Store) readQuota(root string) (count, bytes int64, err error) {
	v, closer, err := s.db.Get(quotaKey(root))
	if errors.Is(err, pebble.ErrNotFound) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	defer closer.Close()
	if len(v) != quotaRecordLen {
		return 0, 0, nil
	}
	return int64(binary.BigEndian.Uint64(v[0:8])), int64(binary.BigEndian.Uint64(v[8:16])), nil
}

func (s *Store) readRaw(root, name string) (updated, expires int64, val []byte, exists bool, err error) {
	v, closer, err := s.db.Get(valueKey(root, name))
	if errors.Is(err, pebble.ErrNotFound) {
		return 0, 0, nil, false, nil
	}
	if err != nil {
		return 0, 0, nil, false, err
	}
	updated, expires, val, ok := decodeValue(v)
	_ = closer.Close()
	return updated, expires, val, ok, nil
}

func isExpired(expires, now int64) bool {
	return expires > 0 && expires <= now
}

// Get returns the item if it exists and has not expired.
func (s *Store) Get(root, name string) (Item, bool, error) {
	if err := config.ValidateRoot(root); err != nil {
		return Item{}, false, err
	}
	if err := config.ValidateName(name); err != nil {
		return Item{}, false, err
	}
	updated, expires, val, exists, err := s.readRaw(root, name)
	if err != nil || !exists || isExpired(expires, s.opts.Now()) {
		return Item{}, false, err
	}
	return Item{
		Name:    name,
		Value:   val,
		Size:    len(val),
		Updated: updated,
		Expires: expires,
	}, true, nil
}

// Put writes value under (root, name), updating per-root quota atomically.
func (s *Store) Put(root, name string, value []byte, ttlSec int64, ifUpdated *int64) (Item, error) {
	if err := config.ValidateRoot(root); err != nil {
		return Item{}, err
	}
	if err := config.ValidateName(name); err != nil {
		return Item{}, err
	}
	if len(value) > s.opts.MaxValueBytes {
		return Item{}, ErrTooLarge
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.opts.Now()
	oldUpdated, oldExpires, oldVal, oldExists, err := s.readRaw(root, name)
	if err != nil {
		return Item{}, err
	}
	live := oldExists && !isExpired(oldExpires, now)
	if ifUpdated != nil {
		cur := int64(0)
		if live {
			cur = oldUpdated
		}
		if cur != *ifUpdated {
			return Item{}, ErrConflict
		}
	}

	count, totalBytes, err := s.readQuota(root)
	if err != nil {
		return Item{}, err
	}
	if oldExists {
		count--
		totalBytes -= int64(len(oldVal))
	}
	if count < 0 {
		count = 0
	}
	if totalBytes < 0 {
		totalBytes = 0
	}
	newCount := count + 1
	newBytes := totalBytes + int64(len(value))
	if newCount > s.opts.MaxEntriesPerRoot || newBytes > s.opts.MaxBytesPerRoot {
		return Item{}, ErrQuotaExceeded
	}

	expires := int64(0)
	if ttlSec > 0 {
		expires = now + ttlSec
	}
	batch := s.db.NewBatch()
	defer batch.Close()
	if err := batch.Set(valueKey(root, name), encodeValue(now, expires, value), nil); err != nil {
		return Item{}, err
	}
	if err := batch.Set(quotaKey(root), encodeQuota(newCount, newBytes), nil); err != nil {
		return Item{}, err
	}
	if err := batch.Commit(pebble.NoSync); err != nil {
		return Item{}, err
	}
	out := make([]byte, len(value))
	copy(out, value)
	return Item{
		Name:    name,
		Value:   out,
		Size:    len(out),
		Updated: now,
		Expires: expires,
	}, nil
}

// Delete removes (root, name) and returns whether a live entry was removed.
func (s *Store) Delete(root, name string) (bool, error) {
	if err := config.ValidateRoot(root); err != nil {
		return false, err
	}
	if err := config.ValidateName(name); err != nil {
		return false, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	_, oldExpires, oldVal, oldExists, err := s.readRaw(root, name)
	if err != nil || !oldExists {
		return false, err
	}
	count, totalBytes, err := s.readQuota(root)
	if err != nil {
		return false, err
	}
	count--
	totalBytes -= int64(len(oldVal))
	if count < 0 {
		count = 0
	}
	if totalBytes < 0 {
		totalBytes = 0
	}

	batch := s.db.NewBatch()
	defer batch.Close()
	if err := batch.Delete(valueKey(root, name), nil); err != nil {
		return false, err
	}
	if count == 0 && totalBytes == 0 {
		if err := batch.Delete(quotaKey(root), nil); err != nil {
			return false, err
		}
	} else {
		if err := batch.Set(quotaKey(root), encodeQuota(count, totalBytes), nil); err != nil {
			return false, err
		}
	}
	if err := batch.Commit(pebble.NoSync); err != nil {
		return false, err
	}
	return !isExpired(oldExpires, s.opts.Now()), nil
}

// List returns up to limit live items under root matching prefix after cursor.
func (s *Store) List(root, prefix, cursor string, limit int, includeValue bool) ([]Item, string, error) {
	if err := config.ValidateRoot(root); err != nil {
		return nil, "", err
	}
	if err := config.ValidatePrefix(prefix); err != nil {
		return nil, "", err
	}
	if limit <= 0 {
		limit = config.DefaultListLimit
	}
	if limit > config.MaxListLimit {
		limit = config.MaxListLimit
	}

	base := valuePrefix(root, "")
	pref := valuePrefix(root, prefix)
	lower := pref
	if cursor != "" {
		ck := valueKey(root, cursor)
		if string(ck) >= string(lower) {
			lower = append(ck, 0)
		}
	}
	it, err := s.db.NewIter(&pebble.IterOptions{
		LowerBound: lower,
		UpperBound: upperBound(pref),
	})
	if err != nil {
		return nil, "", err
	}
	defer it.Close()

	now := s.opts.Now()
	var items []Item
	nextCursor := ""
	for it.First(); it.Valid(); it.Next() {
		updated, expires, val, ok := decodeValue(it.Value())
		if !ok || isExpired(expires, now) {
			continue
		}
		name := string(it.Key()[len(base):])
		if len(items) == limit {
			nextCursor = items[len(items)-1].Name
			break
		}
		item := Item{
			Name:    name,
			Size:    len(val),
			Updated: updated,
			Expires: expires,
		}
		if includeValue {
			item.Value = val
		}
		items = append(items, item)
	}
	if err := it.Error(); err != nil {
		return nil, "", err
	}
	return items, nextCursor, nil
}

// ListRoots returns up to limit roots matching prefix after cursor, using quota records.
func (s *Store) ListRoots(prefix, cursor string, limit int) ([]RootInfo, string, error) {
	if limit <= 0 {
		limit = config.DefaultListLimit
	}
	if limit > config.MaxListLimit {
		limit = config.MaxListLimit
	}

	pref := quotaKey(prefix)
	lower := pref
	if cursor != "" {
		ck := quotaKey(cursor)
		if string(ck) >= string(lower) {
			lower = append(ck, 0)
		}
	}
	it, err := s.db.NewIter(&pebble.IterOptions{
		LowerBound: lower,
		UpperBound: upperBound(pref),
	})
	if err != nil {
		return nil, "", err
	}
	defer it.Close()

	var roots []RootInfo
	nextCursor := ""
	for it.First(); it.Valid(); it.Next() {
		v := it.Value()
		if len(v) != quotaRecordLen {
			continue
		}
		count := int64(binary.BigEndian.Uint64(v[0:8]))
		bytes := int64(binary.BigEndian.Uint64(v[8:16]))
		if count <= 0 {
			continue
		}
		if len(roots) == limit {
			nextCursor = roots[len(roots)-1].Root
			break
		}
		roots = append(roots, RootInfo{
			Root:  string(it.Key()[len(keyPrefixQuota):]),
			Count: count,
			Bytes: bytes,
		})
	}
	if err := it.Error(); err != nil {
		return nil, "", err
	}
	return roots, nextCursor, nil
}

// Purge deletes all entries and quota metadata for root.
func (s *Store) Purge(root string) (int64, error) {
	if err := config.ValidateRoot(root); err != nil {
		return 0, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	pref := valuePrefix(root, "")
	it, err := s.db.NewIter(&pebble.IterOptions{
		LowerBound: pref,
		UpperBound: upperBound(pref),
	})
	if err != nil {
		return 0, err
	}
	defer it.Close()

	batch := s.db.NewBatch()
	defer batch.Close()
	var removed int64
	for it.First(); it.Valid(); it.Next() {
		k := make([]byte, len(it.Key()))
		copy(k, it.Key())
		if err := batch.Delete(k, nil); err != nil {
			return 0, err
		}
		removed++
	}
	if err := it.Error(); err != nil {
		return 0, err
	}
	if err := batch.Delete(quotaKey(root), nil); err != nil {
		return 0, err
	}
	if err := batch.Commit(pebble.NoSync); err != nil {
		return 0, err
	}
	return removed, nil
}
