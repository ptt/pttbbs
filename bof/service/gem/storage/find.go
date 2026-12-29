// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"encoding/binary"
	"slices"

	"github.com/cockroachdb/pebble"
)

// Place is where a listing is: an area and the path of names down to it.
type Place struct {
	Root string
	Path []string
}

// FindBlobs calls fn for each file whose content is in set, with each place
// of its listing (a listing shared by copies has several). It reads the
// listings once in the order kept, rather than walking every area (which
// reads shared trees again for each place, in no order on the disk).
func (s *Store) FindBlobs(set map[BlobID]bool, fn func(places []Place, e *Entry) error) error {
	snap := s.db.NewSnapshot()
	defer snap.Close()
	type edge struct {
		parent ListingID
		name   string
	}
	type found struct {
		id ListingID
		e  Entry
	}
	parents := map[ListingID][]edge{}
	var hits []found
	it, err := snap.NewIter(&pebble.IterOptions{LowerBound: []byte{pList}, UpperBound: []byte{pList + 1}})
	if err != nil {
		return err
	}
	for it.First(); it.Valid(); it.Next() {
		id := ListingID(binary.BigEndian.Uint64(it.Key()[1:]))
		l, err := decodeListing(it.Value())
		if err != nil {
			it.Close()
			return errorf(ErrCorruptRecord, "listing %d: %v", id, err)
		}
		for i := range l.Entries {
			e := &l.Entries[i]
			switch e.Kind {
			case KindDir:
				parents[e.Child] = append(parents[e.Child], edge{id, e.Name()})
			case KindFile:
				if set[e.Blob] {
					hits = append(hits, found{id, *e})
				}
			}
		}
	}
	if err := it.Close(); err != nil {
		return err
	}
	tops := map[ListingID][]string{}
	it, err = snap.NewIter(&pebble.IterOptions{LowerBound: []byte{pRoot}, UpperBound: []byte{pRoot + 1}})
	if err != nil {
		return err
	}
	for it.First(); it.Valid(); it.Next() {
		if id, n := binary.Uvarint(it.Value()); n > 0 {
			tops[ListingID(id)] = append(tops[ListingID(id)], string(it.Value()[n:]))
		}
	}
	if err := it.Close(); err != nil {
		return err
	}

	memo := map[ListingID][]Place{}
	var places func(id ListingID, depth int) []Place
	places = func(id ListingID, depth int) []Place {
		if p, ok := memo[id]; ok {
			return p
		}
		memo[id] = nil // a cycle (corrupt) ends here
		var out []Place
		for _, root := range tops[id] {
			out = append(out, Place{Root: root})
		}
		if depth < MaxListDepth {
			for _, e := range parents[id] {
				for _, p := range places(e.parent, depth+1) {
					out = append(out, Place{Root: p.Root, Path: append(slices.Clone(p.Path), e.name)})
				}
			}
		}
		memo[id] = out
		return out
	}
	for i := range hits {
		if err := fn(places(hits[i].id, 0), &hits[i].e); err != nil {
			return err
		}
	}
	return nil
}

// MaxListDepth bounds the paths FindBlobs follows up.
const MaxListDepth = 256
