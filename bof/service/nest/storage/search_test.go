// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"bof/service/nest/model"
)

func searchIDs(posts []*model.Post) string {
	var ids []string
	for _, p := range posts {
		ids = append(ids, p.PostFile)
	}
	return strings.Join(ids, ",")
}

func TestSearchPosts(t *testing.T) {
	s, _ := openTestSharded(t, 2, map[string]int{"A": 0, "B": 1})
	for i, p := range []struct{ community, author, title, body string }{
		{"A", "SomeOne", "hello", "plain body"},
		{"B", "someone", "[50%] off", "broken ?\x1b[1;31m? sig"},
		{"A", "amy", "other", "tea house"},
		{"B", "SomeOne", "news", "Tea time"},
	} {
		if _, err := s.CreatePost(&model.Post{Community: p.community, PostFile: fmt.Sprintf("M.%d", i),
			Title: p.title, CreatorName: p.author, CreatedAt: int64(1000 + i), Content: p.body}); err != nil {
			t.Fatal(err)
		}
	}
	a, _ := s.Communities().Lookup("A")
	for name, c := range map[string]struct {
		q    PostSearch
		want string
	}{
		"author":          {PostSearch{PostQuery: PostQuery{CreatorName: "SOMEONE"}}, "M.3,M.1,M.0"},
		"author+since":    {PostSearch{PostQuery: PostQuery{CreatorName: "someone", Since: 1001, Until: 1003}}, "M.1"},
		"community":       {PostSearch{PostQuery: PostQuery{CommunityIDs: []int64{a}, Sort: SortOld}}, "M.0,M.2"},
		"keyword in body": {PostSearch{Keyword: "TEA"}, "M.3,M.2"},
		"title only":      {PostSearch{Keyword: "tea", TitleOnly: true}, ""},
		"title like %":    {PostSearch{Keyword: "50%", TitleOnly: true}, "M.1"},
		"regexp":          {PostSearch{Pattern: regexp.MustCompile(`\?\x1b\[[0-9;]*m\?`)}, "M.1"},
		"paged":           {PostSearch{Keyword: "e", PostQuery: PostQuery{Limit: 2, Offset: 1}}, "M.2,M.1"},
	} {
		got, err := s.SearchPosts(c.q)
		if err != nil || searchIDs(got) != c.want {
			t.Errorf("%s: SearchPosts = %s, %v; want %s", name, searchIDs(got), err, c.want)
		}
	}
}

func TestQuerySQL(t *testing.T) {
	s, _ := openTestSharded(t, 2, map[string]int{"A": 0, "B": 1})
	mustCreatePost(t, s, "A", "M.1.A.001", "x")
	mustCreatePost(t, s, "B", "M.2.A.001", "y")
	ctx := context.Background()
	res, err := s.QuerySQL(ctx, `SELECT p.post_file, cm.name FROM posts p
		JOIN c.community cm ON cm.id = p.community_id;`, 10)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(res.Columns, ",") != "engine,post_file,name" || len(res.Rows) != 2 ||
		strings.Join(res.Rows[0], ",") != "0,M.1.A.001,A" || strings.Join(res.Rows[1], ",") != "1,M.2.A.001,B" {
		t.Fatalf("QuerySQL = %+v", res)
	}
	if res, err := s.engines[0].QuerySQL(ctx, "WITH n(x) AS (VALUES(1),(2),(3)) SELECT x FROM n", 2); err != nil ||
		len(res.Rows) != 2 || !res.Truncated {
		t.Fatalf("QuerySQL limit = %+v, %v", res, err)
	}
	for _, q := range []string{
		"DELETE FROM posts",
		"SELECT 1; DELETE FROM posts",
		"WITH x AS (SELECT 1) DELETE FROM posts",
	} {
		s.QuerySQL(ctx, q, 10)
	}
	if n, _ := s.CountPosts("A"); n != 1 {
		t.Fatalf("a read-only query changed the posts: %d left", n)
	}
	if _, err := s.QuerySQL(ctx, "WITH x AS (SELECT 1) DELETE FROM posts", 10); err == nil {
		t.Fatalf("QuerySQL ran a DELETE")
	}
}

func TestNameVariants(t *testing.T) {
	if got := strings.Join(nameVariants("a1B"), ","); got != "a1b,a1B,A1b,A1B" {
		t.Errorf("nameVariants(a1B) = %s", got)
	}
	if nameVariants("abcdefghijklm") != nil {
		t.Errorf("nameVariants of 13 letters not capped")
	}
}

// The filters of search-posts use the indexes rather than scanning posts.
func TestQueryPostsPlan(t *testing.T) {
	e, _ := openTestEngine(t)
	for name, q := range map[string]PostQuery{
		"idx_posts_creator":    {CreatorName: "SomeOne"},
		"idx_posts_comm_file":  {CommunityIDs: []int64{1}, Since: 1795000000, Until: 1796000000},
		"idx_posts_comm_file ": {CommunityIDs: []int64{1, 2}, Since: 1795000000, ShowRemoved: true},
	} {
		where, args := q.where()
		rows, err := e.metaDB.Query("EXPLAIN QUERY PLAN SELECT id FROM posts WHERE "+where, args...)
		if err != nil {
			t.Fatal(err)
		}
		var plan []string
		for rows.Next() {
			var id, parent, notused int
			var detail string
			rows.Scan(&id, &parent, &notused, &detail)
			plan = append(plan, detail)
		}
		rows.Close()
		p := strings.Join(plan, "; ")
		if !strings.Contains(p, strings.TrimSpace(name)) || strings.Contains(p, "SCAN") {
			t.Errorf("plan of %+v: %s; want SEARCH using %s", q, p, name)
		}
	}
}

// Hot over many boards reads the posts of the window once, in the order that
// the formula of SortHot gives.
func TestQueryPostsHot(t *testing.T) {
	e, _ := openTestEngine(t)
	const now = 1795000000
	for i := range 60 {
		at := now - int64(i*i)*200
		p, err := e.CreatePost(&model.Post{Community: "AB"[i%2 : i%2+1], PostFile: fmt.Sprintf("M.%d.A.001", at),
			Title: "t", CreatorName: "u", CreatedAt: at, Content: "x"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.metaDB.Exec("UPDATE posts SET num_comments = ?, upvotes = ?, downvotes = ? WHERE id = ?",
			i*7%40, i%5, i%3, p.ID); err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range []PostSort{SortHot, SortBBSEngaged} {
		q := PostQuery{Sort: s, Now: now, Since: now - 7*86400, Limit: 100}
		got, err := e.QueryPosts(q)
		if err != nil || len(got) < 50 {
			t.Fatalf("%s: %d posts, %v", s, len(got), err)
		}
		_, less, _ := q.postOrder()
		for i := 1; i < len(got); i++ {
			if less(got[i], got[i-1]) {
				t.Fatalf("%s: SQL and Go order posts %d and %d apart", s, got[i-1].ID, got[i].ID)
			}
		}
		for i := range int64(200) {
			q.CommunityIDs = append(q.CommunityIDs, i+1)
		}
		where, args := q.where()
		order, _, _ := q.postOrder()
		var plan string
		var n int
		if err := e.metaDB.QueryRow("EXPLAIN QUERY PLAN SELECT id FROM posts WHERE "+where+" ORDER BY "+order, args...).
			Scan(&n, &n, &n, &plan); err != nil || !strings.Contains(plan, "SEARCH") || !strings.Contains(plan, "idx_posts_created") {
			t.Errorf("plan of %s: %s, %v", s, plan, err)
		}
	}
}

// Posts are found by their time also when their files are not named
// M.<10-digit time>.
func TestQueryPostsFileTimes(t *testing.T) {
	e, _ := openTestEngine(t)
	for _, p := range []struct {
		file string
		at   int64
	}{
		{"M.1795000100.A.001", 1795000100},
		{"M.1795000200.A.001", 1795000200}, // past Until
		{"M.999999999.A.001", 999999999},   // 9 digits: sorts last
		{"G.1795000150.A.001", 1795000150}, // not M.
		{"M.1700000000.A.001", 1795000120}, // file older than the post
	} {
		if _, err := e.CreatePost(&model.Post{Community: "A", PostFile: p.file, Title: "t",
			CreatorName: "SomeOne", CreatedAt: p.at, Content: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	a, _ := e.Communities().Lookup("A")
	posts, err := e.QueryPosts(PostQuery{CommunityIDs: []int64{a}, CreatorName: "someONE",
		Since: 1795000000, Until: 1795000200, Sort: SortOld})
	// The last one is missed: its file name says it is older (see where()).
	if got := searchIDs(posts); err != nil || got != "M.1795000100.A.001,G.1795000150.A.001" {
		t.Errorf("QueryPosts = %s, %v", got, err)
	}
}

func commentHitKeys(hits []*CommentSearchHit) string {
	var out []string
	for _, h := range hits {
		s := fmt.Sprintf("%s/%s#%d", h.Community, h.PostFile, h.Comment.Sequence)
		if h.Revision > 0 {
			s += fmt.Sprintf("@r%d", h.Revision)
		}
		out = append(out, s)
	}
	return strings.Join(out, ",")
}

func TestSearchComments(t *testing.T) {
	s, _ := openTestSharded(t, 2, map[string]int{"A": 0, "B": 1})
	pA, err := s.CreatePost(&model.Post{Community: "A", PostFile: "M.1", Title: "tA", CreatorName: "op", CreatedAt: 1000, Content: "x"})
	if err != nil {
		t.Fatal(err)
	}
	pB, err := s.CreatePost(&model.Post{Community: "B", PostFile: "M.2", Title: "tB", CreatorName: "op", CreatedAt: 1000, Content: "y"})
	if err != nil {
		t.Fatal(err)
	}

	// Comments spread >180s apart unless testing floor merge.
	for _, c := range []*model.Comment{
		{PostID: pA.ID, CreatorName: "SomeOne", CreatedAt: 2000, Content: "hello world", IP: "1.1.1.1"},
		{PostID: pB.ID, CreatorName: "someone", CreatedAt: 2500, Content: "tea house", IP: "2.2.2.2"},
		{PostID: pA.ID, CreatorName: "amy", CreatedAt: 3000, Content: "Tea time", IP: "3.3.3.3"},
		{PostID: pB.ID, CreatorName: "SomeOne", CreatedAt: 3500, Content: "secret word", IP: "4.4.4.4"},
		// Merged into floor 2 of pB (within 180s): CreatedAt=3500, LastCommentAt=3600.
		{PostID: pB.ID, CreatorName: "SomeOne", CreatedAt: 3600, Content: "merged line", IP: "4.4.4.4"},
	} {
		if _, err := s.AddComment(c); err != nil {
			t.Fatal(err)
		}
	}

	// Edit floor 2 of pB ("secret word\nmerged line" -> "clean text").
	if _, err := s.UpdateComment(pB.ID, 2, "clean text", "SomeOne", 0); err != nil {
		t.Fatal(err)
	}
	// Delete floor 1 of pA ("hello world").
	if _, err := s.DeleteComment(pA.ID, 1, "SomeOne", 0, "oops"); err != nil {
		t.Fatal(err)
	}

	a, _ := s.Communities().Lookup("A")
	b, _ := s.Communities().Lookup("B")

	for name, tc := range map[string]struct {
		q    CommentSearch
		want string
	}{
		"author nocase":       {CommentSearch{CreatorName: "SOMEONE"}, "B/M.2#2,B/M.2#1"},
		"author+removed":      {CommentSearch{CreatorName: "SOMEONE", ShowRemoved: true}, "B/M.2#2,B/M.2#1,A/M.1#1"},
		"author+window":       {CommentSearch{CreatorName: "someone", Since: 2400, Until: 3000}, "B/M.2#1"},
		"time+keyword":        {CommentSearch{Since: 2000, Until: 3500, Keyword: "TEA"}, "A/M.1#2,B/M.2#1"},
		"time+community+old":  {CommentSearch{CommunityIDs: []int64{a}, Since: 2000, ShowRemoved: true, Sort: SortOld}, "A/M.1#1,A/M.1#2"},
		"regexp":              {CommentSearch{Pattern: regexp.MustCompile(`(?i)tea\s+time`)}, "A/M.1#2"},
		"merged window":       {CommentSearch{CommunityIDs: []int64{b}, Since: 3550, Until: 3700}, "B/M.2#2"},
		"edited miss default": {CommentSearch{Keyword: "secret"}, ""},
		"edited hit history":  {CommentSearch{Keyword: "secret", History: true}, "B/M.2#2@r1"},
		"author+history":      {CommentSearch{CreatorName: "someone", Keyword: "merged", History: true}, "B/M.2#2@r1"},
		"paged":               {CommentSearch{Since: 2000, ShowRemoved: true, Limit: 2, Offset: 1}, "A/M.1#2,B/M.2#1"},
	} {
		got, err := s.SearchComments(tc.q)
		if err != nil || commentHitKeys(got) != tc.want {
			t.Errorf("%s: SearchComments = %s, %v; want %s", name, commentHitKeys(got), err, tc.want)
		}
	}

	// History hit carries the matched revision content.
	hits, err := s.SearchComments(CommentSearch{Keyword: "secret", History: true})
	if err != nil || len(hits) != 1 || !strings.Contains(hits[0].Comment.Content, "secret word") {
		t.Fatalf("history hit content = %+v, %v", hits, err)
	}
}

func TestReindexComments(t *testing.T) {
	e, _ := openTestEngine(t)
	p, err := e.CreatePost(&model.Post{Community: "A", PostFile: "M.1", Title: "t", CreatorName: "op", CreatedAt: 1000, Content: "x"})
	if err != nil {
		t.Fatal(err)
	}
	for _, ts := range []int64{1000, 2000, 3000} {
		if _, err := e.AddComment(&model.Comment{PostID: p.ID, CreatorName: "u", CreatedAt: ts, Content: "msg"}); err != nil {
			t.Fatal(err)
		}
	}
	// Simulate pre-existing DB without 't' time index keys.
	if err := e.commentsDB.DeleteRange([]byte{'t'}, []byte{'u'}, nil); err != nil {
		t.Fatal(err)
	}
	if hits, err := e.SearchComments(CommentSearch{Keyword: "msg"}); err != nil || len(hits) != 0 {
		t.Fatalf("expected 0 hits without 't' index, got %d, %v", len(hits), err)
	}

	// Partial reindex from ts >= 2000.
	scanned, indexed, err := e.ReindexComments(2000)
	if err != nil || scanned != 3 || indexed != 2 {
		t.Fatalf("ReindexComments(2000) = (%d, %d, %v), want (3, 2, nil)", scanned, indexed, err)
	}
	if hits, err := e.SearchComments(CommentSearch{Keyword: "msg"}); err != nil || len(hits) != 2 {
		t.Fatalf("after partial reindex: got %d hits, %v", len(hits), err)
	}

	// Full reindex.
	scanned, indexed, err = e.ReindexComments(0)
	if err != nil || scanned != 3 || indexed != 3 {
		t.Fatalf("ReindexComments(0) = (%d, %d, %v), want (3, 3, nil)", scanned, indexed, err)
	}
	if hits, err := e.SearchComments(CommentSearch{Keyword: "msg"}); err != nil || len(hits) != 3 {
		t.Fatalf("after full reindex: got %d hits, %v", len(hits), err)
	}
}
