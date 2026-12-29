// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"bof/lib/flags"
	"bof/service/nest/model"
)

// PostSort orders a post listing, named after Lemmy's SortType.
type PostSort string

const (
	SortNew          PostSort = "New"          // newest first
	SortOld          PostSort = "Old"          // oldest first
	SortActive       PostSort = "Active"       // newest post or comment first
	SortTopAll       PostSort = "TopAll"       // highest score first
	SortMostComments PostSort = "MostComments" // most comments first
	SortHot          PostSort = "Hot"          // highest hot rank at PostQuery.Now first
	SortBBSEngaged   PostSort = "BBSEngaged"   // most votes and comments first
)

// engagement: a net upvote weighs 3 comments, as many boards take no votes.
const engagement = "(num_comments + 3 * MAX(upvotes - downvotes, 0))"

func engagementOf(p *model.Post) int64 {
	return int64(p.NumComments) + 3*max(int64(p.NetScore()), 0)
}

// PostQuery selects posts to list, as Lemmy's GetPosts does.
type PostQuery struct {
	// CommunityIDs limits the listing to these communities; empty means
	// every community.
	CommunityIDs []int64
	// CreatorName limits it to the posts of a person, by name (any case).
	// CreatorID, when non-zero, restricts matches to that exact person ID.
	CreatorName string
	CreatorID   model.PersonID
	// Since and Until (Unix time, 0 for none) limit it to the posts
	// published in [Since, Until): Reddit's search has a time filter,
	// Lemmy none.
	Since, Until int64
	// ShowRemoved lists deleted and removed posts too (for admins).
	ShowRemoved bool
	// Archived lists archived posts too, as a search or the posts of a
	// person do.
	Archived bool
	// ArchiveYear lists what the archive of the community has of a year
	// (Since and Until are its).
	ArchiveYear int
	// ExcludeAnonymous is retained for callers; FILE_ANONYMOUS is retired.
	ExcludeAnonymous bool
	// NewIDOnly lists only posts created while the author had < 14 login days.
	NewIDOnly bool
	// titleLike limits it to titles containing it (SearchPosts).
	titleLike string
	Sort      PostSort
	// Now (Unix time) is what SortHot ranks by the age at.
	Now int64
	// FeaturedFirst lists the posts pinned to the community
	// (flags.PostFeatured, Lemmy's featured_community) first.
	FeaturedFirst bool
	Limit, Offset int
}

// postOrder returns the ORDER BY clause of q and a function that compares
// two posts in that order (for merging the listings of several engines).
func (q PostQuery) postOrder() (string, func(a, b *model.Post) bool, error) {
	var clause string
	var less func(a, b *model.Post) bool
	switch q.Sort {
	case SortNew, "":
		clause = "created_at DESC, id DESC"
		less = func(a, b *model.Post) bool {
			if a.CreatedAt != b.CreatedAt {
				return a.CreatedAt > b.CreatedAt
			}
			return a.ID > b.ID
		}
	case SortOld:
		clause = "created_at, id"
		less = func(a, b *model.Post) bool {
			if a.CreatedAt != b.CreatedAt {
				return a.CreatedAt < b.CreatedAt
			}
			return a.ID < b.ID
		}
	case SortActive:
		clause = "MAX(created_at, modified, last_comment_at) DESC, id DESC"
		less = func(a, b *model.Post) bool {
			ta := max(a.CreatedAt, a.Modified, a.LastCommentAt)
			tb := max(b.CreatedAt, b.Modified, b.LastCommentAt)
			if ta != tb {
				return ta > tb
			}
			return a.ID > b.ID
		}
	case SortTopAll:
		clause = "upvotes - downvotes DESC, created_at DESC, id DESC"
		less = func(a, b *model.Post) bool {
			if a.NetScore() != b.NetScore() {
				return a.NetScore() > b.NetScore()
			}
			if a.CreatedAt != b.CreatedAt {
				return a.CreatedAt > b.CreatedAt
			}
			return a.ID > b.ID
		}
	case SortMostComments:
		clause = "num_comments DESC, created_at DESC, id DESC"
		less = func(a, b *model.Post) bool {
			if a.NumComments != b.NumComments {
				return a.NumComments > b.NumComments
			}
			if a.CreatedAt != b.CreatedAt {
				return a.CreatedAt > b.CreatedAt
			}
			return a.ID > b.ID
		}
	case SortHot:
		// The square of (engagement+1)/(hours+2)^1.5: the same order.
		clause = fmt.Sprintf("("+engagement+" + 1.0) * ("+engagement+" + 1.0) / "+
			"((MAX(%[1]d - created_at, 0) / 3600.0 + 2) * (MAX(%[1]d - created_at, 0) / 3600.0 + 2) * "+
			"(MAX(%[1]d - created_at, 0) / 3600.0 + 2)) DESC, id DESC", q.Now)
		rank := func(p *model.Post) float64 {
			e, h := float64(engagementOf(p)+1), float64(max(q.Now-p.CreatedAt, 0))/3600+2
			return e * e / (h * h * h)
		}
		less = func(a, b *model.Post) bool {
			if ra, rb := rank(a), rank(b); ra != rb {
				return ra > rb
			}
			return a.ID > b.ID
		}
	case SortBBSEngaged:
		clause = engagement + " DESC, created_at DESC, id DESC"
		less = func(a, b *model.Post) bool {
			if ea, eb := engagementOf(a), engagementOf(b); ea != eb {
				return ea > eb
			}
			if a.CreatedAt != b.CreatedAt {
				return a.CreatedAt > b.CreatedAt
			}
			return a.ID > b.ID
		}
	default:
		return "", nil, fmt.Errorf("unsupported sort: %s", q.Sort)
	}
	if q.FeaturedFirst {
		clause = fmt.Sprintf("(filemode & %d) != 0 DESC, ", flags.PostFeatured) + clause
		inner := less
		less = func(a, b *model.Post) bool {
			fa, fb := a.Filemode&flags.PostFeatured != 0, b.Filemode&flags.PostFeatured != 0
			if fa != fb {
				return fa
			}
			return inner(a, b)
		}
	}
	return clause, less, nil
}

// maxNameVariants caps the case variants of CreatorName looked up in
// idx_posts_creator; longer names fall back to scanning it.
const maxNameVariants = 1 << 12

// nameVariants returns every ASCII case variant of name (PTT userids are
// ASCII), or nil if there are more than maxNameVariants. Looking them up
// uses idx_posts_creator, which COLLATE NOCASE would only scan.
func nameVariants(name string) []string {
	out := []string{""}
	for _, c := range []byte(name) {
		lo, up := c, c
		if c >= 'a' && c <= 'z' {
			up = c - 'a' + 'A'
		} else if c >= 'A' && c <= 'Z' {
			lo = c - 'A' + 'a'
		}
		next := make([]string, 0, len(out)*2)
		for _, s := range out {
			next = append(next, s+string(lo))
			if up != lo {
				next = append(next, s+string(up))
			}
		}
		if len(next) > maxNameVariants {
			return nil
		}
		out = next
	}
	return out
}

// fnTimeMin is the first time whose post files (M.<time>.A.xxx) have 10
// digits; older ones (9 digits) sort after them.
const fnTimeMin = 1000000000

// scansWindow tells whether q is of an order no index has, so that it reads
// all posts since a time.
func (q PostQuery) scansWindow() bool {
	return q.Since > 0 && (q.Sort == SortHot || q.Sort == SortBBSEngaged)
}

// where returns the WHERE clause of q and its arguments.
func (q PostQuery) where() (string, []any) {
	where := "1"
	var args []any
	if q.ArchiveYear > 0 {
		q.Since, q.Until = yearStart(q.ArchiveYear), min(yearStart(q.ArchiveYear+1), q.Until)
	}
	byFile := q.ArchiveYear == 0 && len(q.CommunityIDs) > 0 && len(q.CommunityIDs) <= 100 && q.Since >= fnTimeMin
	if !q.ShowRemoved {
		where = "deleted = 0 AND removed = 0"
		if byFile {
			// '+' keeps the planner off idx_posts_comm_del.
			where = "+deleted = 0 AND +removed = 0"
		}
		if q.ArchiveYear > 0 {
			where = archiveWhere
		} else if !q.Archived {
			if byFile {
				where += " AND +bbs_archived_at = 0"
			} else {
				where += " AND bbs_archived_at = 0"
			}
		}
	}
	if q.NewIDOnly {
		where += " AND is_newid = 1"
	}
	if q.scansWindow() && len(q.CommunityIDs) != 1 {
		// Pinned to their boards, which have them on top anyway.
		where += fmt.Sprintf(" AND (filemode & %d) = 0", flags.PostFeatured)
	}
	if q.CreatorName != "" {
		if names := nameVariants(q.CreatorName); names != nil {
			where += " AND creator_name IN (?" + strings.Repeat(", ?", len(names)-1) + ")"
			for _, n := range names {
				args = append(args, n)
			}
		} else {
			where += " AND creator_name = ? COLLATE NOCASE"
			args = append(args, q.CreatorName)
		}
	}
	if q.CreatorID != 0 {
		if old := model.OldPerson(q.CreatorID); old != 0 {
			where += " AND creator_id IN (?, ?)"
			args = append(args, q.CreatorID, old)
		} else {
			where += " AND creator_id = ?"
			args = append(args, q.CreatorID)
		}
	}
	if q.Since > 0 {
		where += " AND created_at >= ?"
		args = append(args, q.Since)
	}
	if q.Until > 0 {
		where += " AND created_at < ?"
		args = append(args, q.Until)
	}
	// Within communities, the time is also in the post file name, so that
	// idx_posts_comm_file is used; files not named M.<time> (which sort
	// before "M." or after "M/") are kept for created_at to tell. Each
	// branch names the communities, or SQLite cannot use the index.
	in := ""
	if len(q.CommunityIDs) > 0 {
		col := "community_id"
		if q.NewIDOnly || (!byFile && len(q.CommunityIDs) > 100 && (q.Sort == SortNew || q.Sort == "" || q.scansWindow())) {
			// '+' keeps SQLite on idx_posts_newid / idx_posts_created instead
			// of probing idx_posts_comm_created once per board.
			col = "+community_id"
		}
		in = col + " IN (?" + strings.Repeat(", ?", len(q.CommunityIDs)-1) + ")"
	}
	communities := func() {
		for _, id := range q.CommunityIDs {
			args = append(args, id)
		}
	}
	if byFile {
		upper := "M/"
		if q.Until > 0 {
			upper = fmt.Sprintf("M.%d", q.Until)
		}
		where += " AND ((" + in + " AND post_file >= ? AND post_file < ?) OR (" +
			in + " AND post_file < 'M.') OR (" + in + " AND post_file >= 'M/'))"
		communities()
		args = append(args, fmt.Sprintf("M.%d", q.Since), upper)
		communities()
		communities()
	}
	if q.titleLike != "" {
		r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
		where += ` AND title LIKE ? ESCAPE '\'`
		args = append(args, "%"+r.Replace(q.titleLike)+"%")
	}
	if in != "" && !byFile {
		where += " AND " + in
		communities()
	}
	return where, args
}

// QueryPosts lists the posts that q selects.
func (e *Engine) QueryPosts(q PostQuery) ([]*model.Post, error) {
	if q.ArchiveYear > 0 {
		if len(q.CommunityIDs) != 1 {
			return nil, errors.New("the archive of a year is of one community")
		}
		newest, err := e.newestArchived(q.CommunityIDs[0])
		if err != nil || newest == 0 {
			return nil, err
		}
		q.Until = newest + 1
	}
	if q.Limit <= 0 {
		q.Limit = 20
	}
	e.FlushDirtyDeltas()
	// Query pinned posts via idx_posts_comm_bottom so the main query avoids
	// computing (filemode & 8) != 0 DESC in ORDER BY and hits its index.
	if q.FeaturedFirst && len(q.CommunityIDs) == 1 && !q.ShowRemoved &&
		q.CreatorName == "" && q.titleLike == "" {
		pinned, err := e.queryPinned(q.CommunityIDs[0])
		if err != nil {
			return nil, err
		}
		pinnedIDs := make(map[uint64]bool, len(pinned))
		for _, p := range pinned {
			pinnedIDs[p.ID] = true
		}
		off := max(q.Offset, 0)
		if off < len(pinned) {
			head := pinned[off:min(len(pinned), off+q.Limit)]
			rem := q.Limit - len(head)
			if rem == 0 {
				return head, nil
			}
			nq := q
			nq.FeaturedFirst = false
			nq.Offset = 0
			nq.Limit = rem + len(pinned)
			rest, err := e.queryPostsRaw(nq)
			if err != nil {
				return nil, err
			}
			out := append([]*model.Post(nil), head...)
			for _, p := range rest {
				if !pinnedIDs[p.ID] {
					out = append(out, p)
					if len(out) >= q.Limit {
						break
					}
				}
			}
			return out, nil
		}
		nq := q
		nq.FeaturedFirst = false
		nq.Offset = off - len(pinned)
		nq.Limit = q.Limit + len(pinned)
		rest, err := e.queryPostsRaw(nq)
		if err != nil {
			return nil, err
		}
		var out []*model.Post
		for _, p := range rest {
			if !pinnedIDs[p.ID] {
				out = append(out, p)
				if len(out) >= q.Limit {
					break
				}
			}
		}
		return out, nil
	}
	return e.queryPostsRaw(q)
}

func (e *Engine) queryPinned(communityID int64) ([]*model.Post, error) {
	rows, err := e.metaDB.Query(fmt.Sprintf(`
		SELECT id, parent_id, community_id, post_file, title, creator_name, creator_id, created_at, modified, last_comment_at, filemode, upvotes, downvotes, num_comments, num_crossposts, deleted, removed, deleted_at, bbs_archived_at, mod_person_name, mod_person_id, reason, money, locked, bbs_body_format
		FROM posts WHERE community_id = ? AND deleted = 0 AND removed = 0 AND (filemode & %d) != 0 ORDER BY id DESC LIMIT 50`, flags.PostFeatured), communityID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return e.scanPosts(rows)
}

func (e *Engine) queryPostsRaw(q PostQuery) ([]*model.Post, error) {
	order, _, err := q.postOrder()
	if err != nil {
		return nil, err
	}
	where, args := q.where()
	args = append(args, q.Limit, max(q.Offset, 0))
	rows, err := e.metaDB.Query(`
		SELECT id, parent_id, community_id, post_file, title, creator_name, creator_id, created_at, modified, last_comment_at, filemode, upvotes, downvotes, num_comments, num_crossposts, deleted, removed, deleted_at, bbs_archived_at, mod_person_name, mod_person_id, reason, money, locked, bbs_body_format
		FROM posts WHERE `+where+` ORDER BY `+order+` LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return e.scanPosts(rows)
}

func (e *Engine) scanPosts(rows *sql.Rows) ([]*model.Post, error) {
	var posts []*model.Post
	for rows.Next() {
		var p model.Post
		if err := rows.Scan(&p.ID, &p.ParentID, &p.CommunityID, &p.PostFile, &p.Title, &p.CreatorName, &p.CreatorID, &p.CreatedAt, &p.Modified, &p.LastCommentAt, &p.Filemode, &p.Upvotes, &p.Downvotes, &p.NumComments, &p.NumCrossposts, &p.Deleted, &p.Removed, &p.DeletedAt, &p.ArchivedAt, &p.ModPersonName, &p.ModPersonID, &p.Reason, &p.Money, &p.Hidden, &p.BodyFormat); err != nil {
			return nil, err
		}
		if p.Modified == 0 {
			p.Modified = p.CreatedAt
		}
		e.fillCommunity(&p)
		posts = append(posts, &p)
	}
	return posts, rows.Err()
}

// QueryPosts lists the posts that q selects. A listing of one community is
// read from its engine; otherwise every engine lists its first
// Offset + Limit posts, which are merged.
func (s *ShardedEngine) QueryPosts(q PostQuery) ([]*model.Post, error) {
	if len(q.CommunityIDs) == 1 {
		return s.GetEngineByCommunityID(q.CommunityIDs[0]).QueryPosts(q)
	}
	_, less, err := q.postOrder()
	if err != nil {
		return nil, err
	}
	if q.Limit <= 0 {
		q.Limit = 20
	}
	offset := max(q.Offset, 0)
	sub := q
	sub.Offset, sub.Limit = 0, offset+q.Limit
	var all []*model.Post
	for _, e := range s.engines {
		posts, err := e.QueryPosts(sub)
		if err != nil {
			return nil, err
		}
		all = append(all, posts...)
	}
	sort.SliceStable(all, func(i, j int) bool { return less(all[i], all[j]) })
	if offset >= len(all) {
		return nil, nil
	}
	return all[offset:min(offset+q.Limit, len(all))], nil
}

// CountPostsQuery counts the posts matching q.
func (e *Engine) CountPostsQuery(q PostQuery) (int, error) {
	where, args := q.where()
	var n int
	if err := e.metaDB.QueryRow("SELECT COUNT(*) FROM posts WHERE "+where, args...).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}

// CountPostsQuery counts the posts matching q across the selected engines.
func (s *ShardedEngine) CountPostsQuery(q PostQuery) (int, error) {
	if len(q.CommunityIDs) == 1 {
		return s.GetEngineByCommunityID(q.CommunityIDs[0]).CountPostsQuery(q)
	}
	total := 0
	for _, e := range s.engines {
		n, err := e.CountPostsQuery(q)
		if err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}

// PostSearch is Lemmy's Search for posts: Keyword (Lemmy's q) in the
// title or the body, in any case, or only in the title with TitleOnly.
// Pattern (a regexp on the title or the body) is for admins, e.g. to find
// broken text. The filters of PostQuery are applied first, in SQL; only
// the bodies of the posts they select are read.
type PostSearch struct {
	PostQuery
	Keyword   string
	TitleOnly bool
	Pattern   *regexp.Regexp
}

// searchBatch is how many posts SearchPosts reads from SQL at a time.
const searchBatch = 500

// SearchPosts lists the posts that q selects, in its order.
func (e *Engine) SearchPosts(q PostSearch) ([]*model.Post, error) {
	pq := q.PostQuery
	if q.TitleOnly && q.Pattern == nil {
		pq.titleLike = q.Keyword
		return e.QueryPosts(pq)
	}
	if q.Keyword == "" && q.Pattern == nil {
		return e.QueryPosts(pq)
	}
	if pq.Limit <= 0 {
		pq.Limit = 20
	}
	skip, want := max(pq.Offset, 0), pq.Limit
	keyword := strings.ToLower(q.Keyword)
	ok := func(text string) bool {
		return (keyword == "" || strings.Contains(strings.ToLower(text), keyword)) &&
			(q.Pattern == nil || q.Pattern.MatchString(text))
	}
	match := func(p *model.Post) bool {
		if ok(p.Title) {
			return true
		}
		if q.TitleOnly {
			return false
		}
		_, body, err := e.readPostRecord(p.ID)
		if p.Hidden { // even text an older lock kept
			body = model.HiddenPostText(body)
		}
		return err == nil && ok(p.Title+"\n"+body)
	}
	var found []*model.Post
	sub := pq
	sub.Limit = searchBatch
	for sub.Offset = 0; ; sub.Offset += searchBatch {
		posts, err := e.QueryPosts(sub)
		if err != nil {
			return nil, err
		}
		for _, p := range posts {
			if !match(p) {
				continue
			}
			if skip > 0 {
				skip--
				continue
			}
			if found = append(found, p); len(found) >= want {
				return found, nil
			}
		}
		if len(posts) < searchBatch {
			return found, nil
		}
	}
}

// SearchPosts searches every engine (or the one of a single community)
// and merges what they found, as QueryPosts does.
func (s *ShardedEngine) SearchPosts(q PostSearch) ([]*model.Post, error) {
	if len(q.CommunityIDs) == 1 {
		return s.GetEngineByCommunityID(q.CommunityIDs[0]).SearchPosts(q)
	}
	_, less, err := q.postOrder()
	if err != nil {
		return nil, err
	}
	if q.Limit <= 0 {
		q.Limit = 20
	}
	offset := max(q.Offset, 0)
	sub := q
	sub.Offset, sub.Limit = 0, offset+q.Limit
	var all []*model.Post
	for _, e := range s.engines {
		posts, err := e.SearchPosts(sub)
		if err != nil {
			return nil, err
		}
		all = append(all, posts...)
	}
	sort.SliceStable(all, func(i, j int) bool { return less(all[i], all[j]) })
	if offset >= len(all) {
		return nil, nil
	}
	return all[offset:min(offset+q.Limit, len(all))], nil
}
