// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/cockroachdb/pebble"
	"bof/service/notify/config"
)

const (
	KindAll     uint8 = 0
	KindReply   uint8 = 1
	KindMention uint8 = 2

	TargetComment uint8 = 1
	TargetPost    uint8 = 2
)

var ErrNotFound = errors.New("not_found")

// Notification records one reply or mention for a single recipient.
type Notification struct {
	ID          uint64 `json:"id"`
	RecipientID uint32 `json:"recipient_id"`
	Kind        uint8  `json:"kind"`
	TargetKind  uint8  `json:"target_kind"`
	CommunityID int64  `json:"community_id"`
	PostID      uint64 `json:"post_id"`
	CommentID   uint64 `json:"comment_id,omitempty"`
	Floor       uint32 `json:"bbs_floor,omitempty"`
	CreatorID   uint32 `json:"creator_id,omitempty"`
	CreatorName string `json:"creator_name,omitempty"`
	Anonymous   bool   `json:"bbs_anonymous,omitempty"`
	CreatedAt   int64  `json:"created_at"`
	Read        bool   `json:"read"`
	Deleted     bool   `json:"deleted,omitempty"`
	Snippet     string `json:"bbs_snippet,omitempty"`
}

func (n Notification) targetID() uint64 {
	if n.TargetKind == TargetComment {
		return n.CommentID
	}
	return n.PostID
}

type Options struct {
	MaxPerUser int
	MaxAgeDays int
	Now        func() time.Time
}

type Store struct {
	db         *pebble.DB
	mu         sync.Mutex
	nextID     uint64
	maxPerUser int
	maxAgeSec  int64
	now        func() time.Time
}

func Open(dir string, opt Options) (*Store, error) {
	if opt.MaxPerUser <= 0 {
		opt.MaxPerUser = config.DefaultMaxPerUser
	}
	if opt.MaxAgeDays <= 0 {
		opt.MaxAgeDays = config.DefaultMaxAgeDays
	}
	if opt.Now == nil {
		opt.Now = time.Now
	}
	db, err := pebble.Open(filepath.Join(dir, "notify.pebble"), &pebble.Options{})
	if err != nil {
		return nil, err
	}
	s := &Store{
		db:         db,
		maxPerUser: opt.MaxPerUser,
		maxAgeSec:  int64(opt.MaxAgeDays) * 86400,
		now:        opt.Now,
	}
	val, closer, err := db.Get(keyNextID)
	if err == nil {
		if len(val) == 8 {
			s.nextID = binary.BigEndian.Uint64(val)
		}
		closer.Close()
	} else if !errors.Is(err, pebble.ErrNotFound) {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

var keyNextID = []byte("mnext_id")

func notifKey(recipientID uint32, createdAt int64, id uint64) []byte {
	k := make([]byte, 21)
	k[0] = 'n'
	binary.BigEndian.PutUint32(k[1:5], recipientID)
	// Invert timestamp and id so forward iteration yields newest first.
	binary.BigEndian.PutUint64(k[5:13], ^uint64(createdAt))
	binary.BigEndian.PutUint64(k[13:21], ^id)
	return k
}

func notifPrefix(recipientID uint32) []byte {
	k := make([]byte, 5)
	k[0] = 'n'
	binary.BigEndian.PutUint32(k[1:5], recipientID)
	return k
}

func idKey(id uint64) []byte {
	k := make([]byte, 9)
	k[0] = 'i'
	binary.BigEndian.PutUint64(k[1:9], id)
	return k
}

func targetKey(targetKind uint8, targetID uint64, recipientID uint32) []byte {
	k := make([]byte, 14)
	k[0] = 't'
	k[1] = targetKind
	binary.BigEndian.PutUint64(k[2:10], targetID)
	binary.BigEndian.PutUint32(k[10:14], recipientID)
	return k
}

func targetPrefix(targetKind uint8, targetID uint64) []byte {
	k := make([]byte, 10)
	k[0] = 't'
	k[1] = targetKind
	binary.BigEndian.PutUint64(k[2:10], targetID)
	return k
}

func countKey(recipientID uint32) []byte {
	k := make([]byte, 5)
	k[0] = 'c'
	binary.BigEndian.PutUint32(k[1:5], recipientID)
	return k
}

func nextPrefix(p []byte) []byte {
	out := append([]byte(nil), p...)
	for i := len(out) - 1; i >= 0; i-- {
		if out[i] < 0xff {
			out[i]++
			return out[:i+1]
		}
	}
	return nil
}

func (s *Store) readCounts(recipientID uint32) (replies, mentions int) {
	val, closer, err := s.db.Get(countKey(recipientID))
	if err != nil {
		return 0, 0
	}
	defer closer.Close()
	if len(val) == 8 {
		replies = int(binary.BigEndian.Uint32(val[0:4]))
		mentions = int(binary.BigEndian.Uint32(val[4:8]))
	}
	return replies, mentions
}

func putCounts(b *pebble.Batch, recipientID uint32, replies, mentions int) {
	if replies < 0 {
		replies = 0
	}
	if mentions < 0 {
		mentions = 0
	}
	var buf [8]byte
	binary.BigEndian.PutUint32(buf[0:4], uint32(replies))
	binary.BigEndian.PutUint32(buf[4:8], uint32(mentions))
	_ = b.Set(countKey(recipientID), buf[:], nil)
}

func (s *Store) lookupByID(id uint64) ([]byte, Notification, error) {
	val, closer, err := s.db.Get(idKey(id))
	if err != nil {
		if errors.Is(err, pebble.ErrNotFound) {
			return nil, Notification{}, ErrNotFound
		}
		return nil, Notification{}, err
	}
	if len(val) != 21 {
		closer.Close()
		return nil, Notification{}, ErrNotFound
	}
	nk := append([]byte(nil), val...)
	closer.Close()

	nv, ncloser, err := s.db.Get(nk)
	if err != nil {
		if errors.Is(err, pebble.ErrNotFound) {
			return nil, Notification{}, ErrNotFound
		}
		return nil, Notification{}, err
	}
	var n Notification
	err = json.Unmarshal(nv, &n)
	ncloser.Close()
	if err != nil {
		return nil, Notification{}, err
	}
	return nk, n, nil
}

// Add inserts a notification, deduplicating by (target, recipient) with
// Reply taking precedence over Mention.
func (s *Store) Add(n Notification) (Notification, bool, error) {
	if n.RecipientID == 0 || (n.Kind != KindReply && n.Kind != KindMention) {
		return Notification{}, false, fmt.Errorf("invalid notification")
	}
	if n.TargetKind != TargetComment && n.TargetKind != TargetPost {
		return Notification{}, false, fmt.Errorf("invalid target kind")
	}
	if n.CreatedAt <= 0 {
		n.CreatedAt = s.now().Unix()
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	tk := targetKey(n.TargetKind, n.targetID(), n.RecipientID)
	if existingVal, closer, err := s.db.Get(tk); err == nil {
		var existingID uint64
		if len(existingVal) == 8 {
			existingID = binary.BigEndian.Uint64(existingVal)
		}
		closer.Close()
		if existingID > 0 {
			nk, existing, lerr := s.lookupByID(existingID)
			if lerr == nil {
				// Reply upgrades Mention; otherwise keep existing.
				if existing.Kind == KindMention && n.Kind == KindReply {
					existing.Kind = KindReply
					if n.Snippet != "" {
						existing.Snippet = n.Snippet
					}
					data, _ := json.Marshal(existing)
					b := s.db.NewBatch()
					_ = b.Set(nk, data, nil)
					if !existing.Read && !existing.Deleted {
						r, m := s.readCounts(n.RecipientID)
						putCounts(b, n.RecipientID, r+1, m-1)
					}
					err = b.Commit(pebble.NoSync)
					b.Close()
					return existing, false, err
				}
				return existing, false, nil
			}
		}
	}

	s.nextID++
	n.ID = s.nextID
	if n.Deleted {
		n.Read = true
	}

	nk := notifKey(n.RecipientID, n.CreatedAt, n.ID)
	data, err := json.Marshal(n)
	if err != nil {
		return Notification{}, false, err
	}

	var idBuf [8]byte
	binary.BigEndian.PutUint64(idBuf[:], n.ID)

	b := s.db.NewBatch()
	defer b.Close()
	_ = b.Set(keyNextID, idBuf[:], nil)
	_ = b.Set(nk, data, nil)
	_ = b.Set(idKey(n.ID), nk, nil)
	_ = b.Set(tk, idBuf[:], nil)

	r, m := s.readCounts(n.RecipientID)
	if !n.Read && !n.Deleted {
		if n.Kind == KindReply {
			r++
		} else {
			m++
		}
	}

	// Prune expired or excess entries for this recipient.
	r, m = s.pruneLocked(b, n.RecipientID, r, m, 1)
	putCounts(b, n.RecipientID, r, m)

	if err := b.Commit(pebble.NoSync); err != nil {
		return Notification{}, false, err
	}
	return n, true, nil
}

// pruneLocked removes items past maxAgeSec or maxPerUser (counting incoming added).
func (s *Store) pruneLocked(b *pebble.Batch, recipientID uint32, replies, mentions, added int) (int, int) {
	cutoff := s.now().Unix() - s.maxAgeSec
	p := notifPrefix(recipientID)
	it, err := s.db.NewIter(&pebble.IterOptions{
		LowerBound: p,
		UpperBound: nextPrefix(p),
	})
	if err != nil {
		return replies, mentions
	}
	defer it.Close()

	kept := added
	for ok := it.First(); ok; ok = it.Next() {
		var n Notification
		if json.Unmarshal(it.Value(), &n) != nil {
			continue
		}
		if kept >= s.maxPerUser || n.CreatedAt < cutoff {
			_ = b.Delete(it.Key(), nil)
			_ = b.Delete(idKey(n.ID), nil)
			_ = b.Delete(targetKey(n.TargetKind, n.targetID(), recipientID), nil)
			if !n.Read && !n.Deleted {
				if n.Kind == KindReply {
					replies--
				} else if n.Kind == KindMention {
					mentions--
				}
			}
			continue
		}
		kept++
	}
	return replies, mentions
}

func (s *Store) List(recipientID uint32, kind uint8, unreadOnly bool, offset, limit int) ([]Notification, error) {
	if limit <= 0 {
		limit = 30
	}
	if limit > 200 {
		limit = 200
	}
	if offset < 0 {
		offset = 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	p := notifPrefix(recipientID)
	it, err := s.db.NewIter(&pebble.IterOptions{
		LowerBound: p,
		UpperBound: nextPrefix(p),
	})
	if err != nil {
		return nil, err
	}
	defer it.Close()

	out := make([]Notification, 0, min(limit, 32))
	skipped := 0
	for ok := it.First(); ok; ok = it.Next() {
		var n Notification
		if json.Unmarshal(it.Value(), &n) != nil {
			continue
		}
		if kind != KindAll && n.Kind != kind {
			continue
		}
		if unreadOnly && (n.Read || n.Deleted) {
			continue
		}
		if skipped < offset {
			skipped++
			continue
		}
		out = append(out, n)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (s *Store) UnreadCount(recipientID uint32) (replies, mentions int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readCounts(recipientID)
}

func (s *Store) MarkRead(recipientID uint32, id uint64, read bool) (Notification, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	nk, n, err := s.lookupByID(id)
	if err != nil || n.RecipientID != recipientID {
		return Notification{}, ErrNotFound
	}
	if n.Deleted {
		read = true
	}
	if n.Read == read {
		return n, nil
	}
	n.Read = read
	data, err := json.Marshal(n)
	if err != nil {
		return Notification{}, err
	}
	b := s.db.NewBatch()
	defer b.Close()
	_ = b.Set(nk, data, nil)
	r, m := s.readCounts(recipientID)
	delta := -1
	if !read {
		delta = 1
	}
	if n.Kind == KindReply {
		r += delta
	} else {
		m += delta
	}
	putCounts(b, recipientID, r, m)
	if err := b.Commit(pebble.NoSync); err != nil {
		return Notification{}, err
	}
	return n, nil
}

func (s *Store) MarkAllRead(recipientID uint32, kind uint8) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	p := notifPrefix(recipientID)
	it, err := s.db.NewIter(&pebble.IterOptions{
		LowerBound: p,
		UpperBound: nextPrefix(p),
	})
	if err != nil {
		return 0, err
	}
	defer it.Close()

	b := s.db.NewBatch()
	defer b.Close()
	r, m := s.readCounts(recipientID)
	changed := 0
	for ok := it.First(); ok; ok = it.Next() {
		var n Notification
		if json.Unmarshal(it.Value(), &n) != nil {
			continue
		}
		if kind != KindAll && n.Kind != kind {
			continue
		}
		if n.Read {
			continue
		}
		n.Read = true
		data, err := json.Marshal(n)
		if err != nil {
			continue
		}
		_ = b.Set(it.Key(), data, nil)
		changed++
		if !n.Deleted {
			if n.Kind == KindReply {
				r--
			} else if n.Kind == KindMention {
				m--
			}
		}
	}
	if changed == 0 {
		return 0, nil
	}
	putCounts(b, recipientID, r, m)
	if err := b.Commit(pebble.NoSync); err != nil {
		return 0, err
	}
	return changed, nil
}

// MarkTargetDeleted marks all notifications targeting a post or comment as
// deleted (and read, since deleted items do not count as unread).
func (s *Store) MarkTargetDeleted(targetKind uint8, targetID uint64, deleted bool) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tp := targetPrefix(targetKind, targetID)
	it, err := s.db.NewIter(&pebble.IterOptions{
		LowerBound: tp,
		UpperBound: nextPrefix(tp),
	})
	if err != nil {
		return 0, err
	}
	defer it.Close()

	var ids []uint64
	for ok := it.First(); ok; ok = it.Next() {
		if len(it.Value()) == 8 {
			ids = append(ids, binary.BigEndian.Uint64(it.Value()))
		}
	}
	if len(ids) == 0 {
		return 0, nil
	}

	b := s.db.NewBatch()
	defer b.Close()
	deltas := map[uint32][2]int{}
	changed := 0
	for _, id := range ids {
		nk, n, err := s.lookupByID(id)
		if err != nil {
			continue
		}
		if n.Deleted == deleted && (!deleted || n.Read) {
			continue
		}
		wasUnread := !n.Read && !n.Deleted
		n.Deleted = deleted
		if deleted {
			n.Read = true
		}
		isUnread := !n.Read && !n.Deleted
		data, err := json.Marshal(n)
		if err != nil {
			continue
		}
		_ = b.Set(nk, data, nil)
		changed++
		if wasUnread && !isUnread {
			d := deltas[n.RecipientID]
			if n.Kind == KindReply {
				d[0]--
			} else {
				d[1]--
			}
			deltas[n.RecipientID] = d
		}
	}
	if changed == 0 {
		return 0, nil
	}
	for uid, d := range deltas {
		r, m := s.readCounts(uid)
		putCounts(b, uid, r+d[0], m+d[1])
	}
	if err := b.Commit(pebble.NoSync); err != nil {
		return 0, err
	}
	return changed, nil
}

// Clear deletes notifications for recipientID matching kind (KindAll deletes all).
func (s *Store) Clear(recipientID uint32, kind uint8) (int, error) {
	if kind == KindAll {
		return s.PurgePerson(recipientID)
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	p := notifPrefix(recipientID)
	it, err := s.db.NewIter(&pebble.IterOptions{
		LowerBound: p,
		UpperBound: nextPrefix(p),
	})
	if err != nil {
		return 0, err
	}
	defer it.Close()

	b := s.db.NewBatch()
	defer b.Close()
	r, m := s.readCounts(recipientID)
	removed := 0
	for ok := it.First(); ok; ok = it.Next() {
		var n Notification
		if json.Unmarshal(it.Value(), &n) != nil || n.Kind != kind {
			continue
		}
		_ = b.Delete(idKey(n.ID), nil)
		_ = b.Delete(targetKey(n.TargetKind, n.targetID(), recipientID), nil)
		_ = b.Delete(it.Key(), nil)
		removed++
		if !n.Read && !n.Deleted {
			if n.Kind == KindReply {
				r--
			} else if n.Kind == KindMention {
				m--
			}
		}
	}
	if removed == 0 {
		return 0, nil
	}
	putCounts(b, recipientID, r, m)
	if err := b.Commit(pebble.NoSync); err != nil {
		return 0, err
	}
	return removed, nil
}

// PurgePerson removes every notification belonging to recipientID.
func (s *Store) PurgePerson(recipientID uint32) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	p := notifPrefix(recipientID)
	it, err := s.db.NewIter(&pebble.IterOptions{
		LowerBound: p,
		UpperBound: nextPrefix(p),
	})
	if err != nil {
		return 0, err
	}
	defer it.Close()

	b := s.db.NewBatch()
	defer b.Close()
	removed := 0
	for ok := it.First(); ok; ok = it.Next() {
		var n Notification
		if json.Unmarshal(it.Value(), &n) == nil {
			_ = b.Delete(idKey(n.ID), nil)
			_ = b.Delete(targetKey(n.TargetKind, n.targetID(), recipientID), nil)
		}
		_ = b.Delete(it.Key(), nil)
		removed++
	}
	_ = b.Delete(countKey(recipientID), nil)
	if err := b.Commit(pebble.NoSync); err != nil {
		return 0, err
	}
	return removed, nil
}
