// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package store

import (
	"encoding/binary"
	"errors"

	"github.com/cockroachdb/pebble"
)

// The counts of each mailbox (S box: uvarint mails, unread, bytes,
// trash), written with each commit that changes its records, so
// that BBS_STAT_MAILBOX (asked as mails are sent) reads one key. Verify
// counts again.

const pStats = 'S'

func statsKey(lbox string) []byte { return append([]byte{pStats}, lbox...) }

// Stats are the counts of a mailbox; Bytes are of the files in the home.
type Stats struct {
	Mails, Unread int
	Bytes         uint64
	Trash         int
}

func (st Stats) encode() []byte {
	b := binary.AppendUvarint(nil, uint64(st.Mails))
	b = binary.AppendUvarint(b, uint64(st.Unread))
	b = binary.AppendUvarint(b, st.Bytes)
	return binary.AppendUvarint(b, uint64(st.Trash))
}

func decodeStats(v []byte) (Stats, error) {
	d := &decoder{b: v}
	st := Stats{Mails: int(d.uvarint()), Unread: int(d.uvarint())}
	st.Bytes = d.uvarint()
	st.Trash = int(d.uvarint())
	return st, d.err
}

func count(recs []*Mail) Stats {
	var st Stats
	for _, m := range recs {
		if m.Deleted {
			st.Trash++
			continue
		}
		st.Mails++
		st.Bytes += m.FileSize
		if !m.Read {
			st.Unread++
		}
	}
	return st
}

// saveStats counts the records of a box in b again (none: no key).
func saveStats(b *pebble.Batch, lbox string) error {
	recs, err := records(b, lbox)
	if err != nil {
		return err
	}
	if len(recs) == 0 {
		return b.Delete(statsKey(lbox), nil)
	}
	return b.Set(statsKey(lbox), count(recs).encode(), nil)
}

// Stat counts a mailbox (zeros if it has nothing).
func (s *Store) Stat(mailbox string) (Stats, error) {
	if err := checkMailbox(mailbox); err != nil {
		return Stats{}, err
	}
	if _, err := s.Ensure(mailbox); err != nil {
		return Stats{}, err
	}
	lbox, _, err := s.key(mailbox)
	if err != nil {
		return Stats{}, err
	}
	v, err := getCopy(s.db, statsKey(lbox))
	if errors.Is(err, pebble.ErrNotFound) {
		return Stats{}, nil
	}
	if err != nil {
		return Stats{}, err
	}
	return decodeStats(v)
}
