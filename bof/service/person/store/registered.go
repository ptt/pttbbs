// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

// The registration history of an account: whether it ever completed a
// registration, kept for good, so that one registered and later
// unregistered (by a sysop, or by sending a new form) is told from one
// that never was. BBS-only (Lemmy has registration applications only).
//
//	'J' id                  -> when it first was known registered (u64 BE;
//	                           0: before the upgrade, time unknown) and how
//	'j' id time(u64) seq(u32) -> a change (JSON RegEvent)

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"sync/atomic"

	"github.com/cockroachdb/pebble"
)

// PermAccepted is the userlevel bit of an approved account.
const PermAccepted = 000000000020

// RegEvent is a change of the registration of an account: accepted
// (PERM_ACCEPTED given; Lemmy's accepted_application) or revoked.
type RegEvent struct {
	Time     int64  `json:"time"`
	Accepted bool   `json:"accepted"`
	Justify  string `json:"bbs_justify,omitempty"`
	Why      string `json:"why,omitempty"`
}

var regSeq atomic.Uint32

func (s *Store) putRegEvent(b *pebble.Batch, id uint32, e RegEvent) {
	k := u32(u64(idKey('j', id), uint64(e.Time)), regSeq.Add(1))
	v, _ := json.Marshal(e)
	b.Set(k, v, nil)
}

// NoteRegistration records a change of userlevel before -> after of
// account id when it registers or unregisters it.
func (s *Store) NoteRegistration(id uint32, before, after uint32, justify, why string) error {
	if (before^after)&PermAccepted == 0 {
		return nil
	}
	b := s.db.NewBatch()
	defer b.Close()
	now := s.now().Unix()
	reg := after&PermAccepted != 0
	s.putRegEvent(b, id, RegEvent{Time: now, Accepted: reg, Justify: justify, Why: why})
	if reg && !s.has(idKey('J', id)) {
		b.Set(idKey('J', id), append(u64(nil, uint64(now)), why...), nil)
	}
	return b.Commit(pebble.Sync)
}

// MarkRegistered records that account id registered before the upgrade
// (how: the evidence), unless it is known already.
func (s *Store) MarkRegistered(id uint32, how string) error {
	if s.has(idKey('J', id)) {
		return nil
	}
	b := s.db.NewBatch()
	defer b.Close()
	b.Set(idKey('J', id), append(u64(nil, 0), how...), nil)
	s.putRegEvent(b, id, RegEvent{Accepted: true, Why: "before the upgrade: " + how})
	return b.Commit(pebble.NoSync)
}

// EverRegistered tells whether account id ever completed a registration.
func (s *Store) EverRegistered(id uint32) (bool, error) {
	_, closer, err := s.db.Get(idKey('J', id))
	if errors.Is(err, pebble.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	closer.Close()
	return true, nil
}

// FirstAccepted tells when account id first was known registered (0:
// before the upgrade, time unknown), and whether it ever was.
func (s *Store) FirstAccepted(id uint32) (int64, bool, error) {
	v, closer, err := s.db.Get(idKey('J', id))
	if errors.Is(err, pebble.ErrNotFound) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	defer closer.Close()
	if len(v) < 8 {
		return 0, true, nil
	}
	return int64(binary.BigEndian.Uint64(v)), true, nil
}

// RegEvents returns the registration changes of account id, oldest first.
func (s *Store) RegEvents(id uint32) ([]RegEvent, error) {
	prefix := idKey('j', id)
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: prefix, UpperBound: idKey('j', id+1)})
	if err != nil {
		return nil, err
	}
	defer it.Close()
	var out []RegEvent
	for it.First(); it.Valid(); it.Next() {
		var e RegEvent
		if len(it.Key()) == len(prefix)+12 && json.Unmarshal(it.Value(), &e) == nil {
			if e.Time == 0 {
				e.Time = int64(binary.BigEndian.Uint64(it.Key()[len(prefix):]))
			}
			out = append(out, e)
		}
	}
	return out, it.Error()
}
