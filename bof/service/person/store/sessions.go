// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

// The logins, in $BBSHOME/db/person.db/sessions/, apart from core/: they
// change all the time, are not backed up, and may be dropped at any time
// (everyone logs in again). A backup of core/ put back must not bring back
// logins ended since. Ending logins is synced; the rest is not.
//
//	't' sha256(jwt)       -> a login (Token, JSON)
//	'T' id sha256(jwt)    -> '': the logins of a person
//	'f' id                -> failed logins in a row (Failures, JSON)
//	'w' id                -> when a login was used last (8 bytes, LE)

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync"

	"github.com/cockroachdb/pebble"
)

type Sessions struct {
	db     *pebble.DB
	tokMu  sync.Mutex // a token read and written back, or dropped
	failMu sync.Mutex // the failures of a login read and written back
}

// OpenSessions opens sessions/ in dir.
func OpenSessions(dir string) (*Sessions, error) {
	db, err := openPebble(filepath.Join(dir, "sessions"), sessionsCacheMB, sessionsMemTableSize, 0)
	if err != nil {
		return nil, err
	}
	return &Sessions{db: db}, nil
}

func (s *Sessions) Close() error { return s.db.Close() }

// Token is a login of a person (Lemmy's login_token), kept by the SHA-256
// of the JWT rather than the JWT itself.
type Token struct {
	PersonID  uint32 `json:"person_id"`
	Published int64  `json:"published"`
	LastUsed  int64  `json:"last_used"`
	IP        string `json:"ip,omitempty"`
	UserAgent string `json:"user_agent,omitempty"`
	// BBS: what the password was (a hash of its hashes): a token made
	// before the password changed is no good.
	PasswordFP string `json:"bbs_password_fp"`
}

func tokenKey(hash []byte) []byte { return append([]byte{'t'}, hash...) }

func tokenIndexKey(id uint32, hash []byte) []byte { return append(idKey('T', id), hash...) }

// PutToken keeps t under hash.
func (s *Sessions) PutToken(hash []byte, t *Token) error {
	v, err := json.Marshal(t)
	if err != nil {
		return err
	}
	s.tokMu.Lock()
	defer s.tokMu.Unlock()
	return s.putToken(hash, t.PersonID, t.LastUsed, v)
}

func (s *Sessions) putToken(hash []byte, id uint32, used int64, v []byte) error {
	b := s.db.NewBatch()
	defer b.Close()
	b.Set(tokenKey(hash), v, nil)
	b.Set(tokenIndexKey(id, hash), nil, nil)
	b.Set(idKey('w', id), binary.LittleEndian.AppendUint64(nil, uint64(used)), nil)
	// A login lost in a crash is only logged in again.
	return b.Commit(pebble.NoSync)
}

// GetToken returns the token kept under hash, nil if none.
func (s *Sessions) GetToken(hash []byte) (*Token, error) {
	v, closer, err := s.db.Get(tokenKey(hash))
	if errors.Is(err, pebble.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer closer.Close()
	var t Token
	if err := json.Unmarshal(v, &t); err != nil {
		return nil, err
	}
	return &t, nil
}

// LastUsed returns when person id last used a login (0: never), which stays
// after the login is gone.
func (s *Sessions) LastUsed(id uint32) (int64, error) {
	v, closer, err := s.db.Get(idKey('w', id))
	if errors.Is(err, pebble.ErrNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer closer.Close()
	if len(v) != 8 {
		return 0, nil
	}
	return int64(binary.LittleEndian.Uint64(v)), nil
}

// TouchToken writes when the token under hash was used last (t.LastUsed),
// unless it was dropped meanwhile.
func (s *Sessions) TouchToken(hash []byte, t *Token) error {
	s.tokMu.Lock()
	defer s.tokMu.Unlock()
	cur, err := s.GetToken(hash)
	if err != nil || cur == nil {
		return err
	}
	cur.LastUsed = t.LastUsed
	v, err := json.Marshal(cur)
	if err != nil {
		return err
	}
	return s.putToken(hash, cur.PersonID, cur.LastUsed, v)
}

// DeleteToken drops the token kept under hash.
func (s *Sessions) DeleteToken(hash []byte) error {
	s.tokMu.Lock()
	defer s.tokMu.Unlock()
	t, err := s.GetToken(hash)
	if err != nil || t == nil {
		return err
	}
	b := s.db.NewBatch()
	defer b.Close()
	b.Delete(tokenKey(hash), nil)
	b.Delete(tokenIndexKey(t.PersonID, hash), nil)
	return b.Commit(pebble.Sync)
}

// Tokens returns the tokens of person id, by their hashes.
func (s *Sessions) Tokens(id uint32) (map[string]*Token, error) {
	prefix := idKey('T', id)
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: prefix, UpperBound: prefixEnd(prefix)})
	if err != nil {
		return nil, err
	}
	defer it.Close()
	out := map[string]*Token{}
	for it.First(); it.Valid(); it.Next() {
		hash := append([]byte(nil), it.Key()[len(prefix):]...)
		t, err := s.GetToken(hash)
		if err != nil {
			return nil, err
		}
		if t != nil {
			out[string(hash)] = t
		}
	}
	return out, it.Error()
}

// DeleteTokens drops all the tokens of person id, returning how many.
func (s *Sessions) DeleteTokens(id uint32) (int, error) {
	s.tokMu.Lock()
	defer s.tokMu.Unlock()
	ts, err := s.Tokens(id)
	if err != nil {
		return 0, err
	}
	b := s.db.NewBatch()
	defer b.Close()
	for h := range ts {
		b.Delete(tokenKey([]byte(h)), nil)
		b.Delete(tokenIndexKey(id, []byte(h)), nil)
	}
	return len(ts), b.Commit(pebble.Sync)
}

// ExpireTokens drops the tokens not used since before, returning how many.
func (s *Sessions) ExpireTokens(before int64) (int, error) {
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: []byte{'t'}, UpperBound: []byte{'u'}})
	if err != nil {
		return 0, err
	}
	defer it.Close()
	var old [][]byte
	for it.First(); it.Valid(); it.Next() {
		var t Token
		if json.Unmarshal(it.Value(), &t) == nil && t.LastUsed < before {
			old = append(old, append([]byte(nil), it.Key()[1:]...))
		}
	}
	if err := it.Error(); err != nil {
		return 0, err
	}
	for _, h := range old {
		if err := s.DeleteToken(h); err != nil {
			return 0, err
		}
	}
	return len(old), nil
}

func prefixEnd(p []byte) []byte {
	end := append([]byte(nil), p...)
	for i := len(end) - 1; i >= 0; i-- {
		if end[i]++; end[i] != 0 {
			return end[:i+1]
		}
	}
	return nil
}

// Failures are the failed logins of a person in a row, and until when it
// is locked.
type Failures struct {
	Count int   `json:"count"`
	Until int64 `json:"until,omitempty"`
}

// GetFailures returns the failed logins of person id.
func (s *Sessions) GetFailures(id uint32) (Failures, error) {
	var f Failures
	v, closer, err := s.db.Get(idKey('f', id))
	if errors.Is(err, pebble.ErrNotFound) {
		return f, nil
	}
	if err != nil {
		return f, err
	}
	defer closer.Close()
	if len(v) == 0 || json.Unmarshal(v, &f) != nil {
		return Failures{}, nil
	}
	return f, nil
}

// Attempt counts an attempt to log in to person id before it is checked,
// so that attempts at once cannot pass max; max in a row lock it for
// lockFor seconds. While locked it counts nothing and returns false.
func (s *Sessions) Attempt(id uint32, now int64, max int, lockFor int64) (Failures, bool, error) {
	s.failMu.Lock()
	defer s.failMu.Unlock()
	f, err := s.GetFailures(id)
	if err != nil || f.Until > now {
		return f, false, err
	}
	if f.Count++; f.Count >= max {
		f = Failures{Until: now + lockFor}
	}
	return f, true, s.setFailures(id, f)
}

// SetFailures writes the failed logins of person id (zero: none). Not
// synced: a crash may forget some, and a login that never failed writes
// nothing.
func (s *Sessions) SetFailures(id uint32, f Failures) error {
	s.failMu.Lock()
	defer s.failMu.Unlock()
	return s.setFailures(id, f)
}

func (s *Sessions) setFailures(id uint32, f Failures) error {
	if f == (Failures{}) {
		if old, err := s.GetFailures(id); err != nil || old == (Failures{}) {
			return err
		}
		return s.db.Delete(idKey('f', id), pebble.NoSync)
	}
	v, err := json.Marshal(f)
	if err != nil {
		return err
	}
	return s.db.Set(idKey('f', id), v, pebble.NoSync)
}

// DropAll ends every login (person.svc takes the accounts again: passwords
// may have changed meanwhile).
func (s *Sessions) DropAll() error {
	s.tokMu.Lock()
	defer s.tokMu.Unlock()
	b := s.db.NewBatch()
	defer b.Close()
	for _, p := range []byte("tT") {
		b.DeleteRange([]byte{p}, []byte{p + 1}, nil)
	}
	return b.Commit(pebble.Sync)
}
