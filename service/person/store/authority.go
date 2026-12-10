// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

// Whether person.svc keeps the accounts (the SHM variable person_svc):
//
//	'A' -> 1 while it does
//
// Its records are the accounts (.PASSWDS is no longer written), so they are
// kept whatever the flag does.

import (
	"errors"

	"github.com/cockroachdb/pebble"
)

// Authority tells whether person.svc kept the accounts when last seen.
func (s *Store) Authority() (bool, error) {
	_, closer, err := s.db.Get([]byte{'A'})
	if errors.Is(err, pebble.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	closer.Close()
	return true, nil
}

// SetAuthority records whether person.svc keeps the accounts.
func (s *Store) SetAuthority(on bool) error {
	if !on {
		return s.db.Delete([]byte{'A'}, pebble.Sync)
	}
	return s.db.Set([]byte{'A'}, []byte{1}, pebble.Sync)
}
