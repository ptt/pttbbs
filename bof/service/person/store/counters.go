// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

// The counters of an account (BBS-only), in core/ with the money so that
// a penalty and its fine are one write:
//
//	'b' id -> moderation (JSON): bad posts, violations and their times;
//	          synced
//	'c' id -> activity (JSON): login days, posts, last login and where
//	          from; not synced alone (a crash may lose a few)
//	'w' id -> permissions (JSON: userlevel, role, u_2fa); synced
//
// An account gets them from .PASSWDS the first time they change.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"

	"github.com/cockroachdb/pebble"
)

// Moderation is what moderators did to an account.
type Moderation struct {
	Badpost           int   `json:"badpost"`
	VLCount           int   `json:"vl_count"`
	TimeViolateLaw    int64 `json:"timeviolatelaw,omitempty"`
	TimeRemoveBadpost int64 `json:"timeremovebadpost,omitempty"`
}

// Activity is what an account did.
type Activity struct {
	NumLoginDays int64  `json:"numlogindays"`
	NumPosts     int64  `json:"numposts"`
	LastLogin    int64  `json:"lastlogin,omitempty"`
	LastSeen     int64  `json:"lastseen,omitempty"`
	LastHost     string `json:"lasthost,omitempty"`
}

// Counters are the money, moderation and activity of an account.
type Counters struct {
	Money int64 `json:"money"`
	// What the money was before an Adjust (only in its reply).
	MoneyBefore *int64 `json:"money_before,omitempty"`
	Moderation
	Activity
}

// Adjustment changes counters at once: deltas, then values set (nil:
// unchanged). A debit larger than the balance takes it to 0 with Clamp,
// else changes nothing (ErrInsufficient).
type Adjustment struct {
	Money        int64 `json:"money,omitempty"`
	Clamp        bool  `json:"clamp,omitempty"`
	Badpost      int   `json:"badpost,omitempty"`
	VLCount      int   `json:"vl_count,omitempty"`
	NumPosts     int64 `json:"numposts,omitempty"`
	NumLoginDays int64 `json:"numlogindays,omitempty"`
	Set          struct {
		Money             *int64  `json:"money,omitempty"`
		Badpost           *int    `json:"badpost,omitempty"`
		VLCount           *int    `json:"vl_count,omitempty"`
		NumPosts          *int64  `json:"numposts,omitempty"`
		NumLoginDays      *int64  `json:"numlogindays,omitempty"`
		TimeViolateLaw    *int64  `json:"timeviolatelaw,omitempty"`
		TimeRemoveBadpost *int64  `json:"timeremovebadpost,omitempty"`
		LastLogin         *int64  `json:"lastlogin,omitempty"`
		LastSeen          *int64  `json:"lastseen,omitempty"`
		LastHost          *string `json:"lasthost,omitempty"`
	} `json:"set"`
}

// moneyChanged and moderationChanged tell what must be synced.
func (a *Adjustment) moneyChanged() bool { return a.Money != 0 || a.Set.Money != nil }

func (a *Adjustment) moderationChanged() bool {
	s := &a.Set
	return a.Badpost != 0 || a.VLCount != 0 || s.Badpost != nil || s.VLCount != nil ||
		s.TimeViolateLaw != nil || s.TimeRemoveBadpost != nil
}

func clampInt(v, lo, hi int64) int64 { return min(max(v, lo), hi) }

func getJSON(db *pebble.DB, key []byte, v any) (bool, error) {
	b, closer, err := db.Get(key)
	if errors.Is(err, pebble.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer closer.Close()
	if len(bytes.TrimSpace(b)) == 0 {
		return false, nil
	}
	if err := json.Unmarshal(b, v); err != nil {
		return true, fmt.Errorf("corrupt %q (%dB): %w", key, len(b), err)
	}
	return true, nil
}

// Counters returns the counters of person id; with none kept yet, those
// from (as .PASSWDS has them).
func (s *Store) Counters(id uint32, from *Counters) (*Counters, error) {
	c := Counters{}
	if from != nil {
		c = *from
	}
	m, ok, err := s.Money(id)
	if err != nil {
		return nil, err
	}
	if ok {
		c.Money = m
	}
	if _, err := getJSON(s.db, idKey('b', id), &c.Moderation); err != nil {
		log.Printf("[person.svc] ignore corrupt moderation #%d: %v", id, err)
	}
	if _, err := getJSON(s.db, idKey('c', id), &c.Activity); err != nil {
		log.Printf("[person.svc] ignore corrupt activity #%d: %v", id, err)
	}
	return &c, nil
}

// Adjust changes the counters of person id at once; from gives them if
// none are kept yet.
func (s *Store) Adjust(id uint32, a *Adjustment, from *Counters) (*Counters, error) {
	s.moneyMu.Lock()
	defer s.moneyMu.Unlock()
	c, err := s.Counters(id, from)
	if err != nil {
		return nil, err
	}
	before := c.Money
	c.MoneyBefore = &before
	set := &a.Set
	if set.Money != nil {
		c.Money = *set.Money
	}
	c.Money += a.Money
	if c.Money < 0 {
		if !a.Clamp {
			return nil, ErrInsufficient
		}
		c.Money = 0
	}
	if set.Badpost != nil {
		c.Badpost = *set.Badpost
	}
	c.Badpost = int(clampInt(int64(c.Badpost+a.Badpost), 0, 255))
	if set.VLCount != nil {
		c.VLCount = *set.VLCount
	}
	c.VLCount = int(clampInt(int64(c.VLCount+a.VLCount), 0, 65535))
	if set.NumPosts != nil {
		c.NumPosts = *set.NumPosts
	}
	c.NumPosts = clampInt(c.NumPosts+a.NumPosts, 0, 1<<32-1)
	if set.NumLoginDays != nil {
		c.NumLoginDays = *set.NumLoginDays
	}
	c.NumLoginDays = clampInt(c.NumLoginDays+a.NumLoginDays, 0, 1<<32-1)
	for _, p := range []struct {
		dst *int64
		src *int64
	}{{&c.TimeViolateLaw, set.TimeViolateLaw}, {&c.TimeRemoveBadpost, set.TimeRemoveBadpost},
		{&c.LastLogin, set.LastLogin}, {&c.LastSeen, set.LastSeen}} {
		if p.src != nil {
			*p.dst = *p.src
		}
	}
	if set.LastHost != nil {
		c.LastHost = *set.LastHost
	}

	b := s.db.NewBatch()
	defer b.Close()
	if a.moneyChanged() {
		s.putMoney(b, id, c.Money)
	}
	mv, _ := json.Marshal(c.Moderation)
	av, _ := json.Marshal(c.Activity)
	b.Set(idKey('b', id), mv, nil)
	b.Set(idKey('c', id), av, nil)
	wo := pebble.NoSync
	if a.moneyChanged() || a.moderationChanged() {
		wo = pebble.Sync
	}
	return c, b.Commit(wo)
}

// perms is the 'w' record: the userlevel and the 2FA mode (u_2fa) of an
// account, each nil while not kept yet.
type perms struct {
	Userlevel *uint32 `json:"userlevel,omitempty"`
	Role      *uint32 `json:"bbs_role,omitempty"`
	TwoFA     *uint8  `json:"u_2fa,omitempty"`
}

func (s *Store) perms(id uint32) (perms, error) {
	var p perms
	_, err := getJSON(s.db, idKey('w', id), &p)
	return p, err
}

// Userlevel returns the permissions (userlevel) of person id; with none
// kept yet, from (as .PASSWDS has them).
func (s *Store) Userlevel(id uint32, from uint32) (uint32, error) {
	p, err := s.perms(id)
	if err != nil || p.Userlevel == nil {
		return from, err
	}
	return *p.Userlevel, nil
}

// ChangeUserlevel sets the bits set and clears the bits clear of the
// permissions of person id at once, returning them before and after.
func (s *Store) ChangeUserlevel(id uint32, set, clear, from uint32) (uint32, uint32, error) {
	s.moneyMu.Lock()
	defer s.moneyMu.Unlock()
	p, err := s.perms(id)
	if err != nil {
		return 0, 0, err
	}
	before := from
	if p.Userlevel != nil {
		before = *p.Userlevel
	}
	after := (before | set) &^ clear
	p.Userlevel = &after
	v, _ := json.Marshal(p)
	return before, after, s.db.Set(idKey('w', id), v, pebble.Sync)
}

// ChangeRole sets and clears bits of the BBS-only role of person id at
// once; from is the role if none is kept yet.
func (s *Store) ChangeRole(id uint32, set, clear, from uint32) (uint32, uint32, error) {
	s.moneyMu.Lock()
	defer s.moneyMu.Unlock()
	p, err := s.perms(id)
	if err != nil {
		return 0, 0, err
	}
	before := from
	if p.Role != nil {
		before = *p.Role
	}
	after := (before | set) &^ clear
	p.Role = &after
	v, _ := json.Marshal(p)
	return before, after, s.db.Set(idKey('w', id), v, pebble.Sync)
}

// SetTwoFA sets the 2FA mode (u_2fa) of person id.
func (s *Store) SetTwoFA(id uint32, mode uint8) error {
	s.moneyMu.Lock()
	defer s.moneyMu.Unlock()
	p, err := s.perms(id)
	if err != nil {
		return err
	}
	p.TwoFA = &mode
	v, _ := json.Marshal(p)
	return s.db.Set(idKey('w', id), v, pebble.Sync)
}
