// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

// Converting the contents of a database in place, in two steps, as they
// are many (PTT2: 45 million) and few change (4% for SGR 66):
//
//   - PlanConvert reads a backup while the site runs and keeps only what
//     changes, keyed by the hash of the old content, in a Patch; it may be
//     run again on a newer backup to add the contents made since.
//   - ApplyPatch, with gem.svc stopped, writes those contents into the
//     database, converts the few made after the plan, and rewrites the
//     listings that refer to them. Listings keep their IDs, so trees shared
//     by copies stay shared; only the files and byte totals above them
//     change.
//
// Contents are keyed by their hash, so a patch made from a backup is right
// for the database however it changed since: a content changed since has
// another hash.

import (
	"encoding/binary"
	"fmt"

	"github.com/cockroachdb/pebble"
)

// ConvertStats tells what PlanConvert or ApplyPatch did.
type ConvertStats struct {
	Blobs    uint64 // contents read
	Changed  uint64 // contents that change
	Merged   uint64 // changed into a content stored already
	BytesIn  uint64 // of the contents read
	BytesOut uint64 // of the contents written
	Listings uint64 // listings read
	Updated  uint64 // listings rewritten
	Missing  uint64 // contents the backup did not have whole (left to apply)
}

func (s ConvertStats) String() string {
	out := fmt.Sprintf("contents=%d changed=%d merged=%d bytes=%d->%d listings=%d updated=%d",
		s.Blobs, s.Changed, s.Merged, s.BytesIn, s.BytesOut, s.Listings, s.Updated)
	if s.Missing > 0 {
		out += fmt.Sprintf(" missing=%d", s.Missing)
	}
	return out
}

// convertBatchSize is when a batch of a conversion is committed.
const convertBatchSize = 64 << 20

// newBlob is what an old content became.
type newBlob struct {
	hash BlobID
	size uint64
}

// byteDeltas returns how much the bytes of each listing (its subtree)
// change with remap; listings that do not change are left out.
func byteDeltas(r reader, remap map[BlobID]newBlob) (map[ListingID]int64, error) {
	deltas := map[ListingID]int64{}
	if len(remap) == 0 {
		return deltas, nil
	}
	type node struct {
		own  int64
		kids []ListingID
	}
	nodes := map[ListingID]*node{}
	it, err := r.NewIter(&pebble.IterOptions{LowerBound: []byte{pList}, UpperBound: []byte{pList + 1}})
	if err != nil {
		return nil, err
	}
	for it.First(); it.Valid(); it.Next() {
		id := ListingID(binary.BigEndian.Uint64(it.Key()[1:]))
		l, err := decodeListing(it.Value())
		if err != nil {
			it.Close()
			return nil, errorf(ErrCorruptRecord, "listing %d: %v", id, err)
		}
		var nd node
		for i := range l.Entries {
			e := &l.Entries[i]
			switch e.Kind {
			case KindFile:
				if nb, ok := remap[e.Blob]; ok {
					nd.own += int64(nb.size) - int64(e.Size)
				}
			case KindDir:
				nd.kids = append(nd.kids, e.Child)
			}
		}
		if nd.own != 0 || len(nd.kids) > 0 {
			nodes[id] = &nd
		}
	}
	if err := it.Close(); err != nil {
		return nil, err
	}

	// Children first, each listing once, however many refer to it.
	done := map[ListingID]bool{}
	onStack := map[ListingID]bool{}
	type frame struct {
		id   ListingID
		next int
	}
	for root := range nodes {
		if done[root] {
			continue
		}
		stack := []frame{{id: root}}
		onStack[root] = true
		for len(stack) > 0 {
			f := &stack[len(stack)-1]
			nd := nodes[f.id]
			if nd != nil && f.next < len(nd.kids) {
				k := nd.kids[f.next]
				f.next++
				if done[k] {
					continue
				}
				if onStack[k] {
					return nil, errorf(ErrCorruptRecord, "listing %d is below itself", k)
				}
				onStack[k] = true
				stack = append(stack, frame{id: k})
				continue
			}
			var d int64
			if nd != nil {
				d = nd.own
				for _, k := range nd.kids {
					d += deltas[k]
				}
			}
			if d != 0 {
				deltas[f.id] = d
			}
			done[f.id] = true
			delete(onStack, f.id)
			stack = stack[:len(stack)-1]
		}
	}
	return deltas, nil
}

// batcher writes into the index in batches; one batch only when online,
// to commit at once.
type batcher struct {
	db     *pebble.DB
	b      *pebble.Batch
	online bool
}

func (w *batcher) flush(force bool) error {
	if w.online || (!force && w.b.Len() < convertBatchSize) {
		return nil
	}
	if err := w.b.Commit(pebble.Sync); err != nil {
		return err
	}
	w.b.Close()
	w.b = w.db.NewBatch()
	return nil
}

// rewriteListings writes the listings of r whose files remap changes, with
// the byte totals moved by deltas.
func rewriteListings(r reader, w *batcher, remap map[BlobID]newBlob, deltas map[ListingID]int64, st *ConvertStats, say func(string, ...any)) error {
	it, err := r.NewIter(&pebble.IterOptions{LowerBound: []byte{pList}, UpperBound: []byte{pList + 1}})
	if err != nil {
		return err
	}
	defer it.Close()
	for it.First(); it.Valid(); it.Next() {
		st.Listings++
		if st.Listings%1000000 == 0 {
			say("%d listings, %d rewritten", st.Listings, st.Updated)
		}
		id := ListingID(binary.BigEndian.Uint64(it.Key()[1:]))
		l, err := decodeListing(it.Value())
		if err != nil {
			return errorf(ErrCorruptRecord, "listing %d: %v", id, err)
		}
		updated := false
		if d := deltas[id]; d != 0 {
			l.Totals.Bytes = uint64(int64(l.Totals.Bytes) + d)
			updated = true
		}
		for i := range l.Entries {
			e := &l.Entries[i]
			switch e.Kind {
			case KindFile:
				if nb, ok := remap[e.Blob]; ok {
					e.Blob, e.Size = nb.hash, nb.size
					updated = true
				}
			case KindDir:
				if d := deltas[e.Child]; d != 0 {
					e.Sub.Bytes = uint64(int64(e.Sub.Bytes) + d)
					updated = true
				}
			}
		}
		if !updated {
			continue
		}
		st.Updated++
		if err := w.b.Set(it.Key(), encodeListing(l), nil); err != nil {
			return err
		}
		if err := w.flush(false); err != nil {
			return err
		}
	}
	return it.Error()
}
