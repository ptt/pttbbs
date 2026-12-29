// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

// Per-person block list (Lemmy's person_block), stored in core/ under:
//
//	'B' id(u32 BE) -> packed u32 BE target person IDs

import (
	"encoding/binary"
	"errors"

	"github.com/cockroachdb/pebble"
)

func blockKey(id uint32) []byte {
	k := make([]byte, 5)
	k[0] = 'B'
	binary.BigEndian.PutUint32(k[1:], id)
	return k
}

func decodeBlockIDs(val []byte) []uint32 {
	n := len(val) / 4
	out := make([]uint32, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, binary.BigEndian.Uint32(val[i*4:]))
	}
	return out
}

func (s *Store) readBlockIDs(id uint32) ([]uint32, error) {
	val, closer, err := s.db.Get(blockKey(id))
	if err == nil {
		defer closer.Close()
		return decodeBlockIDs(val), nil
	}
	if !errors.Is(err, pebble.ErrNotFound) {
		return nil, err
	}
	// Migrate smoothly from the old colliding 'b' prefix (binary u32s, not JSON '{').
	old, oldCloser, oldErr := s.db.Get(idKey('b', id))
	if oldErr != nil {
		if errors.Is(oldErr, pebble.ErrNotFound) {
			return nil, nil
		}
		return nil, oldErr
	}
	defer oldCloser.Close()
	if len(old) > 0 && len(old)%4 == 0 && old[0] != '{' {
		return decodeBlockIDs(old), nil
	}
	return nil, nil
}

// Blocks returns the persons blocked by id.
func (s *Store) Blocks(id uint32) ([]Person, error) {
	ids, err := s.readBlockIDs(id)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	out := make([]Person, 0, len(ids))
	for _, tid := range ids {
		p, err := s.Get(tid)
		if err != nil || p.Deleted != 0 {
			continue
		}
		out = append(out, *p)
	}
	return out, nil
}

// SetBlock adds or removes target from id's block list and returns target.
func (s *Store) SetBlock(id, target uint32, block bool) (Person, error) {
	if id == 0 || target == 0 || id == target {
		return Person{}, errors.New("invalid_body_field")
	}
	if _, err := s.Get(id); err != nil {
		return Person{}, err
	}
	tp, err := s.Get(target)
	if err != nil {
		return Person{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	ids, err := s.readBlockIDs(id)
	if err != nil {
		return Person{}, err
	}
	next := make([]uint32, 0, len(ids)+1)
	found := false
	for _, x := range ids {
		if x == target {
			found = true
			if !block {
				continue
			}
		}
		next = append(next, x)
	}
	if block && !found {
		next = append(next, target)
	}
	if len(next) == 0 {
		if err := s.db.Delete(blockKey(id), pebble.Sync); err != nil {
			return Person{}, err
		}
		return *tp, nil
	}
	buf := make([]byte, len(next)*4)
	for i, x := range next {
		binary.BigEndian.PutUint32(buf[i*4:], x)
	}
	if err := s.db.Set(blockKey(id), buf, pebble.Sync); err != nil {
		return Person{}, err
	}
	return *tp, nil
}
