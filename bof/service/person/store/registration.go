// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

// The registration of an account, in core/:
//
//	'r' id -> registration (JSON): email (Lemmy's local_user.email) and the
//	          BBS-only verification: justify, real name, address, career,
//	          user agreement version; synced
//
// It is what counts: the record of the BBS ('l') has a copy in its encoding, cut to
// its fields. Accepting or rejecting a registration changes it and the permissions in one write.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"unicode/utf8"

	"bof/lib/wire"

	"github.com/cockroachdb/pebble"
)

// Text is a string of an account in UTF-8, here, in JSON and on the wire
// (svcmsg), with SGR 66 and escapes (bof/lib/svctext) for what the BBS has
// beyond text. Only the record of the BBS ('l') has it in another encoding.
type Text []byte

func (t Text) MarshalWire() []byte { return t }

func (t *Text) UnmarshalWire(b []byte) error {
	if !utf8.Valid(b) {
		return wire.ErrField
	}
	*t = append(Text{}, b...)
	return nil
}

func (t Text) MarshalJSON() ([]byte, error) { return json.Marshal(string(t)) }

func (t *Text) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	*t = Text(s)
	return nil
}

// Registration is what an account gave and was verified with.
type Registration struct {
	Email     Text  `json:"email"`
	Justify   Text  `json:"bbs_justify"`
	Realname  Text  `json:"bbs_realname"`
	Address   Text  `json:"bbs_address"`
	Career    Text  `json:"bbs_career"`
	UAVersion uint8 `json:"bbs_ua_version"`
}

// RegistrationChange sets the fields not nil, and the permission bits Set
// and Clear, at once.
type RegistrationChange struct {
	Email     *Text  `json:"email,omitempty"`
	Justify   *Text  `json:"bbs_justify,omitempty"`
	Realname  *Text  `json:"bbs_realname,omitempty"`
	Address   *Text  `json:"bbs_address,omitempty"`
	Career    *Text  `json:"bbs_career,omitempty"`
	UAVersion *uint8 `json:"bbs_ua_version,omitempty"`
	Set       uint32 `json:"set,omitempty"`
	Clear     uint32 `json:"clear,omitempty"`
	// The Email was verified (sent a code, or set by an admin): it becomes
	// the account's for good, and must not be another's (emails.go).
	EmailVerified bool `json:"bbs_email_verified,omitempty"`
}

func (c *RegistrationChange) apply(r *Registration) {
	for _, f := range []struct {
		v   *Text
		dst *Text
	}{{c.Email, &r.Email}, {c.Justify, &r.Justify}, {c.Realname, &r.Realname},
		{c.Address, &r.Address}, {c.Career, &r.Career}} {
		if f.v != nil {
			*f.dst = append(Text{}, *f.v...)
		}
	}
	if c.UAVersion != nil {
		r.UAVersion = *c.UAVersion
	}
}

// PutTexts keeps the registration and the settings of a new person id, not
// synced: its record comes after them.
func (s *Store) PutTexts(id uint32, r *Registration, st *Settings) error {
	b := s.db.NewBatch()
	defer b.Close()
	putTexts(b, id, r, st)
	return b.Commit(pebble.NoSync)
}

func putTexts(b *pebble.Batch, id uint32, r *Registration, st *Settings) {
	v, _ := json.Marshal(r)
	b.Set(idKey('r', id), v, nil)
	v, _ = json.Marshal(st)
	b.Set(idKey('o', id), v, nil)
}

// Texts reads the registration and the settings of person id over what its
// record says (r and st).
func (s *Store) Texts(id uint32, r *Registration, st *Settings) error {
	if _, err := getJSON(s.db, idKey('r', id), r); err != nil {
		return err
	}
	_, err := getJSON(s.db, idKey('o', id), st)
	return err
}

// TextScan is Texts for many persons, in order of ID.
type TextScan struct{ r, o *pebble.Iterator }

func (s *Store) TextScan(from uint32) (*TextScan, error) {
	open := func(k byte) (*pebble.Iterator, error) {
		it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: idKey(k, from), UpperBound: []byte{k + 1}})
		if err == nil {
			it.First()
		}
		return it, err
	}
	r, err := open('r')
	if err != nil {
		return nil, err
	}
	o, err := open('o')
	if err != nil {
		r.Close()
		return nil, err
	}
	return &TextScan{r, o}, nil
}

func (t *TextScan) Texts(id uint32, r *Registration, st *Settings) error {
	for _, f := range []struct {
		it *pebble.Iterator
		k  []byte
		v  any
	}{{t.r, idKey('r', id), r}, {t.o, idKey('o', id), st}} {
		for f.it.Valid() && bytes.Compare(f.it.Key(), f.k) < 0 {
			f.it.Next()
		}
		if f.it.Valid() && bytes.Equal(f.it.Key(), f.k) {
			if err := json.Unmarshal(f.it.Value(), f.v); err != nil {
				return fmt.Errorf("%c of #%d: %w", f.k[0], id, err)
			}
		}
		if err := f.it.Error(); err != nil {
			return err
		}
	}
	return nil
}

func (t *TextScan) Close() {
	t.r.Close()
	t.o.Close()
}

// Registration returns the registration of person id; with none kept,
// from (of its record).
func (s *Store) Registration(id uint32, from *Registration) (*Registration, error) {
	r := Registration{}
	if from != nil {
		r = *from
	}
	if _, err := getJSON(s.db, idKey('r', id), &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// ChangeRegistration changes the registration and the permissions of
// person id in one write; from and level give them if none are kept yet.
// It returns the registration and the permissions before and after.
func (s *Store) ChangeRegistration(id uint32, c *RegistrationChange, from *Registration,
	level uint32) (*Registration, uint32, uint32, error) {
	s.moneyMu.Lock()
	defer s.moneyMu.Unlock()
	r, err := s.Registration(id, from)
	if err != nil {
		return nil, 0, 0, err
	}
	p, err := s.perms(id)
	if err != nil {
		return nil, 0, 0, err
	}
	before := level
	if p.Userlevel != nil {
		before = *p.Userlevel
	}
	after := (before | c.Set) &^ c.Clear
	c.apply(r)
	b := s.db.NewBatch()
	defer b.Close()
	var ev *EmailEvent
	if c.Email != nil && c.EmailVerified {
		s.mu.Lock()
		defer s.mu.Unlock()
		if ev, err = s.useEmail(b, string(*c.Email), id); err != nil {
			return nil, 0, 0, err
		}
	}
	v, _ := json.Marshal(r)
	b.Set(idKey('r', id), v, nil)
	if c.Set|c.Clear != 0 {
		p.Userlevel = &after
		w, _ := json.Marshal(p)
		b.Set(idKey('w', id), w, nil)
	}
	if err := b.Commit(pebble.Sync); err != nil {
		return nil, 0, 0, err
	}
	if ev != nil {
		s.writeEmailEvent(id, *ev)
	}
	return r, before, after, nil
}
