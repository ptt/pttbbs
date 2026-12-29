// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

// UpgradeTo writes a database of layout 3 as a new one of layout 4, the old
// one left as it is (the way back). Unlike Upgrade in place, the contents
// are read once in the order they are stored (each block of the contents
// database decompressed once), converted by several workers and written in
// order to the new database, which Pebble moves down without rewriting;
// nothing is deleted. Then every listing is written with its fields in
// UTF-8, its contents by their new hashes and its byte totals counted
// again.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"sort"
	"time"
	"unicode/utf8"

	"github.com/cockroachdb/pebble"

	"bof-site/big5uao"
	"bof/lib/textfix"
)

// oldBlob is a content of the old database and what it became. One slice
// of them, sorted as needed, is all that is kept in memory (no maps: some
// 100 bytes a content, a few GB for PTT).
type oldBlob struct {
	hash    BlobID
	meta    blobMeta
	newHash BlobID
	newSize uint64
	serial  uint64 // in the new database
}

// toBatch is a run of contents, read in order then converted by a worker.
type toBatch struct {
	recs   []oldBlob
	data   [][]byte // nil: missing (its chunks are gone)
	got    []uint64 // bytes of chunks found, for the missing
	hashes []BlobID
	stats  UpgradeStats // Stripped, Escaped
	done   chan struct{}
}

const (
	toBatchContents = 1024
	toBatchBytes    = 32 << 20
)

// UpgradeTo writes src (layout 3, opened with Upgrade and ReadOnly) into
// dst (new and empty) as layout 4.
func UpgradeTo(src, dst *Store, o UpgradeOptions) (UpgradeStats, error) {
	var st UpgradeStats
	say := sayer(o.ByRoot.Progress)
	if src.oldLayout == 0 || (src.oldEncoding != "big5" && src.oldEncoding != "utf8") {
		return st, fmt.Errorf("storage: upgrade: the source is not a database of layout %d", oldSchemaVersion)
	}
	if up, err := src.has(keyUpgrading); err != nil || up {
		return st, errors.New("storage: upgrade: the source was half upgraded in place: use a backup of before")
	}
	if found, err := hasKeys(dst.db, pList); err != nil || found {
		return st, errors.New("storage: upgrade: the destination is not empty")
	}
	utf := src.oldEncoding == "utf8"
	c := Codec{StorageUTF8: utf, MBUTF8: utf}
	start := time.Now()
	say("writing a %s database of layout %d as layout %d", src.oldEncoding, src.oldLayout, schemaVersion)
	cv, err := upgradeContentsTo(src, dst, c, o, &st, say)
	if err != nil {
		return st, err
	}
	say("contents: %s (%v)", st.Contents, time.Since(start).Round(time.Second))
	if err := upgradeIndexTo(src, dst, c, cv, &st, say); err != nil {
		return st, err
	}
	say("written as layout %d in %v: %s", schemaVersion, time.Since(start).Round(time.Second), st)
	return st, nil
}

func hasKeys(db *pebble.DB, p byte) (bool, error) {
	it, err := db.NewIter(&pebble.IterOptions{LowerBound: []byte{p}, UpperBound: []byte{p + 1}})
	if err != nil {
		return false, err
	}
	defer it.Close()
	return it.First(), it.Error()
}

// converted is what upgradeContentsTo made: the contents sorted by their
// old hash, and the next serial of dst.
type converted struct {
	recs []oldBlob
	next uint64
}

// find is what the content of old hash h became.
func (cv *converted) find(h BlobID) (*oldBlob, bool) {
	i := sort.Search(len(cv.recs), func(i int) bool { return bytes.Compare(cv.recs[i].hash[:], h[:]) >= 0 })
	if i < len(cv.recs) && cv.recs[i].hash == h {
		return &cv.recs[i], true
	}
	return nil, false
}

func upgradeContentsTo(src, dst *Store, c Codec, o UpgradeOptions, st *UpgradeStats,
	say func(string, ...any)) (*converted, error) {
	recs, err := oldBlobs(src)
	if err != nil {
		return nil, err
	}
	say("%d contents to convert", len(recs))
	workers := o.ByRoot.Workers
	if workers <= 0 {
		workers = max(1, runtime.NumCPU()-2)
	}

	// Read in order, convert in parallel, write in order.
	ordered := make(chan *toBatch, workers*2)
	work := make(chan *toBatch, workers*2)
	var readErr error
	go func() {
		defer close(ordered)
		defer close(work)
		readErr = readInOrder(src, recs, func(b *toBatch) {
			ordered <- b
			work <- b
		})
	}()
	for w := 0; w < workers; w++ {
		go func() {
			for b := range work {
				b.hashes = make([]BlobID, len(b.recs))
				for i, d := range b.data {
					if d == nil {
						b.hashes[i] = b.recs[i].hash
						continue
					}
					if o.StripNUL {
						if out, ok := textfix.StripNUL(d); ok {
							d = out
							b.stats.Stripped++
						}
					}
					if !utf8.Valid(d) && !big5uao.Valid(d) {
						b.stats.Escaped++
					}
					b.data[i] = c.ImportContent(d)
					b.hashes[i] = HashContent(b.data[i])
				}
				close(b.done)
			}
		}()
	}

	cv := &converted{recs: recs, next: 1}
	cs := &st.Contents
	wb := dst.data.NewBatch()
	defer func() { wb.Close() }()
	commit := func(force bool) error {
		if !force && wb.Len() < convertBatchSize {
			return nil
		}
		wo := pebble.NoSync
		if force {
			wo = pebble.Sync
		}
		if err := wb.Commit(wo); err != nil {
			return err
		}
		wb.Close()
		wb = dst.data.NewBatch()
		return nil
	}
	last, k := time.Now(), 0
	for b := range ordered {
		<-b.done
		st.Stripped += b.stats.Stripped
		st.Escaped += b.stats.Escaped
		for i := range b.recs {
			r := &recs[k] // b.recs are copies of recs[k...] in order
			k++
			r.newHash, r.serial = b.hashes[i], cv.next
			cv.next++
			if b.data[i] == nil {
				r.newSize = r.meta.size
				cs.Missing++ // left as it is: no chunks, as before
				say("content %s (serial %d) has %d of %d bytes: left as it is (gem.ctl find-content)",
					r.hash, r.meta.serial, b.got[i], r.meta.size)
				continue
			}
			r.newSize = uint64(len(b.data[i]))
			cs.Blobs++
			cs.BytesIn += r.meta.size
			cs.BytesOut += r.newSize
			if r.newHash != r.hash {
				cs.Changed++
			}
			if err := writeChunks(wb, r.serial, b.data[i]); err != nil {
				return nil, err
			}
			if err := commit(false); err != nil {
				return nil, err
			}
		}
		if time.Since(last) >= 30*time.Second {
			last = time.Now()
			say("%d/%d contents: %s", k, len(recs), *cs)
		}
	}
	if readErr != nil {
		return nil, readErr
	}
	// Contents that became the same: the first keeps its chunks.
	sort.Slice(recs, func(i, j int) bool {
		if c := bytes.Compare(recs[i].newHash[:], recs[j].newHash[:]); c != 0 {
			return c < 0
		}
		return recs[i].serial < recs[j].serial
	})
	for i := 1; i < len(recs); i++ {
		if recs[i].newHash != recs[i-1].newHash {
			continue
		}
		for j := uint32(0); uint64(j)*ChunkSize < recs[i].newSize || j == 0; j++ {
			wb.Delete(chunkKey(recs[i].serial, j), nil)
		}
		recs[i].serial = recs[i-1].serial
		cs.Merged++
	}
	if err := commit(true); err != nil {
		return nil, err
	}
	return cv, nil
}

// oldBlobs lists the contents of src by serial.
func oldBlobs(src *Store) ([]oldBlob, error) {
	var recs []oldBlob
	it, err := src.db.NewIter(&pebble.IterOptions{LowerBound: []byte{pBlob}, UpperBound: []byte{pBlob + 1}})
	if err != nil {
		return nil, err
	}
	for it.First(); it.Valid(); it.Next() {
		m, err := decodeBlobMeta(it.Value())
		if err != nil || len(it.Key()) != 1+len(BlobID{}) {
			it.Close()
			return nil, errorf(ErrCorruptRecord, "blob %x", it.Key())
		}
		r := oldBlob{meta: m}
		copy(r.hash[:], it.Key()[1:])
		recs = append(recs, r)
	}
	if err := it.Close(); err != nil {
		return nil, err
	}
	sort.Slice(recs, func(i, j int) bool { return recs[i].meta.serial < recs[j].meta.serial })
	return recs, nil
}

// readInOrder reads the contents of recs (by serial) with one iterator, in
// batches; a content not whole is nil.
func readInOrder(src *Store, recs []oldBlob, emit func(*toBatch)) error {
	it, err := src.data.NewIter(&pebble.IterOptions{LowerBound: []byte{pChunk}, UpperBound: []byte{pChunk + 1}})
	if err != nil {
		return err
	}
	defer it.Close()
	b := &toBatch{done: make(chan struct{})}
	size := 0
	for _, r := range recs {
		p := chunkPrefix(r.meta.serial)
		var data []byte
		if it.SeekGE(p) {
			data = make([]byte, 0, r.meta.size)
			for ; it.Valid() && bytes.HasPrefix(it.Key(), p); it.Next() {
				data = append(data, it.Value()...)
			}
		}
		if err := it.Error(); err != nil {
			return err
		}
		got := uint64(len(data))
		if got != r.meta.size {
			data = nil
		}
		b.recs = append(b.recs, r)
		b.data = append(b.data, data)
		b.got = append(b.got, got)
		size += len(data)
		if len(b.recs) >= toBatchContents || size >= toBatchBytes {
			emit(b)
			b, size = &toBatch{done: make(chan struct{})}, 0
		}
	}
	if len(b.recs) > 0 {
		emit(b)
	}
	return nil
}

// upgradeIndexTo writes the index of dst: the listings in layout 4 with
// the contents as converted and their totals again, the contents, the
// locks (reasons in UTF-8) and the rest as they are.
func upgradeIndexTo(src, dst *Store, c Codec, cv *converted, st *UpgradeStats, say func(string, ...any)) error {
	b := dst.db.NewBatch()
	defer func() { b.Close() }()
	flush := func(force bool) error {
		if !force && b.Len() < upgradeBatch {
			return nil
		}
		wo := pebble.NoSync
		if force {
			wo = pebble.Sync
		}
		if err := b.Commit(wo); err != nil {
			return err
		}
		b.Close()
		b = dst.db.NewBatch()
		return nil
	}
	// As they are: roots, references of listings, the trash, listings to
	// free, and the next listing ID.
	for _, p := range []byte{pRoot, pRef, pTrash, pFree} {
		it, err := src.db.NewIter(&pebble.IterOptions{LowerBound: []byte{p}, UpperBound: []byte{p + 1}})
		if err != nil {
			return err
		}
		for it.First(); it.Valid(); it.Next() {
			if err := b.Set(it.Key(), it.Value(), nil); err != nil {
				it.Close()
				return err
			}
			if err := flush(false); err != nil {
				it.Close()
				return err
			}
		}
		if err := it.Close(); err != nil {
			return err
		}
	}
	if v, err := getCopy(src.db, keyNextID); err == nil {
		b.Set(keyNextID, v, nil)
	} else if !errors.Is(err, pebble.ErrNotFound) {
		return err
	}
	for _, l := range src.RootLocks() {
		l.Reason = c.ImportText([]byte(l.Reason))
		b.Set(lockKey(l.Root), encodeLock(l), nil)
		st.Locks++
	}
	// cv.recs are by new hash here: a key a run, references summed.
	for i := 0; i < len(cv.recs); {
		r := &cv.recs[i]
		m := blobMeta{size: r.newSize, serial: r.serial}
		for ; i < len(cv.recs) && cv.recs[i].newHash == r.newHash; i++ {
			m.refs += cv.recs[i].meta.refs
		}
		if err := b.Set(blobKey(r.newHash), m.encode(), nil); err != nil {
			return err
		}
		if err := flush(false); err != nil {
			return err
		}
	}
	sort.Slice(cv.recs, func(i, j int) bool { return bytes.Compare(cv.recs[i].hash[:], cv.recs[j].hash[:]) < 0 })

	// The listings, each after those below it (shared ones once).
	totals := map[ListingID]Totals{}
	busy := map[ListingID]bool{}
	last := time.Now()
	var write func(id ListingID) (Totals, error)
	write = func(id ListingID) (Totals, error) {
		if t, ok := totals[id]; ok {
			return t, nil
		}
		if busy[id] {
			return Totals{}, errorf(ErrCorruptRecord, "listing %d is below itself", id)
		}
		busy[id] = true
		defer delete(busy, id)
		v, err := getCopy(src.db, idKey(pList, id))
		if err != nil {
			return Totals{}, errorf(ErrCorruptRecord, "listing %d: %v", id, err)
		}
		var l *Listing
		if len(v) > 0 && v[0] == listingVersion {
			l, err = decodeListing(v)
		} else {
			l, err = decodeListingV3(v, c)
		}
		if err != nil {
			return Totals{}, errorf(ErrCorruptRecord, "listing %d: %v", id, err)
		}
		for i := range l.Entries {
			e := &l.Entries[i]
			switch e.Kind {
			case KindFile:
				if r, ok := cv.find(e.Blob); ok {
					e.Blob, e.Size = r.newHash, r.newSize
				}
			case KindDir:
				if e.Sub, err = write(e.Child); err != nil {
					return Totals{}, err
				}
			}
		}
		l.Recount()
		if err := b.Set(idKey(pList, id), encodeListing(l), nil); err != nil {
			return Totals{}, err
		}
		totals[id] = l.Totals
		st.Listings++
		st.Entries += uint64(len(l.Entries))
		if time.Since(last) >= 30*time.Second {
			last = time.Now()
			say("%d listings written", st.Listings)
		}
		return l.Totals, flush(false)
	}
	it, err := src.db.NewIter(&pebble.IterOptions{LowerBound: []byte{pList}, UpperBound: []byte{pList + 1}})
	if err != nil {
		return err
	}
	for it.First(); it.Valid(); it.Next() {
		if len(it.Key()) != 9 {
			continue
		}
		if _, err := write(ListingID(binary.BigEndian.Uint64(it.Key()[1:]))); err != nil {
			it.Close()
			return err
		}
	}
	if err := it.Close(); err != nil {
		return err
	}
	say("%d listings written (%d entries)", st.Listings, st.Entries)
	b.Set(keyNextBlob, binary.AppendUvarint(nil, cv.next), nil)
	b.Set(keyVersion, binary.AppendUvarint(nil, schemaVersion), nil)
	return flush(true)
}
