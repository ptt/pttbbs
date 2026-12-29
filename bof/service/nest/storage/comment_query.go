// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/cockroachdb/pebble"

	"bof/service/nest/model"
)

// CommentSearch is Lemmy's Search for comments (type_ Comments), plus BBS
// admin filters (time range, regexp, removed comments, edit history).
type CommentSearch struct {
	CommunityIDs  []int64
	CreatorName   string
	CreatorID     model.PersonID
	Since, Until  int64
	ShowRemoved   bool
	History       bool
	Keyword       string
	Pattern       *regexp.Regexp
	Sort          PostSort // SortNew (default) or SortOld
	Limit, Offset int
}

// CommentSearchHit is one comment matched by SearchComments.
type CommentSearchHit struct {
	Comment   *model.Comment
	Community string
	PostFile  string
	Revision  uint32 // 0: current comment; >0: matched in history.pebble
}

// mergeWindowSec is the max gap for same-author floor merging (AddComment).
const mergeWindowSec = 180

func commentOrder(s PostSort) (desc bool, less func(a, b *CommentSearchHit) bool, err error) {
	switch s {
	case SortNew, "":
		return true, func(a, b *CommentSearchHit) bool {
			if a.Comment.CreatedAt != b.Comment.CreatedAt {
				return a.Comment.CreatedAt > b.Comment.CreatedAt
			}
			if a.Comment.PostID != b.Comment.PostID {
				return a.Comment.PostID > b.Comment.PostID
			}
			return a.Comment.Sequence > b.Comment.Sequence
		}, nil
	case SortOld:
		return false, func(a, b *CommentSearchHit) bool {
			if a.Comment.CreatedAt != b.Comment.CreatedAt {
				return a.Comment.CreatedAt < b.Comment.CreatedAt
			}
			if a.Comment.PostID != b.Comment.PostID {
				return a.Comment.PostID < b.Comment.PostID
			}
			return a.Comment.Sequence < b.Comment.Sequence
		}, nil
	default:
		return false, nil, fmt.Errorf("unsupported sort: %s", s)
	}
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

type commentRef struct {
	createdAt int64
	postID    uint64
	seq       uint32
}

type authorCursor struct {
	iter *pebble.Iterator
	cur  commentRef
	ok   bool
	desc bool
}

func (c *authorCursor) load() {
	for c.iter.Valid() {
		_, ts, pid, seq, err := model.DecodeAuthorCommentKey(c.iter.Key())
		if err == nil {
			c.cur = commentRef{createdAt: ts, postID: pid, seq: seq}
			c.ok = true
			return
		}
		if c.desc {
			c.iter.Prev()
		} else {
			c.iter.Next()
		}
	}
	c.ok = false
}

func (c *authorCursor) advance() {
	if !c.ok {
		return
	}
	if c.desc {
		c.iter.Prev()
	} else {
		c.iter.Next()
	}
	c.load()
}

func refBefore(a, b commentRef, desc bool) bool {
	if a.createdAt != b.createdAt {
		if desc {
			return a.createdAt > b.createdAt
		}
		return a.createdAt < b.createdAt
	}
	if a.postID != b.postID {
		if desc {
			return a.postID > b.postID
		}
		return a.postID < b.postID
	}
	if desc {
		return a.seq > b.seq
	}
	return a.seq < b.seq
}

// SearchComments lists the comments that q selects, using the 'u' author
// index when CreatorName is set and the 't' time index otherwise.
func (e *Engine) SearchComments(q CommentSearch) ([]*CommentSearchHit, error) {
	desc, _, err := commentOrder(q.Sort)
	if err != nil {
		return nil, err
	}
	if q.Limit <= 0 {
		q.Limit = 20
	}
	skip, want := max(q.Offset, 0), q.Limit

	var commSet map[int64]bool
	if len(q.CommunityIDs) > 0 {
		commSet = make(map[int64]bool, len(q.CommunityIDs))
		for _, id := range q.CommunityIDs {
			commSet[id] = true
		}
	}

	type postMeta struct {
		communityID int64
		community   string
		postFile    string
		ok          bool
	}
	postCache := make(map[uint64]postMeta)
	lookupPost := func(postID uint64) postMeta {
		if m, ok := postCache[postID]; ok {
			return m
		}
		var m postMeta
		if err := e.metaDB.QueryRow(`SELECT community_id, post_file FROM posts WHERE id = ?`, postID).
			Scan(&m.communityID, &m.postFile); err == nil {
			m.community = e.reg.Name(m.communityID)
			m.ok = true
		}
		postCache[postID] = m
		return m
	}

	keyword := strings.ToLower(q.Keyword)
	textMatches := func(s string) bool {
		return (keyword == "" || strings.Contains(strings.ToLower(s), keyword)) &&
			(q.Pattern == nil || q.Pattern.MatchString(s))
	}

	scanSince := q.Since
	if scanSince > 0 {
		scanSince = max(scanSince-mergeWindowSec, 0)
	}

	var found []*CommentSearchHit
	checkCreatorFold := false

	visit := func(ref commentRef) (done bool) {
		var pm postMeta
		if commSet != nil {
			pm = lookupPost(ref.postID)
			if !pm.ok || !commSet[pm.communityID] {
				return false
			}
		}

		val, closer, err := e.commentsDB.Get(model.EncodeCommentKey(ref.postID, ref.seq))
		if err != nil {
			return false
		}
		c, err := model.DecodeRFC822Comment(ref.postID, ref.seq, val)
		closer.Close()
		if err != nil {
			return false
		}

		if checkCreatorFold && !strings.EqualFold(c.CreatorName, q.CreatorName) {
			return false
		}
		if q.CreatorID != 0 && c.CreatorID != q.CreatorID {
			return false
		}
		endAt := max(c.CreatedAt, c.LastCommentAt)
		if q.Since > 0 && endAt < q.Since {
			return false
		}
		if q.Until > 0 && c.CreatedAt >= q.Until {
			return false
		}
		if !q.ShowRemoved && c.DeletedOrRemoved() {
			return false
		}

		var matchedRev uint32
		if keyword != "" || q.Pattern != nil {
			if !textMatches(c.Content) {
				if !q.History || (c.ModifiedAt == 0 && !c.DeletedOrRemoved()) {
					return false
				}
				rev := e.findMatchingCommentRevision(ref.postID, ref.seq, textMatches)
				if rev == nil {
					return false
				}
				cp := *c
				cp.Content = rev.Content
				c = &cp
				matchedRev = rev.Revision
			}
		}

		if commSet == nil {
			pm = lookupPost(ref.postID)
		}
		if skip > 0 {
			skip--
			return false
		}
		found = append(found, &CommentSearchHit{
			Comment:   c,
			Community: pm.community,
			PostFile:  pm.postFile,
			Revision:  matchedRev,
		})
		return len(found) >= want
	}

	if q.CreatorName != "" {
		if variants := nameVariants(q.CreatorName); variants != nil {
			var cursors []*authorCursor
			defer func() {
				for _, cur := range cursors {
					cur.iter.Close()
				}
			}()
			probe, err := e.commentsDB.NewIter(nil)
			if err != nil {
				return nil, err
			}
			var active []struct{ lo, hi []byte }
			for _, v := range variants {
				lo := model.EncodeAuthorCommentTimePrefix(v, scanSince)
				var hi []byte
				if q.Until > 0 {
					hi = model.EncodeAuthorCommentTimePrefix(v, q.Until)
				} else {
					hi = nextPrefix(model.EncodeAuthorCommentPrefix(v))
				}
				if probe.SeekGE(lo) && (hi == nil || string(probe.Key()) < string(hi)) {
					active = append(active, struct{ lo, hi []byte }{lo, hi})
				}
			}
			probe.Close()

			for _, r := range active {
				it, err := e.commentsDB.NewIter(&pebble.IterOptions{
					LowerBound: r.lo,
					UpperBound: r.hi,
				})
				if err != nil {
					return nil, err
				}
				if desc {
					it.Last()
				} else {
					it.First()
				}
				cur := &authorCursor{iter: it, desc: desc}
				cur.load()
				if cur.ok {
					cursors = append(cursors, cur)
				} else {
					it.Close()
				}
			}

			for len(cursors) > 0 {
				best := 0
				for i := 1; i < len(cursors); i++ {
					if refBefore(cursors[i].cur, cursors[best].cur, desc) {
						best = i
					}
				}
				ref := cursors[best].cur
				cursors[best].advance()
				if !cursors[best].ok {
					cursors[best].iter.Close()
					cursors = append(cursors[:best], cursors[best+1:]...)
				}
				if visit(ref) {
					return found, nil
				}
			}
			return found, nil
		}
		// Author name too long for case variants: scan 't' and filter by creator.
		checkCreatorFold = true
	}

	lo := model.EncodeTimeCommentPrefix(scanSince)
	hi := []byte{'u'}
	if q.Until > 0 {
		hi = model.EncodeTimeCommentPrefix(q.Until)
	}
	iter, err := e.commentsDB.NewIter(&pebble.IterOptions{
		LowerBound: lo,
		UpperBound: hi,
	})
	if err != nil {
		return nil, err
	}
	defer iter.Close()

	var valid bool
	if desc {
		valid = iter.Last()
	} else {
		valid = iter.First()
	}
	for valid {
		ts, pid, seq, err := model.DecodeTimeCommentKey(iter.Key())
		if err == nil && visit(commentRef{createdAt: ts, postID: pid, seq: seq}) {
			return found, nil
		}
		if desc {
			valid = iter.Prev()
		} else {
			valid = iter.Next()
		}
	}
	return found, nil
}

// findMatchingCommentRevision searches history.pebble for the newest revision
// of (postID, seq) whose content satisfies match.
func (e *Engine) findMatchingCommentRevision(postID uint64, seq uint32, match func(string) bool) *model.CommentRevision {
	prefix := model.EncodeCommentHistoryPrefix(postID, seq)
	iter, err := e.historyDB.NewIter(&pebble.IterOptions{
		LowerBound: prefix,
		UpperBound: append(prefix, 0xff),
	})
	if err != nil {
		return nil
	}
	defer iter.Close()

	for ok := iter.Last(); ok; ok = iter.Prev() {
		r, err := model.DecodeRFC822CommentRevision(iter.Value())
		if err == nil && match(r.Content) {
			return r
		}
	}
	return nil
}

// SearchComments searches every engine in parallel (or the one of a single
// community) and merges what they found.
func (s *ShardedEngine) SearchComments(q CommentSearch) ([]*CommentSearchHit, error) {
	if len(q.CommunityIDs) == 1 {
		return s.GetEngineByCommunityID(q.CommunityIDs[0]).SearchComments(q)
	}
	_, less, err := commentOrder(q.Sort)
	if err != nil {
		return nil, err
	}
	if q.Limit <= 0 {
		q.Limit = 20
	}
	offset := max(q.Offset, 0)
	sub := q
	sub.Offset, sub.Limit = 0, offset+q.Limit

	results := make([][]*CommentSearchHit, len(s.engines))
	errs := make([]error, len(s.engines))
	var wg sync.WaitGroup
	for i, e := range s.engines {
		wg.Add(1)
		go func(idx int, eng *Engine) {
			defer wg.Done()
			results[idx], errs[idx] = eng.SearchComments(sub)
		}(i, e)
	}
	wg.Wait()

	var all []*CommentSearchHit
	for i := range s.engines {
		if errs[i] != nil {
			return nil, errs[i]
		}
		all = append(all, results[i]...)
	}
	sort.SliceStable(all, func(i, j int) bool { return less(all[i], all[j]) })
	if offset >= len(all) {
		return nil, nil
	}
	return all[offset:min(offset+q.Limit, len(all))], nil
}

// CountCommentsQuery counts visible comments matching q (using the author index
// when CreatorName is set).
func (e *Engine) CountCommentsQuery(q CommentSearch) (int, error) {
	if q.CreatorName == "" {
		return 0, nil
	}
	variants := nameVariants(q.CreatorName)
	if variants == nil {
		return 0, nil
	}
	var commSet map[int64]bool
	if len(q.CommunityIDs) > 0 {
		commSet = make(map[int64]bool, len(q.CommunityIDs))
		for _, id := range q.CommunityIDs {
			commSet[id] = true
		}
	}
	type postMeta struct {
		ok bool
	}
	postCache := make(map[uint64]postMeta)
	postAllowed := func(postID uint64) bool {
		if m, ok := postCache[postID]; ok {
			return m.ok
		}
		var cid int64
		var del, rem, fm int
		var m postMeta
		if err := e.metaDB.QueryRow(`SELECT community_id, deleted, removed, filemode FROM posts WHERE id = ?`, postID).
			Scan(&cid, &del, &rem, &fm); err == nil {
			if (commSet == nil || commSet[cid]) &&
				(q.ShowRemoved || (del == 0 && rem == 0)) {
				m.ok = true
			}
		}
		postCache[postID] = m
		return m.ok
	}

	total := 0
	for _, v := range variants {
		lo := model.EncodeAuthorCommentTimePrefix(v, max(q.Since, 0))
		var hi []byte
		if q.Until > 0 {
			hi = model.EncodeAuthorCommentTimePrefix(v, q.Until)
		} else {
			hi = nextPrefix(model.EncodeAuthorCommentPrefix(v))
		}
		it, err := e.commentsDB.NewIter(&pebble.IterOptions{
			LowerBound: lo,
			UpperBound: hi,
		})
		if err != nil {
			return 0, err
		}
		for it.First(); it.Valid(); it.Next() {
			_, ts, pid, seq, err := model.DecodeAuthorCommentKey(it.Key())
			if err != nil {
				continue
			}
			if q.Since > 0 && ts < q.Since {
				continue
			}
			if q.Until > 0 && ts >= q.Until {
				continue
			}
			if (commSet != nil || !q.ShowRemoved) && !postAllowed(pid) {
				continue
			}
			if !q.ShowRemoved {
				val, closer, err := e.commentsDB.Get(model.EncodeCommentKey(pid, seq))
				if err != nil {
					continue
				}
				c, decErr := model.DecodeRFC822Comment(pid, seq, val)
				closer.Close()
				if decErr != nil || c.Deleted || c.Removed {
					continue
				}
				if q.CreatorID != 0 && c.CreatorID != q.CreatorID {
					continue
				}
			}
			total++
		}
		if err := it.Error(); err != nil {
			it.Close()
			return 0, err
		}
		it.Close()
	}
	return total, nil
}

// CountCommentsQuery counts matching comments across the selected engines.
func (s *ShardedEngine) CountCommentsQuery(q CommentSearch) (int, error) {
	if len(q.CommunityIDs) == 1 {
		return s.GetEngineByCommunityID(q.CommunityIDs[0]).CountCommentsQuery(q)
	}
	results := make([]int, len(s.engines))
	errs := make([]error, len(s.engines))
	var wg sync.WaitGroup
	for i, e := range s.engines {
		wg.Add(1)
		go func(idx int, eng *Engine) {
			defer wg.Done()
			results[idx], errs[idx] = eng.CountCommentsQuery(q)
		}(i, e)
	}
	wg.Wait()
	total := 0
	for i := range s.engines {
		if errs[i] != nil {
			return 0, errs[i]
		}
		total += results[i]
	}
	return total, nil
}

const reindexBatchSize = 10000

// ReindexComments backfills the 't' time secondary index in comments.pebble
// for comments with CreatedAt >= since (0 for all comments).
func (e *Engine) ReindexComments(since int64) (scanned, indexed int, err error) {
	iter, err := e.commentsDB.NewIter(&pebble.IterOptions{
		LowerBound: []byte{'c'},
		UpperBound: []byte{'d'},
	})
	if err != nil {
		return 0, 0, err
	}
	defer iter.Close()

	batch := e.commentsDB.NewBatch()
	defer batch.Close()
	pending := 0

	for iter.First(); iter.Valid(); iter.Next() {
		postID, seq, err := model.DecodeCommentKey(iter.Key())
		if err != nil {
			continue
		}
		c, err := model.DecodeRFC822Comment(postID, seq, iter.Value())
		if err != nil {
			continue
		}
		scanned++
		if since > 0 && c.CreatedAt < since {
			continue
		}
		if err := batch.Set(model.EncodeTimeCommentKey(c.CreatedAt, postID, seq), []byte{}, nil); err != nil {
			return scanned, indexed, err
		}
		indexed++
		pending++
		if pending >= reindexBatchSize {
			if err := batch.Commit(pebble.NoSync); err != nil {
				return scanned, indexed, err
			}
			batch.Reset()
			pending = 0
		}
	}
	if err := iter.Error(); err != nil {
		return scanned, indexed, err
	}
	if pending > 0 {
		if err := batch.Commit(pebble.NoSync); err != nil {
			return scanned, indexed, err
		}
	}
	if indexed > 0 {
		if err := e.Sync(); err != nil {
			return scanned, indexed, err
		}
	}
	return scanned, indexed, nil
}

// ReindexComments backfills the 't' time index across all shards.
func (s *ShardedEngine) ReindexComments(since int64) (scanned, indexed int, err error) {
	for _, e := range s.engines {
		sc, ix, err := e.ReindexComments(since)
		scanned += sc
		indexed += ix
		if err != nil {
			return scanned, indexed, err
		}
	}
	return scanned, indexed, nil
}
