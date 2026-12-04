// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

// Merging directories alike. Copies pasted in man/ were whole copies of the
// tree, which an import kept as listings of their own (PTT1: 1.7 million of
// 4.5). DedupeDirs makes each set of listings alike one shared listing, as
// a paste in gem.svc makes it: the parents of the others are pointed at the
// one kept (the earliest), and the others, without references, are freed
// with what only they held. Alike means the same entries (header bytes,
// kind, content, target) and directories alike below; the times of the
// entries (Mtime) are not compared, those of the one kept stay. The totals
// of alike listings are the same, so no total changes.
//
// The listings are hashed from a snapshot (a walk of every area, long),
// then the parents are rewritten in batches under the writer's lock, each
// parent only if it is as read and neither of the listings it points from
// and to has changed meanwhile: the listings written meanwhile (and their
// ancestors as read) are told apart, while reference counts are moved, not
// compared.

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/cockroachdb/pebble"
)

// DedupeOptions control DedupeDirs.
type DedupeOptions struct {
	DryRun   bool          // only count
	Batch    int           // parents rewritten per commit (default 1000)
	Pause    time.Duration // between batches
	Progress func(string)
}

// DedupeStats tells what DedupeDirs found and did.
type DedupeStats struct {
	Listings uint64 // walked
	Sets     uint64 // sets of more than one listing alike
	Dups     uint64 // listings to point away from (all but one of each set)
	Parents  uint64 // listings to rewrite (pointing at the dups)
	Moved    uint64 // references moved
	Freed    uint64 // dups left without references (the reaper frees them)
	Skipped  uint64 // parents left as they were, changed meanwhile
}

func (s DedupeStats) String() string {
	return fmt.Sprintf("listings=%d sets=%d dups=%d parents=%d moved=%d freed=%d skipped=%d",
		s.Listings, s.Sets, s.Dups, s.Parents, s.Moved, s.Freed, s.Skipped)
}

// DedupeDirs merges the listings alike (see above).
func (s *Store) DedupeDirs(o DedupeOptions) (DedupeStats, error) {
	var st DedupeStats
	say := sayer(o.Progress)
	if !o.DryRun && s.opts.ReadOnly {
		return st, errors.New("storage: dedupe: the database is read only")
	}
	if o.Batch <= 0 {
		o.Batch = 1000
	}
	s.wmu.Lock()
	snap := s.db.NewSnapshot()
	if !o.DryRun {
		s.dirtyLog = map[ListingID]bool{}
	}
	s.wmu.Unlock()
	defer snap.Close()
	defer func() {
		s.wmu.Lock()
		s.dirtyLog = nil
		s.wmu.Unlock()
	}()

	// Hashes bottom up, each listing once; the parents of each.
	roots, err := allRoots(snap)
	if err != nil {
		return st, err
	}
	hashes := map[ListingID][32]byte{}
	parents := map[ListingID][]ListingID{} // one per reference
	isRoot := map[ListingID]bool{}
	start := time.Now()
	var hash func(id ListingID) ([32]byte, error)
	hash = func(id ListingID) ([32]byte, error) {
		if h, ok := hashes[id]; ok {
			return h, nil
		}
		l, err := readListing(snap, id)
		if err != nil {
			return [32]byte{}, err
		}
		if st.Listings++; st.Listings%500000 == 0 {
			say("%d listings hashed (%v)", st.Listings, time.Since(start).Round(time.Second))
		}
		h := sha256.New()
		for i := range l.Entries {
			e := &l.Entries[i]
			h.Write(e.Header[:])
			h.Write([]byte{byte(e.Kind)})
			switch e.Kind {
			case KindFile:
				h.Write(e.Blob[:])
			case KindDir:
				sub, err := hash(e.Child)
				if err != nil {
					return [32]byte{}, err
				}
				h.Write(sub[:])
				parents[e.Child] = append(parents[e.Child], id)
			case KindLink, KindMissing:
				h.Write(binary.AppendUvarint(nil, uint64(len(e.Target))))
				h.Write([]byte(e.Target))
			}
		}
		var sum [32]byte
		copy(sum[:], h.Sum(nil))
		hashes[id] = sum
		return sum, nil
	}
	for _, r := range roots {
		id, _, err := readRoot(snap, r)
		if err != nil {
			return st, err
		}
		isRoot[id] = true
		if _, err := hash(id); err != nil {
			return st, fmt.Errorf("%s: %w", r, err)
		}
	}

	// The one kept of each set: the earliest that is no area's top.
	keep := map[[32]byte]ListingID{}
	size := map[[32]byte]int{}
	for id, h := range hashes {
		size[h]++
		if isRoot[id] {
			continue
		}
		if k, ok := keep[h]; !ok || id < k {
			keep[h] = id
		}
	}
	dupOf := map[ListingID]ListingID{} // dup -> the one kept
	for id, h := range hashes {
		if k, ok := keep[h]; ok && k != id && !isRoot[id] {
			dupOf[id] = k
		}
	}
	for h, n := range size {
		if _, ok := keep[h]; ok && n > 1 {
			st.Sets++
		}
	}
	st.Dups = uint64(len(dupOf))
	// The parents to rewrite: those of the dups, but dups themselves
	// (freed once nothing points at them).
	todo := map[ListingID]bool{}
	for d := range dupOf {
		for _, p := range parents[d] {
			if _, dup := dupOf[p]; !dup {
				todo[p] = true
			}
		}
	}
	st.Parents = uint64(len(todo))
	say("%s (hashed in %v)", st, time.Since(start).Round(time.Second))
	if o.DryRun || len(todo) == 0 {
		return st, nil
	}

	ids := make([]ListingID, 0, len(todo))
	for p := range todo {
		ids = append(ids, p)
	}
	slices.Sort(ids)
	for i := 0; i < len(ids); i += o.Batch {
		batch := ids[i:min(i+o.Batch, len(ids))]
		if err := s.dedupeBatch(snap, batch, dupOf, parents, &st); err != nil {
			return st, err
		}
		if (i/o.Batch)%100 == 99 {
			say("%d of %d parents (%s)", i+len(batch), len(ids), st)
		}
		if o.Pause > 0 {
			time.Sleep(o.Pause)
		}
	}
	s.wakeReaper()
	say("done: %s", st)
	return st, nil
}

// dedupeBatch rewrites the parents ids (read from snap) to point at the
// listings kept, under the writer's lock.
func (s *Store) dedupeBatch(snap reader, ids []ListingID, dupOf map[ListingID]ListingID, parents map[ListingID][]ListingID, st *DedupeStats) error {
	type rewrite struct {
		id    ListingID
		old   []byte
		l     *Listing
		moves map[ListingID]ListingID // dup -> kept, one per entry (see refs)
		refs  map[ListingID]int       // dup: references taken
	}
	var rws []rewrite
	for _, id := range ids {
		v, err := getCopy(snap, idKey(pList, id))
		if err != nil {
			return err
		}
		l, err := decodeListing(v)
		if err != nil {
			return errorf(ErrCorruptRecord, "listing %d: %v", id, err)
		}
		rw := rewrite{id: id, old: v, l: l, moves: map[ListingID]ListingID{}, refs: map[ListingID]int{}}
		for i := range l.Entries {
			e := &l.Entries[i]
			if k, ok := dupOf[e.Child]; ok && e.Kind == KindDir {
				rw.moves[e.Child] = k
				rw.refs[e.Child]++
				e.Child = k
			}
		}
		if len(rw.refs) > 0 {
			rws = append(rws, rw)
		}
	}

	s.wmu.Lock()
	defer s.wmu.Unlock()
	// What was written since the snapshot, and its ancestors as read.
	changed := map[ListingID]bool{}
	var up func(id ListingID)
	up = func(id ListingID) {
		if changed[id] {
			return
		}
		changed[id] = true
		for _, p := range parents[id] {
			up(p)
		}
	}
	for id := range s.dirtyLog {
		up(id)
	}
	exists := func(id ListingID) (bool, error) {
		_, err := getCopy(s.db, idKey(pList, id))
		if errors.Is(err, pebble.ErrNotFound) {
			return false, nil
		}
		return err == nil, err
	}
	b := s.db.NewBatch()
	defer b.Close()
	refDelta := map[ListingID]int64{}
	for _, rw := range rws {
		ok := !changed[rw.id]
		cur, err := getCopy(s.db, idKey(pList, rw.id))
		if err != nil && !errors.Is(err, pebble.ErrNotFound) {
			return err
		}
		ok = ok && err == nil && string(cur) == string(rw.old)
		for d, k := range rw.moves {
			if !ok {
				break
			}
			if changed[d] || changed[k] {
				ok = false
				break
			}
			for _, x := range []ListingID{d, k} {
				e, err := exists(x)
				if err != nil {
					return err
				}
				ok = ok && e
			}
		}
		if !ok {
			st.Skipped++
			continue
		}
		b.Set(idKey(pList, rw.id), encodeListing(rw.l), nil)
		for d, n := range rw.refs {
			refDelta[d] -= int64(n)
			refDelta[rw.moves[d]] += int64(n)
			st.Moved += uint64(n)
		}
	}
	freed := false
	for id, d := range refDelta {
		if d == 0 {
			continue
		}
		n, err := readUvarint(s.db, idKey(pRef, id))
		if err != nil {
			return err
		}
		m := int64(n) + d
		switch {
		case m < 0:
			return errorf(ErrCorruptRecord, "listing %d would have %d references", id, m)
		case m == 0:
			b.Delete(idKey(pRef, id), nil)
			b.Set(idKey(pFree, id), nil, nil)
			st.Freed++
			freed = true
		default:
			b.Set(idKey(pRef, id), binary.AppendUvarint(nil, uint64(m)), nil)
			b.Delete(idKey(pFree, id), nil) // in the queue: referred to again
		}
	}
	if b.Empty() {
		return nil
	}
	if err := b.Commit(pebble.Sync); err != nil {
		return err
	}
	s.gen.Add(1)
	if freed {
		s.wakeReaper()
	}
	return nil
}
