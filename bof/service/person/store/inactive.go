// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"encoding/binary"
	"errors"

	"github.com/cockroachdb/pebble"
)

// 'U' id -> when account id was last unlocked (u64 BE): an inactive account
// is active again from then, by a code to its email or by a sysop.

// ImportedAt is when .PASSWDS was imported (0: not yet).
func (s *Store) ImportedAt() (int64, error) {
	v, closer, err := s.db.Get([]byte{'I'})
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
	return int64(binary.BigEndian.Uint64(v)), nil
}

// Unlocked is when account id was last unlocked (0: never).
func (s *Store) Unlocked(id uint32) (int64, error) {
	v, closer, err := s.db.Get(idKey('U', id))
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
	return int64(binary.BigEndian.Uint64(v)), nil
}

// SetUnlocked records that account id was unlocked at t.
func (s *Store) SetUnlocked(id uint32, t int64) error {
	return s.db.Set(idKey('U', id), u64(nil, uint64(t)), pebble.Sync)
}
