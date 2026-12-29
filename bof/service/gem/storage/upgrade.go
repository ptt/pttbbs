// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

// Upgrading a database of layout 3 (the bytes of the BBS: fileheader_t as
// they were, contents in the storage encoding of the site) to layout 4
// (fields in UTF-8, contents in UTF-8) in place, with gem.svc stopped:
//
//  1. every listing is rewritten with the fields of its fileheader_t, its
//     texts decoded from the encoding of the database (M encoding), and so
//     are the reasons of the locks;
//  2. listings left to free are freed;
//  3. on a Big5 database, the contents are converted by ApplyPatchByRoot
//     (Codec.ImportContent: Big5-UAO text to UTF-8, split characters as
//     SGR 66, bytes that are not text as escapes, written back as they
//     were), which fixes the byte totals above them.
//
// Each step can be run again: rewritten listings are skipped by their
// version, and contents in UTF-8 are kept as they are by ImportContent,
// so a run that stopped is finished by running it again.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cockroachdb/pebble"

	"bof-site/big5uao"
	"bof/lib/textfix"
)

// UpgradeOptions control Upgrade.
type UpgradeOptions struct {
	StripNUL bool // drop the NUL bytes of text contents first (old disk damage)
	ByRoot   ByRootOptions
}

// UpgradeStats tell what Upgrade did.
type UpgradeStats struct {
	Listings uint64 // rewritten
	Entries  uint64 // in them
	Freed    int    // listings left to free, freed
	Locks    int    // reasons converted
	Stripped uint64 // contents whose NUL bytes were dropped
	Escaped  uint64 // contents with bytes that are not text (escapes)
	Contents ConvertStats
}

func (s UpgradeStats) String() string {
	return fmt.Sprintf("listings=%d entries=%d freed=%d locks=%d stripped=%d escaped=%d %s",
		s.Listings, s.Entries, s.Freed, s.Locks, s.Stripped, s.Escaped, s.Contents)
}

// upgradeBatch is when a batch of rewritten listings is committed.
const upgradeBatch = 32 << 20

// Upgrade brings s (opened with Options.Upgrade and NoReaper, nobody else
// having it open) to layout schemaVersion; see above.
func Upgrade(s *Store, o UpgradeOptions) (UpgradeStats, error) {
	var st UpgradeStats
	say := sayer(o.ByRoot.Progress)
	if !s.opts.Upgrade || !s.opts.NoReaper || s.opts.ReadOnly {
		return st, errors.New("storage: upgrade: open with Upgrade and NoReaper, not read only")
	}
	if s.oldLayout == 0 {
		return st, fmt.Errorf("storage: upgrade: already layout %d", schemaVersion)
	}
	if s.oldEncoding != "big5" && s.oldEncoding != "utf8" {
		return st, fmt.Errorf("storage: upgrade: unknown encoding %q", s.oldEncoding)
	}
	utf := s.oldEncoding == "utf8"
	c := Codec{StorageUTF8: utf, MBUTF8: utf}
	if err := s.db.Set(keyUpgrading, []byte{1}, pebble.Sync); err != nil {
		return st, err
	}
	start := time.Now()
	say("upgrading a %s database of layout %d", s.oldEncoding, s.oldLayout)

	if err := s.upgradeListings(c, &st, say); err != nil {
		return st, err
	}
	say("%d listings rewritten (%d entries) (%v)", st.Listings, st.Entries, time.Since(start).Round(time.Second))
	n, err := s.upgradeLocks(c)
	if err != nil {
		return st, err
	}
	st.Locks = n
	if st.Freed, err = s.FreeAll(); err != nil {
		return st, err
	}
	say("%d listings freed (%v)", st.Freed, time.Since(start).Round(time.Second))

	if !utf {
		dir, err := os.MkdirTemp("", "gem-upgrade-")
		if err != nil {
			return st, err
		}
		defer os.RemoveAll(dir)
		p, err := OpenPatch(dir, false)
		if err != nil {
			return st, err
		}
		defer p.Close()
		if err := p.SetDirect(); err != nil {
			return st, err
		}
		fn := func(data []byte) ([]byte, bool, error) {
			changed := false
			if o.StripNUL {
				if out, ok := textfix.StripNUL(data); ok {
					data, changed = out, true
					st.Stripped++
				}
			}
			if !utf8.Valid(data) && !big5uao.Valid(data) {
				st.Escaped++
			}
			out := c.ImportContent(data)
			return out, changed || !bytes.Equal(out, data), nil
		}
		// fn runs under a lock (converter.fnMu): it counts without one.
		by := o.ByRoot
		by.Resume = upgradeResume{s}
		if st.Contents, err = ApplyPatchByRoot(s, p, nil, fn, by); err != nil {
			return st, err
		}
	}

	b := s.db.NewBatch()
	defer b.Close()
	b.Delete(keyEncoding, nil)
	b.Delete(keyUpgrading, nil)
	b.DeleteRange(keyUpgradeDone, prefixEnd(keyUpgradeDone), nil)
	b.Set(keyVersion, binary.AppendUvarint(nil, schemaVersion), nil)
	if err := b.Commit(pebble.Sync); err != nil {
		return st, err
	}
	s.oldLayout = 0
	say("upgraded to layout %d in %v: %s", schemaVersion, time.Since(start).Round(time.Second), st)
	return st, nil
}

// upgradeListings rewrites the listings of layout 3 (or 2).
func (s *Store) upgradeListings(c Codec, st *UpgradeStats, say func(string, ...any)) error {
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: []byte{pList}, UpperBound: []byte{pList + 1}})
	if err != nil {
		return err
	}
	defer it.Close()
	b := s.db.NewBatch()
	defer func() { b.Close() }()
	last := time.Now()
	for it.First(); it.Valid(); it.Next() {
		v := it.Value()
		if len(v) > 0 && v[0] == listingVersion {
			continue
		}
		l, err := decodeListingV3(v, c)
		if err != nil {
			return errorf(ErrCorruptRecord, "listing %x: %v", it.Key()[1:], err)
		}
		if err := b.Set(it.Key(), encodeListing(l), nil); err != nil {
			return err
		}
		st.Listings++
		st.Entries += uint64(len(l.Entries))
		if b.Len() >= upgradeBatch {
			if err := b.Commit(pebble.NoSync); err != nil {
				return err
			}
			b.Close()
			b = s.db.NewBatch()
		}
		if time.Since(last) >= 30*time.Second {
			last = time.Now()
			say("%d listings rewritten", st.Listings)
		}
	}
	if err := it.Error(); err != nil {
		return err
	}
	return b.Commit(pebble.Sync)
}

// upgradeLocks converts the reasons of the locks to UTF-8.
func (s *Store) upgradeLocks(c Codec) (int, error) {
	n := 0
	for _, l := range s.RootLocks() {
		r := c.ImportText([]byte(l.Reason))
		if r == l.Reason {
			continue
		}
		l.Reason = r
		if err := s.db.Set(lockKey(l.Root), encodeLock(l), pebble.Sync); err != nil {
			return n, err
		}
		s.lockMu.Lock()
		s.locks[strings.ToLower(l.Root)] = l
		s.lockMu.Unlock()
		n++
	}
	return n, nil
}

// keyUpgradeDone + the name of a top: the shared listings found below it
// (uvarints), once its contents are converted.
var keyUpgradeDone = []byte{pMeta, 'u', 'p', 'd', 'o', 'n', 'e', 0}

// upgradeResume keeps the tops converted in the index (ByRootOptions.Resume).
type upgradeResume struct{ s *Store }

func (r upgradeResume) Finished(top string) ([]ListingID, bool) {
	v, err := getCopy(r.s.db, append(append([]byte(nil), keyUpgradeDone...), top...))
	if err != nil {
		return nil, false
	}
	var found []ListingID
	for len(v) > 0 {
		id, n := binary.Uvarint(v)
		if n <= 0 {
			return nil, false
		}
		found = append(found, ListingID(id))
		v = v[n:]
	}
	return found, true
}

func (r upgradeResume) Finish(top string, found []ListingID) error {
	var v []byte
	for _, id := range found {
		v = binary.AppendUvarint(v, uint64(id))
	}
	return r.s.db.Set(append(append([]byte(nil), keyUpgradeDone...), top...), v, pebble.NoSync)
}
