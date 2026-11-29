// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package storage

// Locks of communities: a community under maintenance (e.g. restored from a
// backup) refuses every write of users and moderators until it is unlocked,
// while it can still be read. The daemon checks the lock before each write
// command; the maintenance itself writes through the storage directly.
//
// PTT-specific: Lemmy's posting_restricted_to_mods and Reddit's restricted
// communities still let moderators write, and Discourse's read-only mode is
// for the whole site. Kept in communities.db (table bbs_community_lock), so
// a lock survives restarts of nest.svc.

import (
	"fmt"
	"sort"
	"time"
)

const communityLockSchema = `
	CREATE TABLE IF NOT EXISTS bbs_community_lock (
		community_id INTEGER PRIMARY KEY,
		locked_by TEXT NOT NULL DEFAULT '',
		reason TEXT NOT NULL DEFAULT '',
		published INTEGER NOT NULL
	);
`

// CommunityLock is the lock of a community.
type CommunityLock struct {
	CommunityID int64
	LockedBy    string
	Reason      string
	Published   int64
}

func (r *CommunityRegistry) loadLocks() error {
	rows, err := r.db.Query(`SELECT community_id, locked_by, reason, published FROM bbs_community_lock`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var l CommunityLock
		if err := rows.Scan(&l.CommunityID, &l.LockedBy, &l.Reason, &l.Published); err != nil {
			return err
		}
		r.locks[l.CommunityID] = l
	}
	return rows.Err()
}

// Lock locks community id; locking it again replaces who and why.
func (r *CommunityRegistry) Lock(id int64, by, reason string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.byID[id]; !ok {
		return fmt.Errorf("%w: #%d", ErrCommunityNotFound, id)
	}
	l := CommunityLock{CommunityID: id, LockedBy: by, Reason: reason, Published: time.Now().Unix()}
	if _, err := r.db.Exec(`INSERT OR REPLACE INTO bbs_community_lock (community_id, locked_by, reason, published) VALUES (?, ?, ?, ?)`,
		l.CommunityID, l.LockedBy, l.Reason, l.Published); err != nil {
		return err
	}
	r.locks[id] = l
	return nil
}

// Unlock unlocks community id and reports whether it was locked.
func (r *CommunityRegistry) Unlock(id int64) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.locks[id]; !ok {
		return false, nil
	}
	if _, err := r.db.Exec(`DELETE FROM bbs_community_lock WHERE community_id = ?`, id); err != nil {
		return false, err
	}
	delete(r.locks, id)
	return true, nil
}

// Locked returns the lock of community id, if it is locked.
func (r *CommunityRegistry) Locked(id int64) (CommunityLock, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	l, ok := r.locks[id]
	return l, ok
}

// AnyLocked reports whether any community is locked.
func (r *CommunityRegistry) AnyLocked() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.locks) > 0
}

// Locks returns the locks, by community ID.
func (r *CommunityRegistry) Locks() []CommunityLock {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]CommunityLock, 0, len(r.locks))
	for _, l := range r.locks {
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CommunityID < out[j].CommunityID })
	return out
}
