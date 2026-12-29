// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

// How accounts verified themselves (what regmaild kept as verifydb), in
// core/:
//
//	'V' id (u32 BE) method (u32 BE) -> time (u64 BE) + key: one key a
//	                                   method, e.g. an email or a phone
//	'W' method (u32 BE) key 0 id    -> (none): who verified key
//
// BBS-only: Lemmy has no record of verifications (only its email, see
// emails.go); Discourse keeps user_emails, but not phones.

import (
	"encoding/binary"
	"errors"
	"strings"

	"github.com/cockroachdb/pebble"
)

// The methods (VMETHOD_* of mbbsd).
const (
	MethodEmail = 1
	MethodSMS   = 2
)

// Verification is a key account Person verified by Method at Time.
type Verification struct {
	Person  uint32 `json:"person"`
	Method  uint32 `json:"method"`
	Key     string `json:"key"`
	Time    int64  `json:"time"`
	Deleted bool   `json:"deleted,omitempty"` // the account, in VerifiedBy
}

var ErrBadVerification = errors.New("invalid_body_field")

func verKey(id, method uint32) []byte { return u32(idKey('V', id), method) }

func verByPrefix(method uint32, key string) []byte {
	return append(append(u32([]byte{'W'}, method), key...), 0)
}

func badVerifyKey(key string) bool {
	return strings.ContainsAny(key, "\x00 \t\r\n") || len(key) > 160
}

// setVerification writes into b that id verified key by method at t (key
// "": forgets it); s.mu is held.
func (s *Store) setVerification(b *pebble.Batch, id, method uint32, key string, t int64) error {
	if id == 0 || method == 0 || badVerifyKey(key) {
		return ErrBadVerification
	}
	if v, closer, err := s.db.Get(verKey(id, method)); err == nil {
		if len(v) >= 8 {
			b.Delete(u32(verByPrefix(method, string(v[8:])), id), nil)
		}
		closer.Close()
	} else if !errors.Is(err, pebble.ErrNotFound) {
		return err
	}
	if key == "" {
		return b.Delete(verKey(id, method), nil)
	}
	if t == 0 {
		t = s.now().Unix()
	}
	b.Set(verKey(id, method), append(u64(nil, uint64(t)), key...), nil)
	return b.Set(u32(verByPrefix(method, key), id), nil, nil)
}

// SetVerification records that account id verified key by method at t (0:
// now), replacing the key it had; key "" forgets it.
func (s *Store) SetVerification(id, method uint32, key string, t int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.db.NewBatch()
	defer b.Close()
	if err := s.setVerification(b, id, method, key, t); err != nil {
		return err
	}
	return b.Commit(pebble.Sync)
}

// Verifications are what account id verified, by method.
func (s *Store) Verifications(id uint32) ([]Verification, error) {
	prefix := idKey('V', id)
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: prefix, UpperBound: prefixEnd(prefix)})
	if err != nil {
		return nil, err
	}
	defer it.Close()
	out := []Verification{}
	for it.First(); it.Valid(); it.Next() {
		k, v := it.Key(), it.Value()
		if len(k) != 9 || len(v) < 8 {
			continue
		}
		out = append(out, Verification{Person: id, Method: binary.BigEndian.Uint32(k[5:]),
			Time: int64(binary.BigEndian.Uint64(v)), Key: string(v[8:])})
	}
	return out, it.Error()
}

// VerifiedBy are the accounts that verified key by method, deleted ones
// told.
func (s *Store) VerifiedBy(method uint32, key string) ([]Verification, error) {
	if badVerifyKey(key) || key == "" {
		return nil, ErrBadVerification
	}
	prefix := verByPrefix(method, key)
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: prefix, UpperBound: prefixEnd(prefix)})
	if err != nil {
		return nil, err
	}
	defer it.Close()
	var ids []uint32
	for it.First(); it.Valid(); it.Next() {
		if k := it.Key(); len(k) == len(prefix)+4 {
			ids = append(ids, binary.BigEndian.Uint32(k[len(prefix):]))
		}
	}
	if err := it.Error(); err != nil {
		return nil, err
	}
	out := []Verification{}
	for _, id := range ids {
		v := Verification{Person: id, Method: method, Key: key}
		if val, closer, err := s.db.Get(verKey(id, method)); err == nil {
			if len(val) >= 8 {
				v.Time = int64(binary.BigEndian.Uint64(val))
			}
			closer.Close()
		}
		if p, err := s.Get(id); err != nil || p.Deleted != 0 {
			v.Deleted = true
		}
		out = append(out, v)
	}
	return out, nil
}

// ImportEmail records, from regmaild's emaildb, that account id (0: one
// that cannot be told any more) verified email: the first one keeps it,
// others share it as before, and nobody new may take it.
func (s *Store) ImportEmail(email string, id uint32) (bool, error) {
	norm := NormalizeEmail(email)
	if norm == "" {
		return false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.db.NewBatch()
	defer b.Close()
	_, found, err := s.EmailOwner(norm)
	if err != nil {
		return false, err
	}
	if !found {
		b.Set(emailKey(norm), u64(u32(nil, id), uint64(s.now().Unix())), nil)
	}
	if id != 0 {
		s.addUser(b, norm, id, s.now().Unix())
	}
	return !found, b.Commit(pebble.NoSync)
}

// ImportVerification records a verification from regmaild's verifydb,
// unless account id has one by method already.
func (s *Store) ImportVerification(id, method uint32, key string, t int64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.has(verKey(id, method)) {
		return false, nil
	}
	b := s.db.NewBatch()
	defer b.Close()
	if err := s.setVerification(b, id, method, key, t); err != nil {
		return false, err
	}
	return true, b.Commit(pebble.NoSync)
}
