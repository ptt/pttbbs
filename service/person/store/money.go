// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

// Money (BBS-only, Lemmy has none), in core/ with the persons:
//
//	'$' id                    -> the balance (i64 BE)
//
// Only the balance: the history of changes is not kept here (core/ holds
// what is now, not what was).

import (
	"encoding/binary"
	"errors"

	"github.com/cockroachdb/pebble"
)

var ErrInsufficient = errors.New("bbs_insufficient_money")

func moneyKey(id uint32) []byte { return idKey('$', id) }

// Money returns the balance of person id, and whether it has one yet.
func (s *Store) Money(id uint32) (int64, bool, error) {
	v, closer, err := s.db.Get(moneyKey(id))
	if errors.Is(err, pebble.ErrNotFound) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	defer closer.Close()
	if len(v) != 8 {
		return 0, false, errors.New("bad balance")
	}
	return int64(binary.BigEndian.Uint64(v)), true, nil
}

func (s *Store) putMoney(b *pebble.Batch, id uint32, balance int64) {
	b.Set(moneyKey(id), binary.BigEndian.AppendUint64(nil, uint64(balance)), nil)
}

// AddMoney adds delta to the balance of person id. A debit larger than the
// balance takes it to 0 with clamp, else changes nothing (ErrInsufficient).
// It returns the balance before and after.
func (s *Store) AddMoney(id uint32, delta int64, clamp bool) (int64, int64, error) {
	s.moneyMu.Lock()
	defer s.moneyMu.Unlock()
	old, _, err := s.Money(id)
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
	s.putMoney(b, id, balance)
	return old, balance, b.Commit(pebble.Sync)
}

// InitMoney gives person id balance if it has none yet; under moneyMu, so
// that it cannot undo a change made meanwhile.
func (s *Store) InitMoney(id uint32, balance int64) error {
	s.moneyMu.Lock()
	defer s.moneyMu.Unlock()
	if _, ok, err := s.Money(id); err != nil || ok {
		return err
	}
	b := s.db.NewBatch()
	defer b.Close()
	s.putMoney(b, id, balance)
	return b.Commit(pebble.Sync)
}

// SetMoney sets the balance of person id (admins; the first import).
func (s *Store) SetMoney(id uint32, balance int64) (int64, error) {
	s.moneyMu.Lock()
	defer s.moneyMu.Unlock()
	old, _, err := s.Money(id)
	if err != nil {
		return 0, err
	}
	b := s.db.NewBatch()
	defer b.Close()
	s.putMoney(b, id, balance)
	return old, b.Commit(pebble.Sync)
}

// Transfer takes debit from person from and gives credit to each of to
// (a person may be there more than once), in one write; a debit larger
// than the balance changes nothing (ErrInsufficient). It returns the
// balances before and after, of from then of each of to.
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
		v, _, err := s.Money(id)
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
		s.putMoney(b, id, v)
	}
	return before, after, b.Commit(pebble.Sync)
}
