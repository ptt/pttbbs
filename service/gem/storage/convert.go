// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

// Convert copies a database into a new one, passing every content, header
// and lock through a Converter (e.g. SGR 66, or Big5 to UTF-8). Listings
// keep their IDs, so trees shared by copies stay shared; only the files,
// headers and byte totals above them change. The contents are written in
// order into the new contents.pebble, as an import writes them.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"

	"github.com/cockroachdb/pebble"
)

// Converter converts what Convert copies; nil funcs leave it as it is.
type Converter struct {
	// Content returns data converted and whether it changed; it may return
	// data itself when not.
	Content func(data []byte) ([]byte, bool)
	// Header converts h in place and tells whether it changed it.
	Header func(h *Header) bool
	// Text converts the free text of a lock (who, why).
	Text func(s string) string
}

// ConvertStats tells what Convert did.
type ConvertStats struct {
	Blobs    uint64 // contents read
	Changed  uint64 // contents fn changed
	Merged   uint64 // changed into a content stored already
	BytesIn  uint64 // of the contents read
	BytesOut uint64 // of the contents written
	Listings uint64 // listings copied
	Updated  uint64 // listings whose entries or totals changed
	Headers  uint64 // entries whose header changed
}

func (s ConvertStats) String() string {
	return fmt.Sprintf("contents=%d changed=%d merged=%d bytes=%d->%d listings=%d updated=%d headers=%d",
		s.Blobs, s.Changed, s.Merged, s.BytesIn, s.BytesOut, s.Listings, s.Updated, s.Headers)
}

// convertBatchSize is when a batch of Convert is committed.
const convertBatchSize = 64 << 20

// newBlob is what an old content became.
type newBlob struct {
	hash BlobID
	size uint64
}

// Convert copies src (a backup, or a database nobody writes) into dst, a
// new empty database, as c converts it. progress, if not nil, is told how
// far it is.
func Convert(src, dst *Store, c Converter, progress func(string)) (ConvertStats, error) {
	var st ConvertStats
	say := func(format string, args ...any) {
		if progress != nil {
			progress(fmt.Sprintf(format, args...))
		}
	}
	if dst.opts.ReadOnly {
		return st, errors.New("storage: convert: the new database is read only")
	}
	if err := dst.mustBeEmpty(); err != nil {
		return st, err
	}
	dst.wmu.Lock()
	defer dst.wmu.Unlock()

	say("converting the contents")
	remap, err := convertBlobs(src, dst, c.Content, &st, say)
	if err != nil {
		return st, err
	}
	say("%s; computing the totals", st)
	deltas, err := byteDeltas(src, remap)
	if err != nil {
		return st, err
	}
	say("copying the listings")
	if err := copyListings(src, dst, c.Header, remap, deltas, &st, say); err != nil {
		return st, err
	}
	say("copying the rest of the index")
	if err := copyIndexRest(src, dst, c.Text); err != nil {
		return st, err
	}
	if err := dst.data.Flush(); err != nil {
		return st, err
	}
	if err := dst.db.Flush(); err != nil {
		return st, err
	}
	dst.nextID.Store(src.nextID.Load())
	return st, dst.loadLocks()
}

// mustBeEmpty refuses a database holding anything but its metadata.
func (s *Store) mustBeEmpty() error {
	for _, db := range []*pebble.DB{s.db, s.data} {
		it, err := db.NewIter(nil)
		if err != nil {
			return err
		}
		for it.First(); it.Valid(); it.Next() {
			if !bytes.Equal(it.Key(), keyVersion) && !bytes.Equal(it.Key(), keyEncoding) {
				it.Close()
				return errors.New("storage: convert: the new database is not empty")
			}
		}
		if err := it.Close(); err != nil {
			return err
		}
	}
	return nil
}

// convertBlobs writes the contents of src, converted, into dst in the order
// of their serials (read in order too), and returns what each changed one
// became. Contents that end up the same are stored once, their references
// added up.
func convertBlobs(src, dst *Store, fn func([]byte) ([]byte, bool), st *ConvertStats, say func(string, ...any)) (map[BlobID]newBlob, error) {
	type oldBlob struct {
		serial uint64
		hash   BlobID
		meta   blobMeta
	}
	var olds []oldBlob
	it, err := src.db.NewIter(&pebble.IterOptions{LowerBound: []byte{pBlob}, UpperBound: []byte{pBlob + 1}})
	if err != nil {
		return nil, err
	}
	for it.First(); it.Valid(); it.Next() {
		m, err := decodeBlobMeta(it.Value())
		if err != nil || len(it.Key()) != 1+len(BlobID{}) {
			it.Close()
			return nil, errorf(ErrCorruptRecord, "blob %x", it.Key()[1:])
		}
		o := oldBlob{serial: m.serial, meta: m}
		copy(o.hash[:], it.Key()[1:])
		olds = append(olds, o)
	}
	if err := it.Close(); err != nil {
		return nil, err
	}
	slices.SortFunc(olds, func(a, b oldBlob) int {
		switch {
		case a.serial < b.serial:
			return -1
		case a.serial > b.serial:
			return 1
		}
		return 0
	})
	say("%d contents to read", len(olds))

	data, err := src.data.NewIter(&pebble.IterOptions{LowerBound: []byte{pChunk}, UpperBound: []byte{pChunk + 1}})
	if err != nil {
		return nil, err
	}
	defer data.Close()

	remap := map[BlobID]newBlob{}
	// The metas of the changed contents, written at the end: an unchanged
	// content may still turn out to be the same as one.
	changed := map[BlobID]*blobMeta{}
	serial := uint64(1)
	cb := dst.data.NewBatch()
	ib := dst.db.NewIndexedBatch()
	defer func() { cb.Close(); ib.Close() }()
	commit := func(force bool) error {
		if !force && cb.Len() < convertBatchSize && ib.Len() < convertBatchSize {
			return nil
		}
		// Contents before what refers to them.
		if err := cb.Commit(pebble.NoSync); err != nil {
			return err
		}
		if err := ib.Commit(pebble.NoSync); err != nil {
			return err
		}
		cb.Close()
		ib.Close()
		cb, ib = dst.data.NewBatch(), dst.db.NewIndexedBatch()
		return nil
	}
	store := func(content []byte) (uint64, error) {
		s := serial
		serial++
		st.BytesOut += uint64(len(content))
		return s, writeChunks(cb, s, content)
	}

	var buf []byte
	for n, o := range olds {
		p := chunkPrefix(o.serial)
		buf = buf[:0]
		for ok := data.SeekGE(p); ok && bytes.HasPrefix(data.Key(), p); ok = data.Next() {
			buf = append(buf, data.Value()...)
		}
		if err := data.Error(); err != nil {
			return nil, err
		}
		if uint64(len(buf)) != o.meta.size {
			return nil, errorf(ErrCorruptRecord, "blob %s has %d of %d bytes", o.hash, len(buf), o.meta.size)
		}
		st.Blobs++
		st.BytesIn += o.meta.size
		if n%100000 == 0 && n > 0 {
			say("%d of %d contents (%s)", n, len(olds), st)
		}

		out, ok := buf, false
		if fn != nil {
			out, ok = fn(buf)
		}
		h := o.hash
		if ok {
			h = HashContent(out)
			ok = h != o.hash
		}
		if !ok {
			if m := changed[h]; m != nil {
				m.refs += o.meta.refs
				st.Merged++
				continue
			}
			s, err := store(buf)
			if err != nil {
				return nil, err
			}
			m := blobMeta{refs: o.meta.refs, size: o.meta.size, serial: s}
			if err := ib.Set(blobKey(h), m.encode(), nil); err != nil {
				return nil, err
			}
		} else {
			st.Changed++
			remap[o.hash] = newBlob{hash: h, size: uint64(len(out))}
			if m := changed[h]; m != nil {
				m.refs += o.meta.refs
				st.Merged++
				continue
			}
			v, closer, err := ib.Get(blobKey(h))
			if err == nil {
				m, derr := decodeBlobMeta(v)
				closer.Close()
				if derr != nil {
					return nil, derr
				}
				m.refs += o.meta.refs
				st.Merged++
				if err := ib.Set(blobKey(h), m.encode(), nil); err != nil {
					return nil, err
				}
				continue
			}
			if !errors.Is(err, pebble.ErrNotFound) {
				return nil, err
			}
			s, err := store(out)
			if err != nil {
				return nil, err
			}
			changed[h] = &blobMeta{refs: o.meta.refs, size: uint64(len(out)), serial: s}
		}
		if err := commit(false); err != nil {
			return nil, err
		}
	}
	for h, m := range changed {
		if err := ib.Set(blobKey(h), m.encode(), nil); err != nil {
			return nil, err
		}
	}
	if err := ib.Set(keyNextBlob, binary.AppendUvarint(nil, serial), nil); err != nil {
		return nil, err
	}
	if err := commit(true); err != nil {
		return nil, err
	}
	dst.nextBlob.Store(serial)
	return remap, nil
}

// byteDeltas returns how much the bytes of each listing (its subtree)
// change with remap; listings that do not change are left out.
func byteDeltas(src *Store, remap map[BlobID]newBlob) (map[ListingID]int64, error) {
	deltas := map[ListingID]int64{}
	if len(remap) == 0 {
		return deltas, nil
	}
	type node struct {
		own  int64
		kids []ListingID
	}
	nodes := map[ListingID]*node{}
	it, err := src.db.NewIter(&pebble.IterOptions{LowerBound: []byte{pList}, UpperBound: []byte{pList + 1}})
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

// copyListings writes the listings of src into dst under the same IDs,
// with the headers converted, the files remapped and the byte totals moved
// by deltas.
func copyListings(src, dst *Store, header func(*Header) bool, remap map[BlobID]newBlob, deltas map[ListingID]int64, st *ConvertStats, say func(string, ...any)) error {
	it, err := src.db.NewIter(&pebble.IterOptions{LowerBound: []byte{pList}, UpperBound: []byte{pList + 1}})
	if err != nil {
		return err
	}
	defer it.Close()
	b := dst.db.NewBatch()
	defer func() { b.Close() }()
	for it.First(); it.Valid(); it.Next() {
		st.Listings++
		if st.Listings%1000000 == 0 {
			say("%d listings", st.Listings)
		}
		id := ListingID(binary.BigEndian.Uint64(it.Key()[1:]))
		v := it.Value()
		if len(remap) > 0 || header != nil {
			l, err := decodeListing(v)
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
				if header != nil && header(&e.Header) {
					st.Headers++
					updated = true
				}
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
			if updated {
				v = encodeListing(l)
				st.Updated++
			}
		}
		if err := b.Set(it.Key(), v, nil); err != nil {
			return err
		}
		if b.Len() >= convertBatchSize {
			if err := b.Commit(pebble.NoSync); err != nil {
				return err
			}
			b.Close()
			b = dst.db.NewBatch()
		}
	}
	if err := it.Error(); err != nil {
		return err
	}
	return b.Commit(pebble.NoSync)
}

// copyIndexRest copies the keys of the index that do not refer to
// contents (roots, reference counts of listings, trash, locks, the next
// listing ID) as they are, but the text of locks.
func copyIndexRest(src, dst *Store, text func(string) string) error {
	it, err := src.db.NewIter(nil)
	if err != nil {
		return err
	}
	defer it.Close()
	b := dst.db.NewBatch()
	defer func() { b.Close() }()
	for it.First(); it.Valid(); it.Next() {
		k := it.Key()
		switch {
		case len(k) == 0, k[0] == pBlob, k[0] == pList:
			continue
		case k[0] == pMeta && !bytes.Equal(k, keyNextID):
			continue
		}
		v := it.Value()
		if k[0] == pLock && text != nil {
			if l, ok := decodeLock(v); ok {
				l.By, l.Reason = text(l.By), text(l.Reason)
				v = encodeLock(l)
			}
		}
		if err := b.Set(k, v, nil); err != nil {
			return err
		}
		if b.Len() >= convertBatchSize {
			if err := b.Commit(pebble.NoSync); err != nil {
				return err
			}
			b.Close()
			b = dst.db.NewBatch()
		}
	}
	if err := it.Error(); err != nil {
		return err
	}
	return b.Commit(pebble.Sync)
}
