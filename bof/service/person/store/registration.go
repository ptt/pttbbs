// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

// Registration data of an account, clustered under 'p'+id+'r' in core/ (JSON).

import (
	"encoding/json"
	"unicode/utf8"

	"bof/lib/wire"

	"github.com/cockroachdb/pebble"
)

// Text is a string of an account in UTF-8, here, in JSON and on the wire
// (svcmsg), with SGR 66 and escapes (bof/lib/svctext) for what the BBS has
// beyond text.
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
	Email     Text  `json:"email,omitempty"`
	Justify   Text  `json:"bbs_justify,omitempty"`
	Realname  Text  `json:"bbs_realname,omitempty"`
	Address   Text  `json:"bbs_address,omitempty"`
	Career    Text  `json:"bbs_career,omitempty"`
	UAVersion uint8 `json:"bbs_ua_version,omitempty"`
}

func (r *Registration) isZero() bool {
	return len(r.Email) == 0 && len(r.Justify) == 0 && len(r.Realname) == 0 &&
		len(r.Address) == 0 && len(r.Career) == 0 && r.UAVersion == 0
}

func putRegistration(b *pebble.Batch, id uint32, r *Registration) {
	if r == nil || r.isZero() {
		b.Delete(subKey(id, 'r'), nil)
		return
	}
	v, _ := json.Marshal(r)
	b.Set(subKey(id, 'r'), v, nil)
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

// Registration returns the registration of person id.
func (s *Store) Registration(id uint32) (*Registration, error) {
	var r Registration
	if _, err := getJSON(s.db, subKey(id, 'r'), &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// ChangeRegistration changes the registration and the permissions of
// person id in one write.
func (s *Store) ChangeRegistration(id uint32, c *RegistrationChange) (*Registration, uint32, uint32, error) {
	s.moneyMu.Lock()
	defer s.moneyMu.Unlock()
	r, err := s.Registration(id)
	if err != nil {
		return nil, 0, 0, err
	}
	p, err := s.Perms(id)
	if err != nil {
		return nil, 0, 0, err
	}
	before := p.Userlevel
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
	putRegistration(b, id, r)
	if c.Set|c.Clear != 0 {
		p.Userlevel = after
		putPerms(b, id, p)
	}
	if err := b.Commit(pebble.Sync); err != nil {
		return nil, 0, 0, err
	}
	if ev != nil {
		s.writeEmailEvent(id, *ev)
	}
	return r, before, after, nil
}
