// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/cockroachdb/pebble"
)

// Patch is what a conversion changes, made by PlanConvert from a backup:
// the new content of each content that changes, keyed by the hash of the
// old one, and how it was made (the arguments of gem.ctl convert-plan),
// for ApplyPatch to convert the contents made after it the same way.
//
// Keys: P + old hash: new content; S + hash: a content the backup did not
// have whole (ApplyPatch converts it as made after the plan); Mspec: the
// arguments (JSON); Mlast: the last serial read; Mcomplete: present once a
// plan read up to the end.
type Patch struct {
	db   *pebble.DB
	done func()
}

var (
	keyPatchSpec     = []byte("Mspec")
	keyPatchLast     = []byte("Mlast")
	keyPatchComplete = []byte("Mcomplete")
)

const (
	pPatch   = 'P'
	pSkipped = 'S'
)

func patchKey(h BlobID) []byte { return append([]byte{pPatch}, h[:]...) }

// OpenPatch opens (making it if needed) the patch in dir.
func OpenPatch(dir string, readOnly bool) (*Patch, error) {
	po := &pebble.Options{ReadOnly: readOnly, Logger: quietLogger{}, Levels: make([]pebble.LevelOptions, 7)}
	for i := range po.Levels {
		po.Levels[i].FilterPolicy = bloomFilter
		po.Levels[i].Compression = pebble.ZstdCompression
	}
	db, done, err := openPebble(dir, po)
	if err != nil {
		return nil, err
	}
	return &Patch{db: db, done: done}, nil
}

// Close closes the patch.
func (p *Patch) Close() error {
	err := p.db.Close()
	p.done()
	return err
}

// Spec returns the arguments the patch was made with (nil for a new one).
func (p *Patch) Spec() ([]string, error) {
	v, err := getCopy(p.db, keyPatchSpec)
	if errors.Is(err, pebble.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var spec []string
	return spec, json.Unmarshal(v, &spec)
}

// SetSpec records the arguments of a new patch.
func (p *Patch) SetSpec(spec []string) error {
	v, err := json.Marshal(spec)
	if err != nil {
		return err
	}
	return p.db.Set(keyPatchSpec, v, pebble.Sync)
}

// SetDirect makes a new patch direct: nothing planned, so that applying it
// converts every content (as if all were made after the plan).
func (p *Patch) SetDirect() error {
	b := p.db.NewBatch()
	defer b.Close()
	b.Set(keyPatchLast, binary.AppendUvarint(nil, 0), nil)
	b.Set(keyPatchComplete, []byte{1}, nil)
	return b.Commit(pebble.Sync)
}

// Progress is the last serial a plan read, and whether it read all there
// was then.
func (p *Patch) Progress() (last uint64, complete bool, err error) {
	if last, err = readUvarint(p.db, keyPatchLast); err != nil {
		return 0, false, err
	}
	_, err = getCopy(p.db, keyPatchComplete)
	if errors.Is(err, pebble.ErrNotFound) {
		return last, false, nil
	}
	return last, err == nil, err
}

// Get returns the new content of the content h, if the patch changes it.
func (p *Patch) Get(h BlobID) ([]byte, bool, error) {
	v, err := getCopy(p.db, patchKey(h))
	if errors.Is(err, pebble.ErrNotFound) {
		return nil, false, nil
	}
	return v, err == nil, err
}

// Skipped returns the contents the plan could not read whole.
func (p *Patch) Skipped() (map[BlobID]bool, error) {
	out := map[BlobID]bool{}
	it, err := p.db.NewIter(&pebble.IterOptions{LowerBound: []byte{pSkipped}, UpperBound: []byte{pSkipped + 1}})
	if err != nil {
		return nil, err
	}
	defer it.Close()
	for it.First(); it.Valid(); it.Next() {
		var h BlobID
		copy(h[:], it.Key()[1:])
		out[h] = true
	}
	return out, it.Error()
}

// Hashes returns the old hashes of what the patch changes.
func (p *Patch) Hashes() (map[BlobID]bool, error) {
	out := map[BlobID]bool{}
	it, err := p.db.NewIter(&pebble.IterOptions{LowerBound: []byte{pPatch}, UpperBound: []byte{pPatch + 1}})
	if err != nil {
		return nil, err
	}
	defer it.Close()
	for it.First(); it.Valid(); it.Next() {
		var h BlobID
		copy(h[:], it.Key()[1:])
		out[h] = true
	}
	return out, it.Error()
}

// Select picks the contents a conversion reads (nil: all).
type Select func(h BlobID, size uint64) bool

// ConvertFunc returns data converted and whether it changed (it may return
// data itself when not); an error stops the conversion.
type ConvertFunc func(data []byte) ([]byte, bool, error)

// PlanConvert reads the contents of src (a backup, read while the site
// runs) made after what p has read, those sel picks, and keeps in p the new
// content of each that fn changes. It stops after limit changes (0: none),
// leaving p incomplete; run again (on the same or a newer backup of the
// same database) to go on.
func PlanConvert(src *Store, p *Patch, sel Select, fn ConvertFunc, limit uint64, progress func(string)) (ConvertStats, error) {
	var st ConvertStats
	say := func(format string, args ...any) {
		if progress != nil {
			progress(fmt.Sprintf(format, args...))
		}
	}
	last, _, err := p.Progress()
	if err != nil {
		return st, err
	}
	all, err := src.blobsBySerial(last)
	if err != nil {
		return st, err
	}
	end, total := last, len(all)
	recs := all[:0:0]
	for _, r := range all {
		end = max(end, r.meta.serial)
		if sel == nil || sel(r.hash, r.meta.size) {
			recs = append(recs, r)
		}
	}
	all = nil
	say("%d contents after serial %d, %d picked", total, last, len(recs))
	// Not complete until this pass ends.
	if err := p.db.Delete(keyPatchComplete, pebble.Sync); err != nil {
		return st, err
	}

	b := p.db.NewBatch()
	defer func() { b.Close() }()
	commit := func(serial uint64, sync bool) error {
		if err := b.Set(keyPatchLast, binary.AppendUvarint(nil, serial), nil); err != nil {
			return err
		}
		opt := pebble.NoSync
		if sync {
			opt = pebble.Sync
		}
		if err := b.Commit(opt); err != nil {
			return err
		}
		b.Close()
		b = p.db.NewBatch()
		return nil
	}
	r := &rate{start: time.Now()}
	errLimit := errors.New("limit")
	err = src.readInOrder(recs, func(rec *blobRec, data []byte) error {
		st.Blobs++
		st.BytesIn += uint64(len(data))
		r.n, r.b = st.Blobs, st.BytesIn
		if st.Blobs%100000 == 0 {
			say("%d of %d contents (%s; %s)", st.Blobs, len(recs), st, r)
		}
		out, ok, err := fn(data)
		if err != nil {
			return err
		}
		if ok && HashContent(out) != rec.hash {
			st.Changed++
			st.BytesOut += uint64(len(out))
			if err := b.Set(patchKey(rec.hash), out, nil); err != nil {
				return err
			}
		}
		if limit > 0 && st.Changed >= limit {
			if err := commit(rec.meta.serial, true); err != nil {
				return err
			}
			return errLimit
		}
		if b.Len() >= convertBatchSize || st.Blobs%10000 == 0 {
			return commit(rec.meta.serial, false)
		}
		return nil
	}, func(rec *blobRec, n int) error {
		// A backup taken while contents were removed (before 2026-12-04)
		// may lack the chunks of one its index still has: apply reads it
		// from the database instead.
		st.Missing++
		say("blob %s has %d of %d bytes in the backup: left to convert-apply", rec.hash, n, rec.meta.size)
		return b.Set(append([]byte{pSkipped}, rec.hash[:]...), nil, nil)
	})
	if errors.Is(err, errLimit) {
		say("stopped after %d changes (-limit); the patch is incomplete", st.Changed)
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := b.Set(keyPatchComplete, []byte{1}, nil); err != nil {
		return st, err
	}
	return st, commit(end, true)
}

// RootBlobs returns the contents the files of the areas roots (and their
// trash) have.
func (s *Store) RootBlobs(roots []string) (map[BlobID]bool, error) {
	out := map[BlobID]bool{}
	v := s.View()
	defer v.Close()
	seen := map[ListingID]bool{}
	var walk func(l *Listing) error
	walk = func(l *Listing) error {
		for i := range l.Entries {
			e := &l.Entries[i]
			switch e.Kind {
			case KindFile:
				out[e.Blob] = true
			case KindDir:
				if seen[e.Child] {
					continue
				}
				seen[e.Child] = true
				sub, err := v.Dir(e)
				if err != nil {
					return err
				}
				if err := walk(sub); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for _, root := range roots {
		for _, r := range []string{root, TrashRoot(root)} {
			l, err := v.List(r, nil)
			if errors.Is(err, ErrNoRoot) && r != root {
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("%s: %w", r, err)
			}
			if err := walk(l); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// StripNUL drops the NUL bytes of data if it is text without them (valid
// Big5-UAO or UTF-8), as old disk damage left in some files.
func StripNUL(data []byte) ([]byte, bool) {
	if bytes.IndexByte(data, 0) < 0 {
		return data, false
	}
	out := bytes.ReplaceAll(data, []byte{0}, nil)
	if !isText(out) {
		return data, false
	}
	return out, true
}
