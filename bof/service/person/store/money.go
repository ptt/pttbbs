// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

// Money (BBS-only, Lemmy has none), in core/ under 'p'+id+'$' (i64 BE).
// Missing row means balance 0.

import (
	"encoding/binary"
	"errors"

	"github.com/cockroachdb/pebble"
)

var ErrInsufficient = errors.New("bbs_insufficient_money")

func moneyKey(id uint32) []byte { return subKey(id, '$') }

// Money returns the balance of person id (0 if no row is stored).
func (s *Store) Money(id uint32) (int64, error) {
	v, closer, err := s.db.Get(moneyKey(id))
	if errors.Is(err, pebble.ErrNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer closer.Close()
	if len(v) != 8 {
		return 0, errors.New("bad balance")
	}
	return int64(binary.BigEndian.Uint64(v)), nil
}

func putMoney(b *pebble.Batch, id uint32, balance int64) {
	if balance == 0 {
		b.Delete(moneyKey(id), nil)
		return
	}
	b.Set(moneyKey(id), binary.BigEndian.AppendUint64(nil, uint64(balance)), nil)
}

// AddMoney adds delta to the balance of person id. A debit larger than the
// balance takes it to 0 with clamp, else changes nothing (ErrInsufficient).
func (s *Store) AddMoney(id uint32, delta int64, clamp bool) (int64, int64, error) {
	s.moneyMu.Lock()
	defer s.moneyMu.Unlock()
	old, err := s.Money(id)
	if err != nil {
		return 0, 0, err
	}
	balance := old + delta
	if balance < 0 {
		if !clamp {
			return old, old, ErrInsufficient
		}
		balance = 0
	}
	b := s.db.NewBatch()
	defer b.Close()
	putMoney(b, id, balance)
	return old, balance, b.Commit(pebble.Sync)
}

// SetMoney sets the balance of person id (admins; the first import).
func (s *Store) SetMoney(id uint32, balance int64) (int64, error) {
	s.moneyMu.Lock()
	defer s.moneyMu.Unlock()
	old, err := s.Money(id)
	if err != nil {
		return 0, err
	}
	b := s.db.NewBatch()
	defer b.Close()
	putMoney(b, id, balance)
	return old, b.Commit(pebble.Sync)
}

// Transfer takes debit from person from and gives credit to each of to
// (a person may be there more than once), in one write; a debit larger
// than the balance changes nothing (ErrInsufficient).
func (s *Store) Transfer(from uint32, debit int64, to []uint32, credit int64) ([]int64, []int64, error) {
	s.moneyMu.Lock()
	defer s.moneyMu.Unlock()
	if debit < 0 || credit < 0 {
		return nil, nil, errors.New("negative transfer")
	}
	bal := map[uint32]int64{}
	get := func(id uint32) (int64, error) {
		if v, ok := bal[id]; ok {
			return v, nil
		}
		v, err := s.Money(id)
		bal[id] = v
		return v, err
	}
	ids := append([]uint32{from}, to...)
	before := make([]int64, len(ids))
	after := make([]int64, len(ids))
	for i, id := range ids {
		v, err := get(id)
		if err != nil {
			return nil, nil, err
		}
		if i == 0 {
			if v < debit {
				return nil, nil, ErrInsufficient
			}
			before[0], after[0] = v, v-debit
		} else {
			before[i], after[i] = v, v+credit
		}
		bal[id] = after[i]
	}
	b := s.db.NewBatch()
	defer b.Close()
	for id, v := range bal {
		putMoney(b, id, v)
	}
	return before, after, b.Commit(pebble.Sync)
}
