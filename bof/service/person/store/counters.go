// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

// The counters and permissions of an account, clustered under 'p'+id in core/:
//
//	'p' id 'b' -> Moderation (JSON); synced
//	'p' id 'c' -> Activity (JSON); not synced alone
//	'p' id 'w' -> Perms (JSON: userlevel, bbs_role, u_2fa); synced
//
// Missing rows are equivalent to zero values.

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
	Badpost           int   `json:"badpost,omitempty"`
	VLCount           int   `json:"vl_count,omitempty"`
	TimeViolateLaw    int64 `json:"timeviolatelaw,omitempty"`
	TimeRemoveBadpost int64 `json:"timeremovebadpost,omitempty"`
}

// Activity is what an account did.
type Activity struct {
	NumLoginDays int64  `json:"numlogindays,omitempty"`
	NumPosts     int64  `json:"numposts,omitempty"`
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

func (a *Adjustment) moneyChanged() bool { return a.Money != 0 || a.Set.Money != nil }

func (a *Adjustment) moderationChanged() bool {
	s := &a.Set
	return a.Badpost != 0 || a.VLCount != 0 || s.Badpost != nil || s.VLCount != nil ||
		s.TimeViolateLaw != nil || s.TimeRemoveBadpost != nil
}

func (a *Adjustment) activityChanged() bool {
	s := &a.Set
	return a.NumPosts != 0 || a.NumLoginDays != 0 || s.NumPosts != nil ||
		s.NumLoginDays != nil || s.LastLogin != nil || s.LastSeen != nil || s.LastHost != nil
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

// Counters returns the counters of person id.
func (s *Store) Counters(id uint32) (*Counters, error) {
	var c Counters
	m, err := s.Money(id)
	if err != nil {
		return nil, err
	}
	c.Money = m
	if _, err := getJSON(s.db, subKey(id, 'b'), &c.Moderation); err != nil {
		log.Printf("[person.svc] ignore corrupt moderation #%d: %v", id, err)
	}
	if _, err := getJSON(s.db, subKey(id, 'c'), &c.Activity); err != nil {
		log.Printf("[person.svc] ignore corrupt activity #%d: %v", id, err)
	}
	return &c, nil
}

// Adjust changes the counters of person id at once.
func (s *Store) Adjust(id uint32, a *Adjustment) (*Counters, error) {
	s.moneyMu.Lock()
	defer s.moneyMu.Unlock()
	c, err := s.Counters(id)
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
		putMoney(b, id, c.Money)
	}
	if a.moderationChanged() {
		putModeration(b, id, c.Moderation)
	}
	if a.activityChanged() {
		putActivity(b, id, c.Activity)
	}
	wo := pebble.NoSync
	if a.moneyChanged() || a.moderationChanged() {
		wo = pebble.Sync
	}
	return c, b.Commit(wo)
}

func putModeration(b *pebble.Batch, id uint32, m Moderation) {
	if m == (Moderation{}) {
		b.Delete(subKey(id, 'b'), nil)
		return
	}
	v, _ := json.Marshal(m)
	b.Set(subKey(id, 'b'), v, nil)
}

func putActivity(b *pebble.Batch, id uint32, a Activity) {
	if a == (Activity{}) {
		b.Delete(subKey(id, 'c'), nil)
		return
	}
	v, _ := json.Marshal(a)
	b.Set(subKey(id, 'c'), v, nil)
}

func putPerms(b *pebble.Batch, id uint32, p Perms) {
	if p == (Perms{}) {
		b.Delete(subKey(id, 'w'), nil)
		return
	}
	v, _ := json.Marshal(p)
	b.Set(subKey(id, 'w'), v, nil)
}

// Perms returns the permissions, role, and 2FA mode of person id.
func (s *Store) Perms(id uint32) (Perms, error) {
	var p Perms
	_, err := getJSON(s.db, subKey(id, 'w'), &p)
	return p, err
}

// Userlevel returns the permissions (userlevel) of person id.
func (s *Store) Userlevel(id uint32) (uint32, error) {
	p, err := s.Perms(id)
	return p.Userlevel, err
}

// ChangeUserlevel sets and clears bits of the permissions of person id at once.
func (s *Store) ChangeUserlevel(id uint32, set, clear uint32) (uint32, uint32, error) {
	s.moneyMu.Lock()
	defer s.moneyMu.Unlock()
	p, err := s.Perms(id)
	if err != nil {
		return 0, 0, err
	}
	before := p.Userlevel
	after := (before | set) &^ clear
	p.Userlevel = after
	b := s.db.NewBatch()
	defer b.Close()
	putPerms(b, id, p)
	return before, after, b.Commit(pebble.Sync)
}

// ChangeRole sets and clears bits of the BBS-only role of person id at once.
func (s *Store) ChangeRole(id uint32, set, clear uint32) (uint32, uint32, error) {
	s.moneyMu.Lock()
	defer s.moneyMu.Unlock()
	p, err := s.Perms(id)
	if err != nil {
		return 0, 0, err
	}
	before := p.Role
	after := (before | set) &^ clear
	p.Role = after
	b := s.db.NewBatch()
	defer b.Close()
	putPerms(b, id, p)
	return before, after, b.Commit(pebble.Sync)
}

// SetTwoFA sets the 2FA mode (u_2fa) of person id.
func (s *Store) SetTwoFA(id uint32, mode uint8) error {
	s.moneyMu.Lock()
	defer s.moneyMu.Unlock()
	p, err := s.Perms(id)
	if err != nil {
		return err
	}
	p.TwoFA = mode
	b := s.db.NewBatch()
	defer b.Close()
	putPerms(b, id, p)
	return b.Commit(pebble.Sync)
}

// Auth returns the password hashes of person id.
func (s *Store) Auth(id uint32) (Auth, error) {
	var a Auth
	_, err := getJSON(s.db, subKey(id, 'a'), &a)
	return a, err
}

func putAuth(b *pebble.Batch, id uint32, a Auth) {
	if len(a.FHash) == 0 && len(a.BHash) == 0 {
		b.Delete(subKey(id, 'a'), nil)
		return
	}
	v, _ := json.Marshal(a)
	b.Set(subKey(id, 'a'), v, nil)
}

// SetAuth writes the password hashes of person id.
func (s *Store) SetAuth(id uint32, a Auth) error {
	b := s.db.NewBatch()
	defer b.Close()
	putAuth(b, id, a)
	return b.Commit(pebble.Sync)
}
