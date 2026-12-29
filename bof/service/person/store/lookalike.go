// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

// Names that look alike, in core/:
//
//	'K' skeleton 0 id (u32 BE) -> (none): a name id has or had
//	'k'                        -> when the names kept before were indexed
//	                              (u64 BE)
//
// A name that looks like one another account has or had is not given:
// people registered look-alike IDs to pass as others (the check of
// regmaild, which only knew the accounts of the moment).

import (
	"encoding/binary"
	"errors"
	"strings"

	"github.com/cockroachdb/pebble"
)

// ErrNameAmbiguous is also ErrNameTaken, for callers that do not tell.
var ErrNameAmbiguous error = ambiguousError{}

type ambiguousError struct{}

func (ambiguousError) Error() string        { return "bbs_name_ambiguous" }
func (ambiguousError) Is(target error) bool { return target == ErrNameTaken }

// Skeleton is name with the characters that look alike made one: 0/O/o,
// 1/I/i/L/l, 5/S/s and 2/Z/z (regmaild's table), in any case.
func Skeleton(name string) string {
	b := []byte(strings.ToLower(name))
	for i, c := range b {
		switch c {
		case '0':
			b[i] = 'o'
		case '1', 'i':
			b[i] = 'l'
		case '5':
			b[i] = 's'
		case '2':
			b[i] = 'z'
		}
	}
	return string(b)
}

func skelPrefix(name string) []byte {
	return append(append([]byte{'K'}, Skeleton(name)...), 0)
}

func skelKey(name string, id uint32) []byte { return u32(skelPrefix(name), id) }

// NameAmbiguous tells whether name looks like a name that another account
// than id has or had.
func (s *Store) NameAmbiguous(name string, id uint32) (bool, error) {
	prefix := skelPrefix(name)
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: prefix, UpperBound: prefixEnd(prefix)})
	if err != nil {
		return false, err
	}
	defer it.Close()
	for it.First(); it.Valid(); it.Next() {
		k := it.Key()
		if len(k) == len(prefix)+4 && binary.BigEndian.Uint32(k[len(prefix):]) != id {
			return true, nil
		}
	}
	return false, it.Error()
}

// NameRefused tells why name may not be account id's (0: a new one):
// ErrNameTaken, ErrNameAmbiguous, or nil.
func (s *Store) NameRefused(name string, id uint32) error {
	if taken, err := s.NameTaken(name, id); err != nil || taken {
		if err == nil {
			err = ErrNameTaken
		}
		return err
	}
	if amb, err := s.NameAmbiguous(name, id); err != nil || amb {
		if err == nil {
			err = ErrNameAmbiguous
		}
		return err
	}
	return nil
}

// SkeletonsIndexed tells whether the names kept before were indexed
// (IndexSkeletons).
func (s *Store) SkeletonsIndexed() (bool, error) {
	_, closer, err := s.db.Get([]byte{'k'})
	if errors.Is(err, pebble.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	closer.Close()
	return true, nil
}

// IndexSkeletons indexes every name an account has or had (the 'H'
// entries), once; it returns how many.
func (s *Store) IndexSkeletons() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: []byte{'H'}, UpperBound: []byte{'I'}})
	if err != nil {
		return 0, err
	}
	defer it.Close()
	b := s.db.NewBatch()
	defer func() { b.Close() }()
	n := 0
	for it.First(); it.Valid(); it.Next() {
		k := it.Key() // 'H' name 0 id
		if len(k) < 6 || k[len(k)-5] != 0 {
			continue
		}
		if v := it.Value(); len(v) == 17 && v[16] == 1 {
			continue // released
		}
		name := string(k[1 : len(k)-5])
		b.Set(skelKey(name, binary.BigEndian.Uint32(k[len(k)-4:])), nil, nil)
		n++
		if b.Len() > 4<<20 {
			if err := b.Commit(pebble.NoSync); err != nil {
				return 0, err
			}
			b.Close()
			b = s.db.NewBatch()
		}
	}
	if err := it.Error(); err != nil {
		return 0, err
	}
	b.Set([]byte{'k'}, u64(nil, uint64(s.now().Unix())), nil)
	return n, b.Commit(pebble.Sync)
}
