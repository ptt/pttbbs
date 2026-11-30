// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package store

// Secondary indexes for searching across mailboxes (BBS_SEARCH_PRIVATE_MESSAGES):
//   W lower(creator) 0 published(8) id(8) -> empty (for mails with a creator)
//   T published(8) id(8)                  -> empty (for every mail)
//
// Lemmy filters GetPrivateMessages only within one's own messages; searching
// across every mailbox is for sysops (e.g. spam), hence bbs_. A database
// from before these indexes builds them in the background (keySearchIdx
// tells they are ready); keys left by records removed meanwhile are skipped,
// and Verify removes them.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"regexp"
	"sort"
	"strings"

	"github.com/cockroachdb/pebble"
)

const (
	pCreator = 'W'
	pTime    = 'T'
)

var keySearchIdx = []byte("Msearchidx")

func creatorPrefix(creator string) []byte {
	return append(append([]byte{pCreator}, lower(creator)...), 0)
}

func creatorKey(creator string, published int64, id uint64) []byte {
	k := binary.BigEndian.AppendUint64(creatorPrefix(creator), uint64(max(published, 0)))
	return binary.BigEndian.AppendUint64(k, id)
}

func timeKey(published int64, id uint64) []byte {
	k := binary.BigEndian.AppendUint64([]byte{pTime}, uint64(max(published, 0)))
	return binary.BigEndian.AppendUint64(k, id)
}

func creatorKeyID(k []byte) uint64 {
	i := bytes.IndexByte(k, 0)
	if i < 0 || len(k) != i+17 {
		return 0
	}
	return binary.BigEndian.Uint64(k[i+9:])
}

func timeKeyID(k []byte) uint64 {
	if len(k) != 17 {
		return 0
	}
	return binary.BigEndian.Uint64(k[9:])
}

// initSearchIndex checks whether W and T are ready, and starts building
// them in the background for a database from before them.
func (s *Store) initSearchIndex() error {
	if _, err := getCopy(s.db, keySearchIdx); err == nil {
		s.searchReady.Store(true)
		return nil
	} else if !errors.Is(err, pebble.ErrNotFound) {
		return err
	}
	if s.opts.ReadOnly {
		return nil
	}
	// Fresh database: mark ready at once.
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: []byte{pEntry}, UpperBound: []byte{pEntry + 1}})
	if err != nil {
		return err
	}
	empty := !it.First()
	if err := it.Close(); err != nil {
		return err
	}
	if empty {
		if err := s.db.Set(keySearchIdx, []byte{1}, s.writeOpts()); err != nil {
			return err
		}
		s.searchReady.Store(true)
		return nil
	}
	s.bg.Add(1)
	go s.buildSearchIndex()
	return nil
}

func (s *Store) buildSearchIndex() {
	defer s.bg.Done()
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: []byte{pEntry}, UpperBound: []byte{pEntry + 1}})
	if err != nil {
		s.logf("search index: %v", err)
		return
	}
	defer it.Close()
	b := s.db.NewBatch()
	n := 0
	flush := func() bool {
		if err := b.Commit(pebble.NoSync); err != nil {
			s.logf("search index: %v", err)
			return false
		}
		b.Close()
		b = s.db.NewBatch()
		return true
	}
	defer func() { b.Close() }()
	for it.First(); it.Valid(); it.Next() {
		select {
		case <-s.stop:
			return
		default:
		}
		m, err := decodeMail(it.Value())
		if err != nil {
			continue
		}
		b.Set(timeKey(m.Published, m.ID), nil, nil)
		if m.Creator != "" {
			b.Set(creatorKey(m.Creator, m.Published, m.ID), nil, nil)
		}
		if n++; n%10000 == 0 && !flush() {
			return
		}
	}
	if err := it.Error(); err != nil {
		s.logf("search index: %v", err)
		return
	}
	b.Set(keySearchIdx, []byte{1}, nil)
	if !flush() {
		return
	}
	s.searchReady.Store(true)
	s.logf("search index: %d mails indexed", n)
}

// MailSearch filters mails across mailboxes (or in one).
type MailSearch struct {
	Mailbox     string
	Creator     string
	Keyword     string // case-insensitive substring in title (or body)
	Pattern     *regexp.Regexp
	TitleOnly   bool
	Since       int64 // published >=
	Until       int64 // published < (0: none)
	ShowTrash   bool
	OldestFirst bool
	Limit       int
	Offset      int
}

const (
	SearchDefaultLimit = 50
	SearchMaxLimit     = 10000
)

// Search returns mails matching q, newest first (or oldest with OldestFirst).
func (s *Store) Search(q MailSearch) ([]*Mail, error) {
	if q.Mailbox != "" {
		if err := checkMailbox(q.Mailbox); err != nil {
			return nil, err
		}
	}
	if q.Creator != "" {
		if err := checkMailbox(q.Creator); err != nil {
			return nil, err
		}
	}
	needBody := !q.TitleOnly && (q.Keyword != "" || q.Pattern != nil)
	if needBody && q.Mailbox == "" && q.Creator == "" && q.Since == 0 {
		return nil, errorf(ErrBadRequest, "body search needs -mailbox, -creator, -since or -days (or -title-only)")
	}
	if q.Limit <= 0 {
		q.Limit = SearchDefaultLimit
	}
	q.Limit = min(q.Limit, SearchMaxLimit)
	q.Offset = max(q.Offset, 0)

	lowerKW := strings.ToLower(q.Keyword)
	wantBox := lower(q.Mailbox)
	wantCreator := lower(q.Creator)

	snap := s.db.NewSnapshot()
	defer snap.Close()

	// Deduplicate content reads: spam sent to thousands shares one Blob.
	type bodyHit struct{ kw, re bool }
	blobCache := map[BlobID]bodyHit{}
	matchText := func(m *Mail) (bool, error) {
		if q.Keyword == "" && q.Pattern == nil {
			return true, nil
		}
		titleKW := q.Keyword == "" || strings.Contains(strings.ToLower(m.Title), lowerKW)
		titleRE := q.Pattern == nil || q.Pattern.MatchString(m.Title)
		if titleKW && titleRE {
			return true, nil
		}
		if q.TitleOnly {
			return false, nil
		}
		bh, seen := blobCache[m.Blob]
		if !seen {
			data, err := readContent(snap, m.Blob, m.Size)
			if err != nil {
				return false, nil // missing content: skip
			}
			body := string(data)
			bh = bodyHit{
				kw: q.Keyword == "" || strings.Contains(strings.ToLower(body), lowerKW),
				re: q.Pattern == nil || q.Pattern.MatchString(body),
			}
			blobCache[m.Blob] = bh
		}
		return (titleKW || bh.kw) && (titleRE || bh.re), nil
	}

	matches := func(m *Mail) (bool, error) {
		if m.Deleted && !q.ShowTrash {
			return false, nil
		}
		if wantBox != "" && lower(m.Mailbox) != wantBox {
			return false, nil
		}
		if wantCreator != "" && lower(m.Creator) != wantCreator {
			return false, nil
		}
		if q.Since > 0 && m.Published < q.Since {
			return false, nil
		}
		if q.Until > 0 && m.Published >= q.Until {
			return false, nil
		}
		return matchText(m)
	}

	// Single mailbox: scan its records directly (works even while indexing).
	if q.Mailbox != "" {
		if _, err := s.Ensure(q.Mailbox); err != nil {
			return nil, err
		}
		recs, err := s.records(q.Mailbox)
		if err != nil {
			return nil, err
		}
		var out []*Mail
		for _, m := range recs {
			ok, err := matches(m)
			if err != nil {
				return nil, err
			}
			if ok {
				out = append(out, m)
			}
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i].Published != out[j].Published {
				if q.OldestFirst {
					return out[i].Published < out[j].Published
				}
				return out[i].Published > out[j].Published
			}
			if q.OldestFirst {
				return out[i].ID < out[j].ID
			}
			return out[i].ID > out[j].ID
		})
		if q.Offset >= len(out) {
			return nil, nil
		}
		return out[q.Offset:min(q.Offset+q.Limit, len(out))], nil
	}

	if !s.searchReady.Load() {
		return nil, errorf(ErrStorage, "search index is being built")
	}

	var lo, hi []byte
	var keyID func([]byte) uint64
	if q.Creator != "" {
		lo = creatorKey(q.Creator, q.Since, 0)
		if q.Until > 0 {
			hi = creatorKey(q.Creator, q.Until, 0)
		} else {
			hi = prefixEnd(creatorPrefix(q.Creator))
		}
		keyID = creatorKeyID
	} else {
		lo = timeKey(q.Since, 0)
		if q.Until > 0 {
			hi = timeKey(q.Until, 0)
		} else {
			hi = prefixEnd([]byte{pTime})
		}
		keyID = timeKeyID
	}

	it, err := snap.NewIter(&pebble.IterOptions{LowerBound: lo, UpperBound: hi})
	if err != nil {
		return nil, err
	}
	defer it.Close()

	need := q.Offset + q.Limit
	var out []*Mail
	step := func() bool {
		if q.OldestFirst {
			return it.Next()
		}
		return it.Prev()
	}
	start := func() bool {
		if q.OldestFirst {
			return it.First()
		}
		return it.Last()
	}
	for ok := start(); ok && len(out) < need; ok = step() {
		id := keyID(it.Key())
		if id == 0 {
			continue
		}
		lbox, err := getCopy(snap, idKey(id))
		if errors.Is(err, pebble.ErrNotFound) {
			continue // removed since
		}
		if err != nil {
			return nil, err
		}
		m, err := readMail(snap, entryKey(string(lbox), id))
		if errors.Is(err, pebble.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		hit, err := matches(m)
		if err != nil {
			return nil, err
		}
		if hit {
			out = append(out, m)
		}
	}
	if err := it.Error(); err != nil {
		return nil, err
	}
	if q.Offset >= len(out) {
		return nil, nil
	}
	return out[q.Offset:], nil
}

// DeleteMails moves ms (not already in the trash) to the trash of their
// mailboxes, deleted by by, and returns how many. It goes on past a
// mailbox that fails and returns the first error.
func (s *Store) DeleteMails(ms []*Mail, by string) (int, error) {
	byBox := map[string][]string{}
	var boxes []string
	for _, m := range ms {
		if m.Deleted {
			continue
		}
		k := lower(m.Mailbox)
		if _, ok := byBox[k]; !ok {
			boxes = append(boxes, m.Mailbox)
		}
		byBox[k] = append(byBox[k], m.Filename())
	}
	sort.Strings(boxes)
	n := 0
	var first error
	for _, box := range boxes {
		k, err := s.Delete(box, by, byBox[lower(box)])
		n += k
		if err != nil && first == nil {
			first = err
		}
	}
	return n, first
}
