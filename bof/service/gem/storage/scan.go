// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"encoding/binary"
	"fmt"
	"slices"
	"time"

	"github.com/cockroachdb/pebble"
)

// blobRec is a content as the index records it.
type blobRec struct {
	hash BlobID
	meta blobMeta
}

// blobsBySerial lists the contents with a serial above after, in the order
// of their serials (the order of their chunks).
func (s *Store) blobsBySerial(after uint64) ([]blobRec, error) {
	var recs []blobRec
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: []byte{pBlob}, UpperBound: []byte{pBlob + 1}})
	if err != nil {
		return nil, err
	}
	for it.First(); it.Valid(); it.Next() {
		r, err := decodeBlobRec(it.Key(), it.Value())
		if err != nil {
			it.Close()
			return nil, err
		}
		if r.meta.serial > after {
			recs = append(recs, r)
		}
	}
	if err := it.Close(); err != nil {
		return nil, err
	}
	sortBySerial(recs)
	return recs, nil
}

func sortBySerial(recs []blobRec) {
	slices.SortFunc(recs, func(a, b blobRec) int {
		switch {
		case a.meta.serial < b.meta.serial:
			return -1
		case a.meta.serial > b.meta.serial:
			return 1
		}
		return 0
	})
}

func decodeBlobRec(k, v []byte) (blobRec, error) {
	var r blobRec
	m, err := decodeBlobMeta(v)
	if err != nil || len(k) != 1+len(r.hash) {
		return r, errorf(ErrCorruptRecord, "blob %x", k[1:])
	}
	copy(r.hash[:], k[1:])
	r.meta = m
	return r, nil
}

// readInOrder reads the contents recs (sorted by serial) by iterating their
// chunks once, seeking only over chunks no record has. data is valid only
// during fn. A content whose chunks are not all there goes to bad if not
// nil, else is an error.
func (s *Store) readInOrder(recs []blobRec, fn func(r *blobRec, data []byte) error, bad func(r *blobRec, n int) error) error {
	if len(recs) == 0 {
		return nil
	}
	it, err := s.data.NewIter(&pebble.IterOptions{LowerBound: chunkPrefix(recs[0].meta.serial), UpperBound: []byte{pChunk + 1}})
	if err != nil {
		return err
	}
	defer it.Close()
	serialOf := func() uint64 { return binary.BigEndian.Uint64(it.Key()[1:9]) }
	var buf []byte
	ok := it.First()
	for i := range recs {
		r := &recs[i]
		want := r.meta.serial
		if ok && serialOf() < want {
			ok = it.SeekGE(chunkPrefix(want))
		}
		buf = buf[:0]
		for ok && serialOf() == want {
			buf = append(buf, it.Value()...)
			ok = it.Next()
		}
		if err := it.Error(); err != nil {
			return err
		}
		if uint64(len(buf)) != r.meta.size {
			if bad == nil {
				return errorf(ErrCorruptRecord, "blob %s has %d of %d bytes", r.hash, len(buf), r.meta.size)
			}
			if err := bad(r, len(buf)); err != nil {
				return err
			}
			continue
		}
		if err := fn(r, buf); err != nil {
			return err
		}
	}
	return nil
}

// rate tells how fast n items and b bytes went since start.
type rate struct {
	start time.Time
	n, b  uint64
}

func (r *rate) String() string {
	d := time.Since(r.start).Seconds()
	if d <= 0 {
		return ""
	}
	return fmt.Sprintf("%.0f/s, %.1f MB/s", float64(r.n)/d, float64(r.b)/d/(1<<20))
}
