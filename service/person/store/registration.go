// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

// The registration of an account, in core/:
//
//	'r' id -> registration (JSON): email (Lemmy's local_user.email) and the
//	          BBS-only verification: justify, real name, address, career,
//	          user agreement version; synced
//
// An account gets it from .PASSWDS the first time it changes. Accepting or
// rejecting a registration changes it and the permissions in one write.

import (
	"encoding/json"
	"errors"

	"github.com/cockroachdb/pebble"
)

// Text is a string as the BBS keeps it (Big5), in JSON as a string with
// each byte a rune: ASCII stays readable and nothing is lost.
type Text []byte

func (t Text) MarshalJSON() ([]byte, error) {
	r := make([]rune, len(t))
	for i, b := range t {
		r[i] = rune(b)
	}
	return json.Marshal(string(r))
}

func (t *Text) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	out := make([]byte, 0, len(s))
	for _, r := range s {
		if r > 0xff {
			return errors.New("invalid_body_field")
		}
		out = append(out, byte(r))
	}
	*t = out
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

// Registration returns the registration of person id; with none kept yet,
// from (as .PASSWDS has it).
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
	if c.Email != nil && c.EmailVerified {
		s.mu.Lock()
		defer s.mu.Unlock()
		if err := s.useEmail(b, string(*c.Email), id); err != nil {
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
	return r, before, after, b.Commit(pebble.Sync)
}
