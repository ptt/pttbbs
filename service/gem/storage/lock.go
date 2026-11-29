// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package storage

// Locks of gem areas: an area under maintenance (e.g. restored from a
// backup) refuses the writes of mbbsd and of the tools until unlocked,
// while it can still be read. gem.svc checks the lock before each write
// command; IMPORT, EXPORT and VERIFY still work, and PURGE leaves the
// trash of a locked area alone.
//
// PTT-specific, as gem areas are (nest.svc locks communities the same
// way). Kept in the index (K + lower(root)), so a lock survives restarts.

import (
	"bytes"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/cockroachdb/pebble"
)

const pLock = 'K'

// ErrRootLocked refuses a write to a locked area.
var ErrRootLocked = &Error{Code: "bbs_gem_area_locked"}

// RootLock is the lock of an area.
type RootLock struct {
	Root   string
	By     string
	Reason string
	At     int64
}

func lockKey(root string) []byte {
	return append([]byte{pLock}, strings.ToLower(root)...)
}

func encodeLock(l RootLock) []byte {
	return []byte(strings.Join([]string{l.Root, l.By, l.Reason, strconv.FormatInt(l.At, 10)}, "\x00"))
}

func decodeLock(v []byte) (RootLock, bool) {
	f := bytes.Split(v, []byte{0})
	if len(f) != 4 {
		return RootLock{}, false
	}
	at, _ := strconv.ParseInt(string(f[3]), 10, 64)
	return RootLock{Root: string(f[0]), By: string(f[1]), Reason: string(f[2]), At: at}, true
}

// loadLocks reads the locks into memory, so that checking one costs no
// read.
func (s *Store) loadLocks() error {
	s.locks = make(map[string]RootLock)
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: []byte{pLock}, UpperBound: []byte{pLock + 1}})
	if err != nil {
		return err
	}
	defer it.Close()
	for it.First(); it.Valid(); it.Next() {
		if l, ok := decodeLock(it.Value()); ok {
			s.locks[strings.ToLower(l.Root)] = l
		}
	}
	return it.Error()
}

// LockRoot locks the area root; locking it again replaces who and why.
func (s *Store) LockRoot(root, by, reason string) error {
	if s.opts.ReadOnly {
		return errorf(ErrInvalidName, "read only")
	}
	if !s.HasRoot(root) {
		return &Error{Code: ErrNoRoot.Code, Detail: root}
	}
	l := RootLock{Root: root, By: by, Reason: reason, At: time.Now().Unix()}
	s.wmu.Lock()
	defer s.wmu.Unlock()
	if err := s.db.Set(lockKey(root), encodeLock(l), pebble.Sync); err != nil {
		return err
	}
	s.lockMu.Lock()
	s.locks[strings.ToLower(root)] = l
	s.lockMu.Unlock()
	return nil
}

// UnlockRoot unlocks the area root and reports whether it was locked.
func (s *Store) UnlockRoot(root string) (bool, error) {
	if _, ok := s.RootLocked(root); !ok {
		return false, nil
	}
	s.wmu.Lock()
	defer s.wmu.Unlock()
	if err := s.db.Delete(lockKey(root), pebble.Sync); err != nil {
		return false, err
	}
	s.lockMu.Lock()
	delete(s.locks, strings.ToLower(root))
	s.lockMu.Unlock()
	return true, nil
}

// RootLocked returns the lock of the area root (or of the area whose trash
// root is), if it is locked.
func (s *Store) RootLocked(root string) (RootLock, bool) {
	if area, ok := SplitTrashRoot(root); ok {
		root = area
	}
	s.lockMu.RLock()
	defer s.lockMu.RUnlock()
	l, ok := s.locks[strings.ToLower(root)]
	return l, ok
}

// RootLocks returns the locks, by root.
func (s *Store) RootLocks() []RootLock {
	s.lockMu.RLock()
	defer s.lockMu.RUnlock()
	out := make([]RootLock, 0, len(s.locks))
	for _, l := range s.locks {
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Root) < strings.ToLower(out[j].Root) })
	return out
}

// CheckUnlocked returns ErrRootLocked (with who and why) if any of roots
// is locked.
func (s *Store) CheckUnlocked(roots ...string) error {
	for _, r := range roots {
		if l, ok := s.RootLocked(r); ok {
			return &Error{Code: ErrRootLocked.Code, Detail: l.Root + " by " + l.By + ": " + l.Reason}
		}
	}
	return nil
}
