// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

// The emails verified by accounts, in core/:
//
//	'e' email               -> id (u32 BE) + first used (u64 BE): who
//	                           verified it first; id 0: blocked (banemail,
//	                           or of an account deleted)
//	'F' email 0 id (u32 BE) -> first used (u64 BE): each account that
//	                           verified it
//	'm' id (u32 BE) email   -> (none): the emails of id
//	'q' id time(u64) seq(u32) -> verification or unlock event (JSON EmailEvent)
//	'E'                     -> when the accounts kept before were read
//	                           for their emails (u64 BE)
//
// An email (normalized, NormalizeEmail) serves at most EmailMaxAccounts
// accounts, for good: they may set it again, no others may once that many
// verified it, and none at all once it is blocked. Lemmy and Discourse
// allow one account an email and free it with the account; Reddit any.

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync/atomic"

	"github.com/cockroachdb/pebble"
)

var (
	ErrEmailTaken   = errors.New("email_already_exists")
	ErrEmailBlocked = errors.New("bbs_email_blocked")
)

// NormalizeEmail is email as kept: lower case, and of Gmail without dots
// and +tags (what Gmail delivers to the same mailbox); "" if not an email.
func NormalizeEmail(email string) string {
	e := strings.ToLower(strings.TrimSpace(email))
	at := strings.LastIndexByte(e, '@')
	if at <= 0 || at == len(e)-1 || strings.ContainsAny(e, " \t\r\n") {
		return ""
	}
	local, domain := e[:at], e[at+1:]
	if domain == "gmail.com" || domain == "googlemail.com" {
		if i := strings.IndexByte(local, '+'); i >= 0 {
			local = local[:i]
		}
		local, domain = strings.ReplaceAll(local, ".", ""), "gmail.com"
		if local == "" {
			return ""
		}
	}
	return local + "@" + domain
}

func emailKey(norm string) []byte { return append([]byte{'e'}, norm...) }

func usersPrefix(norm string) []byte { return append(append([]byte{'F'}, norm...), 0) }

func mineKey(id uint32, norm string) []byte { return append(idKey('m', id), norm...) }

// EmailOwner is who verified email first (0: blocked); found false if
// nobody did.
func (s *Store) EmailOwner(email string) (id uint32, found bool, err error) {
	norm := NormalizeEmail(email)
	if norm == "" {
		return 0, false, nil
	}
	v, closer, err := s.db.Get(emailKey(norm))
	if errors.Is(err, pebble.ErrNotFound) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	defer closer.Close()
	if len(v) < 4 {
		return 0, true, nil
	}
	return binary.BigEndian.Uint32(v), true, nil
}

// EmailUse is an account that verified an email, and when first.
type EmailUse struct {
	ID   uint32 `json:"person_id"`
	Time int64  `json:"time"`
}

// EmailUsers are the accounts that verified email (normalized), oldest
// first.
func (s *Store) EmailUsers(email string) ([]EmailUse, error) {
	norm := NormalizeEmail(email)
	if norm == "" {
		return nil, nil
	}
	prefix := usersPrefix(norm)
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: prefix, UpperBound: prefixEnd(prefix)})
	if err != nil {
		return nil, err
	}
	defer it.Close()
	var out []EmailUse
	for it.First(); it.Valid(); it.Next() {
		k, v := it.Key(), it.Value()
		if len(k) != len(prefix)+4 || len(v) != 8 {
			continue
		}
		out = append(out, EmailUse{ID: binary.BigEndian.Uint32(k[len(prefix):]),
			Time: int64(binary.BigEndian.Uint64(v))})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time < out[j].Time })
	return out, it.Error()
}

func (s *Store) maxAccounts() int { return max(s.EmailMaxAccounts, 1) }

// EmailAvailable tells whether account id (0: a new one) may verify email.
func (s *Store) EmailAvailable(email string, id uint32) error {
	norm := NormalizeEmail(email)
	if norm == "" {
		return nil
	}
	if id != 0 && s.has(mineKey(id, norm)) {
		return nil // its own (or shared before the backfill)
	}
	owner, found, err := s.EmailOwner(norm)
	if err != nil || !found {
		return err
	}
	if owner == 0 {
		return ErrEmailBlocked
	}
	users, err := s.EmailUsers(norm)
	if err != nil {
		return err
	}
	if len(users) >= s.maxAccounts() {
		return ErrEmailTaken
	}
	return nil
}

func (s *Store) has(key []byte) bool {
	_, closer, err := s.db.Get(key)
	if err == nil {
		closer.Close()
	}
	return err == nil
}

// addUser writes into b that account id (not 0) verified norm at t.
func (s *Store) addUser(b *pebble.Batch, norm string, id uint32, t int64) {
	b.Set(u32(usersPrefix(norm), id), u64(nil, uint64(t)), nil)
	b.Set(mineKey(id, norm), nil, nil)
}

// EmailEvent records one email verification or account unlock.
type EmailEvent struct {
	Time  int64  `json:"time"`
	Email string `json:"email"`
	Kind  string `json:"kind,omitempty"`
}

var emailEvtSeq atomic.Uint32

func (s *Store) putEmailEvent(b *pebble.Batch, id uint32, e EmailEvent) {
	k := u32(u64(idKey('q', id), uint64(e.Time)), emailEvtSeq.Add(1))
	v, _ := json.Marshal(e)
	b.Set(k, v, nil)
}

// RecordEmailEvent appends an email verification or unlock event for id.
func (s *Store) RecordEmailEvent(id uint32, email, kind string) error {
	if id == 0 {
		return nil
	}
	norm := NormalizeEmail(email)
	if norm == "" {
		norm = strings.TrimSpace(email)
	}
	b := s.db.NewBatch()
	defer b.Close()
	s.putEmailEvent(b, id, EmailEvent{Time: s.now().Unix(), Email: norm, Kind: kind})
	return b.Commit(pebble.Sync)
}

// EmailEvents returns the email verification/unlock events of id, oldest first.
func (s *Store) EmailEvents(id uint32) ([]EmailEvent, error) {
	prefix := idKey('q', id)
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: prefix, UpperBound: idKey('q', id+1)})
	if err != nil {
		return nil, err
	}
	defer it.Close()
	var out []EmailEvent
	for it.First(); it.Valid(); it.Next() {
		var e EmailEvent
		if len(it.Key()) == len(prefix)+12 && json.Unmarshal(it.Value(), &e) == nil {
			out = append(out, e)
		}
	}
	return out, it.Error()
}

// useEmail writes into b that id verified email, if new; s.mu is held.
func (s *Store) useEmail(b *pebble.Batch, email string, id uint32) error {
	norm := NormalizeEmail(email)
	if norm == "" {
		return nil
	}
	if err := s.EmailAvailable(norm, id); err != nil {
		return err
	}
	now := s.now().Unix()
	if id != 0 {
		s.putEmailEvent(b, id, EmailEvent{Time: now, Email: norm, Kind: "verify"})
	}
	if id != 0 && s.has(mineKey(id, norm)) {
		return nil
	}
	if _, found, err := s.EmailOwner(norm); err != nil {
		return err
	} else if !found {
		if err := b.Set(emailKey(norm), u64(u32(nil, id), uint64(now)), nil); err != nil {
			return err
		}
	}
	if id != 0 {
		s.addUser(b, norm, id, now)
	}
	return nil
}

// UseEmail records that account id verified email (ErrEmailTaken or
// ErrEmailBlocked if it may not).
func (s *Store) UseEmail(email string, id uint32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.db.NewBatch()
	defer b.Close()
	if err := s.useEmail(b, email, id); err != nil {
		return err
	}
	return b.Commit(pebble.Sync)
}

// blockEmailsOf writes into b that the emails of account id are blocked
// (it was deleted): those that verified them keep them, nobody new.
func (s *Store) blockEmailsOf(b *pebble.Batch, id uint32) error {
	emails, err := s.Emails(id)
	if err != nil {
		return err
	}
	for _, norm := range emails {
		b.Set(emailKey(norm), u64(u32(nil, 0), uint64(s.now().Unix())), nil)
	}
	return nil
}

// BlockEmails keeps the emails from being verified, but those verified
// already; it returns how many were new.
func (s *Store) BlockEmails(emails []string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.db.NewBatch()
	defer b.Close()
	n := 0
	for _, e := range emails {
		norm := NormalizeEmail(e)
		if norm == "" {
			continue
		}
		if _, found, err := s.EmailOwner(norm); err != nil {
			return 0, err
		} else if found {
			continue
		}
		b.Set(emailKey(norm), u64(u32(nil, 0), uint64(s.now().Unix())), nil)
		n++
	}
	return n, b.Commit(pebble.Sync)
}

// Emails are the emails account id verified.
func (s *Store) Emails(id uint32) ([]string, error) {
	prefix := idKey('m', id)
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: prefix, UpperBound: prefixEnd(prefix)})
	if err != nil {
		return nil, err
	}
	defer it.Close()
	var out []string
	for it.First(); it.Valid(); it.Next() {
		out = append(out, string(it.Key()[len(prefix):]))
	}
	return out, it.Error()
}

// EmailFirstUse is an email verified by an account and when it was first used.
type EmailFirstUse struct {
	Email string `json:"email"`
	Time  int64  `json:"time"`
}

// EmailsWithTime returns all emails verified by id with their first-used time
// from the 'F' index, newest first.
func (s *Store) EmailsWithTime(id uint32) ([]EmailFirstUse, error) {
	emails, err := s.Emails(id)
	if err != nil {
		return nil, err
	}
	out := make([]EmailFirstUse, 0, len(emails))
	for _, norm := range emails {
		var t int64
		v, closer, err := s.db.Get(u32(usersPrefix(norm), id))
		if err == nil {
			if len(v) == 8 {
				t = int64(binary.BigEndian.Uint64(v))
			}
			closer.Close()
		} else if !errors.Is(err, pebble.ErrNotFound) {
			return nil, err
		}
		out = append(out, EmailFirstUse{Email: norm, Time: t})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Time != out[j].Time {
			return out[i].Time > out[j].Time
		}
		return out[i].Email < out[j].Email
	})
	return out, nil
}

// EmailsBackfilled tells whether the accounts kept before were read for
// their emails (BackfillEmails).
func (s *Store) EmailsBackfilled() (bool, error) {
	_, closer, err := s.db.Get([]byte{'E'})
	if errors.Is(err, pebble.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	closer.Close()
	return true, nil
}

// BackfillEmails records the email of each account from each(), in order
// of person ID: the first to have one keeps it, those after share it (as
// they did before) but nobody new may take it. Then EmailsBackfilled.
func (s *Store) BackfillEmails(each func(fn func(id uint32, email string))) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.db.NewBatch()
	n := 0
	var err error
	seen := map[string]bool{}
	each(func(id uint32, email string) {
		norm := NormalizeEmail(email)
		if err != nil || norm == "" {
			return
		}
		if !seen[norm] {
			seen[norm] = true
			if _, found, e := s.EmailOwner(norm); e != nil {
				err = e
				return
			} else if !found {
				b.Set(emailKey(norm), u64(u32(nil, id), uint64(s.now().Unix())), nil)
				n++
			}
		}
		s.addUser(b, norm, id, s.now().Unix())
		if b.Len() > 4<<20 {
			if err = b.Commit(pebble.NoSync); err == nil {
				b.Close()
				b = s.db.NewBatch()
			}
		}
	})
	defer b.Close()
	if err != nil {
		return 0, err
	}
	b.Set([]byte{'E'}, u64(nil, uint64(s.now().Unix())), nil)
	return n, b.Commit(pebble.Sync)
}
