// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"github.com/cockroachdb/pebble"
)

// applyPlan is what applying a patch changes, read from one view.
type applyPlan struct {
	remap map[BlobID]newBlob
	olds  map[BlobID]blobMeta  // the contents replaced
	made  map[BlobID]*blobMeta // the new contents, with their references
}

// prepareApply works out, from the view r, what applying p changes, and
// writes the new contents (unreachable until the index refers to them).
// staged keeps the contents written, so that a retry writes them once.
func (s *Store) prepareApply(r reader, p *Patch, sel Select, fn ConvertFunc, staged map[BlobID]uint64, st *ConvertStats, say func(string, ...any)) (*applyPlan, error) {
	last, complete, err := p.Progress()
	if err != nil {
		return nil, err
	}
	if !complete {
		return nil, errors.New("storage: apply: the patch is incomplete: run convert-plan again (without -limit)")
	}
	ap := &applyPlan{remap: map[BlobID]newBlob{}, olds: map[BlobID]blobMeta{}, made: map[BlobID]*blobMeta{}}
	cb := s.data.NewBatch()
	defer func() { cb.Close() }()
	add := func(old *blobRec, out []byte) error {
		nh := HashContent(out)
		if nh == old.hash {
			return nil
		}
		st.Changed++
		ap.remap[old.hash] = newBlob{hash: nh, size: uint64(len(out))}
		ap.olds[old.hash] = old.meta
		if m := ap.made[nh]; m != nil {
			m.refs += old.meta.refs
			st.Merged++
			return nil
		}
		v, err := getCopy(r, blobKey(nh))
		if err == nil {
			m, err := decodeBlobMeta(v)
			if err != nil {
				return err
			}
			m.refs += old.meta.refs
			ap.made[nh] = &m
			st.Merged++
			return nil
		}
		if !errors.Is(err, pebble.ErrNotFound) {
			return err
		}
		serial, ok := staged[nh]
		if !ok {
			serial = s.nextBlob.Add(1) - 1
			if err := writeChunks(cb, serial, out); err != nil {
				return err
			}
			staged[nh] = serial
			st.BytesOut += uint64(len(out))
		}
		ap.made[nh] = &blobMeta{refs: old.meta.refs, size: uint64(len(out)), serial: serial}
		if cb.Len() >= convertBatchSize {
			if err := cb.Commit(pebble.NoSync); err != nil {
				return err
			}
			cb.Close()
			cb = s.data.NewBatch()
		}
		return nil
	}

	// The index and the patch are both in the order of the hashes. The new
	// contents are written in the order of the old ones (their serials),
	// which an import wrote by area and directory: not by hash.
	var patched, newer []blobRec
	skipped, err := p.Skipped()
	if err != nil {
		return nil, err
	}
	it, err := r.NewIter(&pebble.IterOptions{LowerBound: []byte{pBlob}, UpperBound: []byte{pBlob + 1}})
	if err != nil {
		return nil, err
	}
	pit, err := p.db.NewIter(&pebble.IterOptions{LowerBound: []byte{pPatch}, UpperBound: []byte{pPatch + 1}})
	if err != nil {
		it.Close()
		return nil, err
	}
	pok := pit.First()
	for it.First(); it.Valid(); it.Next() {
		rec, err := decodeBlobRec(it.Key(), it.Value())
		if err != nil {
			it.Close()
			pit.Close()
			return nil, err
		}
		if rec.meta.serial > last || skipped[rec.hash] {
			if sel == nil || sel(rec.hash, rec.meta.size) {
				newer = append(newer, rec)
			}
			continue
		}
		pk := patchKey(rec.hash)
		for pok && bytes.Compare(pit.Key(), pk) < 0 {
			pok = pit.Next()
		}
		if pok && bytes.Equal(pit.Key(), pk) {
			patched = append(patched, rec)
		}
	}
	if err := errors.Join(it.Error(), pit.Error(), it.Close(), pit.Close()); err != nil {
		return nil, err
	}
	sortBySerial(patched)
	for i := range patched {
		rec := &patched[i]
		out, ok, err := p.Get(rec.hash)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("storage: apply: %s left the patch", rec.hash)
		}
		st.Blobs++
		if err := add(rec, out); err != nil {
			return nil, err
		}
	}
	say("%d contents from the patch; converting %d made after it", st.Changed, len(newer))
	sortBySerial(newer)
	rt := &rate{start: time.Now()}
	err = s.readInOrder(newer, func(rec *blobRec, data []byte) error {
		st.Blobs++
		st.BytesIn += uint64(len(data))
		rt.n, rt.b = rt.n+1, st.BytesIn
		if rt.n%100000 == 0 {
			say("%d of %d (%s)", rt.n, len(newer), rt)
		}
		out, ok, err := fn(data)
		if err != nil || !ok {
			return err
		}
		return add(rec, out)
	}, nil)
	if err != nil {
		return nil, err
	}
	for nh := range ap.made {
		if _, ok := ap.olds[nh]; ok {
			return nil, fmt.Errorf("storage: apply: %s is both changed and what another changed into: the conversion is not idempotent", nh)
		}
	}
	// Synced: the index will refer to them.
	return ap, cb.Commit(pebble.Sync)
}

// writeApply puts the index changes of ap, read from r, into b.
func (s *Store) writeApply(r reader, b *pebble.Batch, ap *applyPlan, st *ConvertStats, say func(string, ...any)) error {
	deltas, err := byteDeltas(r, ap.remap)
	if err != nil {
		return err
	}
	for nh, m := range ap.made {
		b.Set(blobKey(nh), m.encode(), nil)
	}
	say("rewriting the listings")
	if err := rewriteListings(r, b, ap.remap, deltas, st, say); err != nil {
		return err
	}
	for h := range ap.olds {
		b.Delete(blobKey(h), nil)
	}
	return nil
}

// dropChunks removes the chunks of the contents replaced, after the index.
func (s *Store) dropChunks(ap *applyPlan) error {
	var serials []uint64
	for _, m := range ap.olds {
		serials = append(serials, m.serial)
	}
	return s.dropContents(serials, pebble.Sync)
}

func sayer(progress func(string)) func(string, ...any) {
	return func(format string, args ...any) {
		if progress != nil {
			progress(fmt.Sprintf(format, args...))
		}
	}
}

// applyAtOnce applies p (what ApplyPatchByRoot left: the listings shared
// between areas) at once: worked out from a snapshot without the writer's
// lock, which is then taken only to commit it, if nothing was written
// meanwhile; else it starts again, up to tries times. The one batch holds
// every listing rewritten.
func applyAtOnce(s *Store, p *Patch, sel Select, fn ConvertFunc, tries int, progress func(string)) (ConvertStats, error) {
	say := sayer(progress)
	if s.opts.ReadOnly {
		return ConvertStats{}, errors.New("storage: apply: the database is read only")
	}
	staged := map[BlobID]uint64{}
	// What a try wrote that the last one did not take (it was found
	// stored meanwhile, or nothing was committed) is removed.
	var taken map[BlobID]*blobMeta
	defer func() {
		for nh, serial := range staged {
			if m := taken[nh]; m != nil && m.serial == serial {
				delete(staged, nh)
			}
		}
		s.dropStaged(staged)
	}()
	for try := 1; try <= tries; try++ {
		var st ConvertStats
		s.wmu.Lock()
		snap := s.db.NewSnapshot()
		gen := s.gen.Load()
		s.wmu.Unlock()

		say("try %d: looking up the contents of the patch", try)
		ap, err := s.prepareApply(snap, p, sel, fn, staged, &st, say)
		if err != nil || len(ap.remap) == 0 {
			snap.Close()
			return st, err
		}
		b := s.db.NewBatch()
		err = s.writeApply(snap, b, ap, &st, say)
		snap.Close()
		if err != nil {
			b.Close()
			return st, err
		}
		s.wmu.Lock()
		if s.gen.Load() != gen {
			s.wmu.Unlock()
			b.Close()
			say("try %d: written meanwhile, again", try)
			continue
		}
		b.Set(keyNextBlob, binary.AppendUvarint(nil, s.nextBlob.Load()), nil)
		err = b.Commit(pebble.Sync)
		if err == nil {
			s.gen.Add(1)
		}
		s.wmu.Unlock()
		b.Close()
		if err != nil {
			return st, err
		}
		taken = ap.made
		say("committed %d listings", st.Updated)
		return st, s.dropChunks(ap)
	}
	return ConvertStats{}, fmt.Errorf("storage: apply: written meanwhile %d times: try again later", tries)
}
