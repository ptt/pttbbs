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
//
// State-change events ('j') are stored in history/ (history.go).

import (
	"encoding/binary"
	"errors"
	"log"
	"sync/atomic"

	"github.com/cockroachdb/pebble"

	"bof/lib/flags"
)

// RegEvent is a change of the registration of an account: accepted
// (Lemmy's accepted_application) or revoked.
type RegEvent struct {
	Time     int64  `json:"time"`
	Accepted bool   `json:"accepted"`
	Justify  string `json:"bbs_justify,omitempty"`
	Why      string `json:"why,omitempty"`
}

var regSeq atomic.Uint32

func (s *Store) writeRegEvent(id uint32, e RegEvent, syncWrite bool) {
	if s.hist == nil {
		return
	}
	if err := s.hist.PutRegEvent(id, e, syncWrite); err != nil {
		log.Printf("[person.svc] history reg event #%d: %v", id, err)
	}
}

// NoteRegistration records a change of userlevel before -> after of
// account id when it registers or unregisters it.
func (s *Store) NoteRegistration(id uint32, before, after uint32, justify, why string) error {
	if (before^after)&flags.PersonAcceptedApplication == 0 {
		return nil
	}
	now := s.now().Unix()
	reg := after&flags.PersonAcceptedApplication != 0
	if reg && !s.has(idKey('J', id)) {
		if err := s.db.Set(idKey('J', id), append(u64(nil, uint64(now)), why...), pebble.Sync); err != nil {
			return err
		}
	}
	s.writeRegEvent(id, RegEvent{Time: now, Accepted: reg, Justify: justify, Why: why}, true)
	return nil
}

// MarkRegistered records that account id registered before the upgrade
// (how: the evidence), unless it is known already.
func (s *Store) MarkRegistered(id uint32, how string) error {
	if s.has(idKey('J', id)) {
		return nil
	}
	if err := s.db.Set(idKey('J', id), append(u64(nil, 0), how...), pebble.NoSync); err != nil {
		return err
	}
	s.writeRegEvent(id, RegEvent{Accepted: true, Why: "before the upgrade: " + how}, false)
	return nil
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
	if s.hist == nil {
		return nil, ErrHistoryUnavailable
	}
	return s.hist.RegEvents(id)
}
