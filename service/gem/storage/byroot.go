// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

// Applying a patch one area at a time while gem.svc serves. Each unit (an
// area, or a subtree of a big one) is worked out from a snapshot without
// the writer's lock, then committed under it if the listings it rewrites
// (and their reference counts) are still as they were. Only listings that
// belong to the area alone (one reference each, down from its root) are
// rewritten: their parents are known, so their byte totals are. Shared ones
// are left to a last pass of ApplyPatchOnline, which then has little to
// do. References to contents are moved one by one (the old content may
// still be used elsewhere), so their counts are read again under the lock.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"github.com/cockroachdb/pebble"
)

// ByRootOptions control ApplyPatchByRoot.
type ByRootOptions struct {
	MaxNodes int           // entries a unit holds at most (big areas are split by directory)
	Pause    time.Duration // between units that changed something
	Tries    int           // per unit, and for the last pass
	Progress func(string)
}

// unit is a directory of an area: its subtree (whole) or itself only.
type unit struct {
	root  string
	path  []string
	whole bool
}

// ApplyPatchByRoot applies p to a running s area by area, then the rest
// (shared listings) at once.
func ApplyPatchByRoot(s *Store, p *Patch, sel Select, fn ConvertFunc, o ByRootOptions) (ConvertStats, error) {
	var total ConvertStats
	say := sayer(o.Progress)
	if s.opts.ReadOnly {
		return total, errors.New("storage: apply: the database is read only")
	}
	last, complete, err := p.Progress()
	if err != nil {
		return total, err
	}
	if !complete {
		return total, errors.New("storage: apply: the patch is incomplete: run convert-plan again (without -limit)")
	}
	if o.MaxNodes <= 0 {
		o.MaxNodes = 20000
	}
	if o.Tries <= 0 {
		o.Tries = 10
	}
	roots, err := allRoots(s.db)
	if err != nil {
		return total, err
	}
	staged := map[BlobID]uint64{}
	defer s.dropStaged(staged)
	made := map[BlobID]bool{}
	start := time.Now()
	for i, root := range roots {
		units, err := s.planUnits(root, o.MaxNodes)
		if err != nil {
			return total, err
		}
		var rst ConvertStats
		for _, u := range units {
			st, err := s.applyUnit(p, last, sel, fn, u, staged, made, o.Tries)
			if err != nil {
				return total, fmt.Errorf("%s %v: %w", root, u.path, err)
			}
			addStats(&rst, st)
			if st.Updated > 0 && o.Pause > 0 {
				time.Sleep(o.Pause)
			}
		}
		addStats(&total, rst)
		if rst.Updated > 0 {
			say("%d/%d %s: %d units, %s (%v)", i+1, len(roots), root, len(units), rst, time.Since(start).Round(time.Second))
		}
	}
	say("areas done (%s); the shared listings at once", total)
	// The contents the units made are newer than the plan, but converted.
	last2 := func(h BlobID, size uint64) bool { return !made[h] && (sel == nil || sel(h, size)) }
	st, err := ApplyPatchOnline(s, p, last2, fn, o.Tries, o.Progress)
	addStats(&total, st)
	return total, err
}

func addStats(t *ConvertStats, s ConvertStats) {
	t.Blobs += s.Blobs
	t.Changed += s.Changed
	t.Merged += s.Merged
	t.BytesIn += s.BytesIn
	t.BytesOut += s.BytesOut
	t.Listings += s.Listings
	t.Updated += s.Updated
}

// allRoots lists the roots (the areas and their trash), as kept.
func allRoots(r reader) ([]string, error) {
	it, err := r.NewIter(&pebble.IterOptions{LowerBound: []byte{pRoot}, UpperBound: []byte{pRoot + 1}})
	if err != nil {
		return nil, err
	}
	defer it.Close()
	var out []string
	for it.First(); it.Valid(); it.Next() {
		if _, n := binary.Uvarint(it.Value()); n > 0 {
			out = append(out, string(it.Value()[n:]))
		}
	}
	return out, it.Error()
}

// planUnits splits root into units of at most max entries, by directory.
func (s *Store) planUnits(root string, max int) ([]unit, error) {
	snap := s.db.NewSnapshot()
	defer snap.Close()
	id, _, err := readRoot(snap, root)
	if errors.Is(err, ErrNoRoot) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	l, err := readListing(snap, id)
	if err != nil {
		return nil, err
	}
	var units []unit
	var split func(path []string, l *Listing) error
	split = func(path []string, l *Listing) error {
		if l.Totals.Nodes() <= uint64(max) {
			units = append(units, unit{root: root, path: path, whole: true})
			return nil
		}
		units = append(units, unit{root: root, path: path})
		for i := range l.Entries {
			e := &l.Entries[i]
			if e.Kind != KindDir {
				continue
			}
			sub, err := readListing(snap, e.Child)
			if err != nil {
				return err
			}
			p := append(append([]string{}, path...), e.Name())
			if err := split(p, sub); err != nil {
				return err
			}
		}
		return nil
	}
	return units, split(nil, l)
}

// unitWork is what a unit changes, worked out from a snapshot.
type unitWork struct {
	listings map[ListingID]*Listing // rewritten
	seen     map[string]seenValue   // their keys and reference counts, as read
	moves    map[BlobID]int         // references taken from each old content
	adds     map[BlobID]*blobMeta   // references given to each new content (refs, size)
}

type seenValue struct {
	v     []byte
	found bool
}

func (s *Store) applyUnit(p *Patch, last uint64, sel Select, fn ConvertFunc, u unit, staged map[BlobID]uint64, made map[BlobID]bool, tries int) (ConvertStats, error) {
	for try := 1; try <= tries; try++ {
		var st ConvertStats
		snap := s.db.NewSnapshot()
		w, err := s.workUnit(snap, p, last, sel, fn, u, staged, &st)
		snap.Close()
		if err != nil || w == nil {
			return st, err
		}
		ok, err := s.commitUnit(w, staged)
		if err != nil {
			return st, err
		}
		if ok {
			st.Updated = uint64(len(w.listings))
			for nh := range w.adds {
				made[nh] = true
			}
			return st, nil
		}
	}
	return ConvertStats{}, fmt.Errorf("written meanwhile %d times", tries)
}

// workUnit works out u from r: nil if it changes nothing, or its directory
// is gone or not the area's alone (then the last pass does it).
func (s *Store) workUnit(r reader, p *Patch, last uint64, sel Select, fn ConvertFunc, u unit, staged map[BlobID]uint64, st *ConvertStats) (*unitWork, error) {
	id, _, err := readRoot(r, u.root)
	if errors.Is(err, ErrNoRoot) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	refs := func(id ListingID) (uint64, error) { return readUvarint(r, idKey(pRef, id)) }
	chain := []ListingID{id}
	lists := []*Listing{}
	l, err := readListing(r, id)
	if err != nil {
		return nil, err
	}
	lists = append(lists, l)
	for _, name := range u.path {
		i := l.Find(-1, name)
		if i < 0 || l.Entries[i].Kind != KindDir {
			return nil, nil
		}
		id = l.Entries[i].Child
		if l, err = readListing(r, id); err != nil {
			return nil, err
		}
		chain = append(chain, id)
		lists = append(lists, l)
	}
	for _, c := range chain {
		if n, err := refs(c); err != nil || n != 1 {
			return nil, err
		}
	}

	type decision struct {
		nb      newBlob
		changed bool
	}
	decided := map[BlobID]*decision{}
	cb := s.data.NewBatch()
	defer cb.Close()
	decide := func(h BlobID) (*decision, error) {
		if d := decided[h]; d != nil {
			return d, nil
		}
		d := &decision{}
		decided[h] = d
		out, found, err := p.Get(h)
		if err != nil {
			return nil, err
		}
		if !found {
			v, err := getCopy(r, blobKey(h))
			if err != nil {
				return nil, err
			}
			m, err := decodeBlobMeta(v)
			if err != nil {
				return nil, err
			}
			if m.serial <= last || (sel != nil && !sel(h, m.size)) {
				return d, nil
			}
			data, err := s.readBlob(r, h)
			if err != nil {
				return nil, err
			}
			st.BytesIn += uint64(len(data))
			var ok bool
			if out, ok, err = fn(data); err != nil || !ok {
				return d, err
			}
		}
		st.Blobs++
		nh := HashContent(out)
		if nh == h {
			return d, nil
		}
		d.changed, d.nb = true, newBlob{hash: nh, size: uint64(len(out))}
		st.Changed++
		if _, ok := staged[nh]; !ok {
			_, err := getCopy(r, blobKey(nh))
			switch {
			case errors.Is(err, pebble.ErrNotFound):
				serial := s.nextBlob.Add(1) - 1
				if err := writeChunks(cb, serial, out); err != nil {
					return nil, err
				}
				staged[nh] = serial
				st.BytesOut += uint64(len(out))
			case err != nil:
				return nil, err
			}
		}
		return d, nil
	}

	w := &unitWork{listings: map[ListingID]*Listing{}, seen: map[string]seenValue{},
		moves: map[BlobID]int{}, adds: map[BlobID]*blobMeta{}}
	// convert converts the files of listing id, and below it if below
	// (the subdirectories the area alone has), and returns how its bytes
	// change.
	var convert func(id ListingID, l *Listing, below bool) (int64, error)
	convert = func(id ListingID, l *Listing, below bool) (int64, error) {
		st.Listings++
		var d int64
		changed := false
		for i := range l.Entries {
			e := &l.Entries[i]
			switch e.Kind {
			case KindFile:
				dc, err := decide(e.Blob)
				if err != nil {
					return 0, err
				}
				if !dc.changed {
					continue
				}
				w.moves[e.Blob]++
				if a := w.adds[dc.nb.hash]; a != nil {
					a.refs++
				} else {
					w.adds[dc.nb.hash] = &blobMeta{refs: 1, size: dc.nb.size}
				}
				d += int64(dc.nb.size) - int64(e.Size)
				e.Blob, e.Size = dc.nb.hash, dc.nb.size
				changed = true
			case KindDir:
				if !below {
					continue
				}
				n, err := refs(e.Child)
				if err != nil {
					return 0, err
				}
				if n != 1 {
					continue
				}
				sub, err := readListing(r, e.Child)
				if err != nil {
					return 0, err
				}
				sd, err := convert(e.Child, sub, true)
				if err != nil {
					return 0, err
				}
				if sd != 0 {
					e.Sub.Bytes = uint64(int64(e.Sub.Bytes) + sd)
					d += sd
					changed = true
				}
			}
		}
		if changed {
			l.Totals.Bytes = uint64(int64(l.Totals.Bytes) + d)
			w.listings[id] = l
		}
		return d, nil
	}
	k := len(chain) - 1
	d, err := convert(chain[k], lists[k], u.whole)
	if err != nil {
		return nil, err
	}
	if len(w.listings) == 0 {
		return nil, cb.Commit(pebble.NoSync)
	}
	// Up the chain: each parent keeps the totals of the child.
	for i := k - 1; i >= 0 && d != 0; i-- {
		pl := lists[i]
		j := pl.Find(-1, u.path[i])
		pl.Entries[j].Sub.Bytes = uint64(int64(pl.Entries[j].Sub.Bytes) + d)
		pl.Totals.Bytes = uint64(int64(pl.Totals.Bytes) + d)
		w.listings[chain[i]] = pl
	}
	for id := range w.listings {
		for _, key := range [][]byte{idKey(pList, id), idKey(pRef, id)} {
			v, err := getCopy(r, key)
			if err != nil && !errors.Is(err, pebble.ErrNotFound) {
				return nil, err
			}
			w.seen[string(key)] = seenValue{v: v, found: err == nil}
		}
	}
	// Synced: the index will refer to them.
	return w, cb.Commit(pebble.Sync)
}

// commitUnit commits w if the listings it rewrites, and their reference
// counts, are as read; false if not. The counts of the contents are read
// again here, as other areas may have changed them.
func (s *Store) commitUnit(w *unitWork, staged map[BlobID]uint64) (bool, error) {
	s.wmu.Lock()
	for k, want := range w.seen {
		v, err := getCopy(s.db, []byte(k))
		if err != nil && !errors.Is(err, pebble.ErrNotFound) {
			s.wmu.Unlock()
			return false, err
		}
		if (err == nil) != want.found || !bytes.Equal(v, want.v) {
			s.wmu.Unlock()
			return false, nil
		}
	}
	b := s.db.NewBatch()
	defer b.Close()
	for id, l := range w.listings {
		b.Set(idKey(pList, id), encodeListing(l), nil)
	}
	meta := func(h BlobID) (blobMeta, bool, error) {
		v, err := getCopy(s.db, blobKey(h))
		if errors.Is(err, pebble.ErrNotFound) {
			return blobMeta{}, false, nil
		}
		if err != nil {
			return blobMeta{}, false, err
		}
		m, err := decodeBlobMeta(v)
		return m, err == nil, err
	}
	var drop []uint64
	fail := func(err error) (bool, error) {
		s.wmu.Unlock()
		return false, err
	}
	for h, k := range w.moves {
		if _, ok := w.adds[h]; ok {
			return fail(fmt.Errorf("storage: apply: %s is both changed and what another changed into: the conversion is not idempotent", h))
		}
		m, ok, err := meta(h)
		if err != nil {
			return fail(err)
		}
		if !ok || m.refs < uint64(k) {
			return fail(errorf(ErrCorruptRecord, "blob %s has fewer references than the entries moved", h))
		}
		m.refs -= uint64(k)
		if m.refs == 0 {
			b.Delete(blobKey(h), nil)
			drop = append(drop, m.serial)
		} else {
			b.Set(blobKey(h), m.encode(), nil)
		}
	}
	var made []BlobID
	for nh, a := range w.adds {
		m, ok, err := meta(nh)
		if err != nil {
			return fail(err)
		}
		if ok {
			m.refs += a.refs
		} else {
			serial, staged := staged[nh]
			if !staged {
				return fail(fmt.Errorf("storage: apply: %s was not written", nh))
			}
			m = blobMeta{refs: a.refs, size: a.size, serial: serial}
			made = append(made, nh)
		}
		b.Set(blobKey(nh), m.encode(), nil)
	}
	b.Set(keyNextBlob, binary.AppendUvarint(nil, s.nextBlob.Load()), nil)
	if err := b.Commit(pebble.Sync); err != nil {
		return fail(err)
	}
	s.gen.Add(1)
	s.wmu.Unlock()
	for _, nh := range made {
		delete(staged, nh)
	}
	if len(drop) > 0 {
		db := s.data.NewBatch()
		defer db.Close()
		for _, serial := range drop {
			p := chunkPrefix(serial)
			db.DeleteRange(p, prefixEnd(p), nil)
		}
		return true, db.Commit(pebble.Sync)
	}
	return true, nil
}

// dropStaged removes the contents written for a unit that none took.
func (s *Store) dropStaged(staged map[BlobID]uint64) {
	if len(staged) == 0 {
		return
	}
	b := s.data.NewBatch()
	defer b.Close()
	for _, serial := range staged {
		p := chunkPrefix(serial)
		b.DeleteRange(p, prefixEnd(p), nil)
	}
	b.Commit(pebble.Sync)
}
