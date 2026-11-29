// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package storage

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"pttbbs/nest/model"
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
