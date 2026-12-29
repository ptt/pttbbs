// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"encoding/binary"
	"sort"
	"strings"
	"sync"
)

// Locks keep people (mbbsd, mailer.svc, tools) from changing a mailbox, or
// all of them, while it is imported or put back; the admin calls (Import,
// Render, Drop, Rename, Verify) still work. As nest.svc's lock-community,
// they are kept in the database (L lower(mailbox): be64(since), the
// mailbox as given, \0, the reason), so
// a restart does not unlock.

// AllMailboxes locks every mailbox.
const AllMailboxes = "*"

const pLock = 'L'

// ErrLocked is a change of a locked mailbox.
var ErrLocked = &Error{Code: "bbs_mailbox_locked"}

// Lock is a locked mailbox (or AllMailboxes).
type Lock struct {
	Mailbox string `json:"bbs_mailbox"`
	Since   int64  `json:"locked_at"`
	Reason  string `json:"reason"`
}

type lockSet struct {
	mu sync.RWMutex
	m  map[string]Lock // by lower(mailbox)
}

func lockKey(lbox string) []byte { return append([]byte{pLock}, lbox...) }

func (s *Store) loadLocks() error {
	s.locks.m = map[string]Lock{}
	return scan(s.db, pLock, func(k, v []byte) {
		if len(v) < 8 {
			return
		}
		name, reason, _ := strings.Cut(string(v[8:]), "\x00")
		s.locks.m[string(k[1:])] = Lock{Mailbox: name,
			Since: int64(binary.BigEndian.Uint64(v)), Reason: reason}
	})
}

func checkLockName(mailbox string) error {
	if mailbox == AllMailboxes {
		return nil
	}
	return checkMailbox(mailbox)
}

// Lock locks mailbox (or AllMailboxes) for reason; locking it again
// changes the reason.
func (s *Store) Lock(mailbox, reason string) error {
	if err := checkLockName(mailbox); err != nil {
		return err
	}
	l := Lock{Mailbox: mailbox, Since: s.now(),
		Reason: strings.NewReplacer("\n", " ", "\x00", " ").Replace(reason)}
	v := binary.BigEndian.AppendUint64(nil, uint64(l.Since))
	v = append(append(append(v, mailbox...), 0), l.Reason...)
	if err := s.db.Set(lockKey(lower(mailbox)), v, s.writeOpts()); err != nil {
		return err
	}
	s.locks.mu.Lock()
	s.locks.m[lower(mailbox)] = l
	s.locks.mu.Unlock()
	return nil
}

// Unlock unlocks mailbox (or AllMailboxes) and tells if it was locked.
func (s *Store) Unlock(mailbox string) (bool, error) {
	if err := checkLockName(mailbox); err != nil {
		return false, err
	}
	s.locks.mu.RLock()
	_, ok := s.locks.m[lower(mailbox)]
	s.locks.mu.RUnlock()
	if !ok {
		return false, nil
	}
	if err := s.db.Delete(lockKey(lower(mailbox)), s.writeOpts()); err != nil {
		return false, err
	}
	s.locks.mu.Lock()
	delete(s.locks.m, lower(mailbox))
	s.locks.mu.Unlock()
	return true, nil
}

// Locks lists the locks, AllMailboxes first.
func (s *Store) Locks() []Lock {
	s.locks.mu.RLock()
	defer s.locks.mu.RUnlock()
	out := make([]Lock, 0, len(s.locks.m))
	for _, l := range s.locks.m {
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool { return lower(out[i].Mailbox) < lower(out[j].Mailbox) })
	return out
}

// checkLocked fails if mailbox (or every mailbox) is locked.
func (s *Store) checkLocked(mailbox string) error {
	s.locks.mu.RLock()
	defer s.locks.mu.RUnlock()
	if len(s.locks.m) == 0 {
		return nil
	}
	for _, k := range []string{AllMailboxes, lower(mailbox)} {
		if l, ok := s.locks.m[k]; ok {
			return errorf(ErrLocked, "%s: %s", l.Mailbox, l.Reason)
		}
	}
	return nil
}
