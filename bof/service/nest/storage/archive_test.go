// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"bof/lib/flags"
	"bof/service/nest/model"
)

func archivedTotal(t *testing.T, e *Engine, cid int64) int {
	t.Helper()
	files, err := e.ArchivedFiles(cid)
	if err != nil {
		t.Fatal(err)
	}
	return len(files)
}

// The oldest posts beyond those kept are archived, but not marked or pinned
// ones, which count; they leave the lists and the ranks, and come back when
// marked. One deleted goes to the recycle bin.
func TestArchivePosts(t *testing.T) {
	e, _ := openTestEngine(t)
	if want := fmt.Sprintf("(filemode & %d)", flags.PostBBSMarked|flags.PostFeatured); !strings.Contains(archiveWhere, want) {
		t.Errorf("archiveWhere has not %s", want)
	}
	const total, keep = ArchiveMinRecent + 30, ArchiveMinRecent + 10
	base := time.Date(2020, 12, 31, 23, 50, 0, 0, time.Local).Unix()
	var ids []uint64
	for i := range total {
		at := base + int64(i)*60 // the first 10 in 2020
		p, err := e.CreatePost(&model.Post{Community: "test", PostFile: fmt.Sprintf("M.%d.A.%03X", at, i),
			Title: fmt.Sprint("post ", i), CreatorName: "author", Content: "text\n", CreatedAt: at})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, p.ID)
	}
	cid, _ := e.reg.Lookup("test")
	file := func(i int) string { p, _ := e.GetPostMeta(ids[i]); return p.PostFile }
	for i, mode := range map[int]int{0: flags.PostBBSMarked, 3: flags.PostFeatured} {
		if err := e.SetPostMeta("test", file(i), mode, 0); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := e.VotePost(ids[1], "v", 0, model.VoteUp, 1, ""); err != nil {
		t.Fatal(err)
	}

	if _, err := e.ArchivePosts(cid, 10, false); err == nil {
		t.Error("keeps too few")
	}
	if n, err := e.ArchivePosts(cid, keep, true); err != nil || n != 20 || archivedTotal(t, e, cid) != 0 {
		t.Fatalf("dry run: %d, %v", n, err)
	}
	if n, err := e.ArchivePosts(cid, keep, false); err != nil || n != 20 {
		t.Fatalf("ArchivePosts = %d, %v", n, err)
	}
	if n, err := e.ArchivePosts(cid, keep, false); err != nil || n != 0 {
		t.Fatalf("again: %d, %v", n, err)
	}
	for i, want := range map[int]bool{0: false, 1: true, 3: false, 21: true, 22: false} {
		if p, err := e.GetPost(ids[i]); err != nil || p.Archived() != want || p.Content == "" {
			t.Errorf("post %d: %v, %+v", i, err, p)
		}
	}

	years, _ := e.ArchivedYears(cid)
	// With the marked and the pinned one.
	if len(years) != 2 || years[0] != (ArchivedYear{2020, 10}) || years[1] != (ArchivedYear{2021, 12}) {
		t.Errorf("years: %+v", years)
	}
	for _, y := range years {
		posts, err := e.QueryPosts(PostQuery{CommunityIDs: []int64{cid}, ArchiveYear: y.Year, Limit: total})
		if err != nil || len(posts) != y.Count || posts[0].CreatedAt < posts[y.Count-1].CreatedAt {
			t.Errorf("%d lists %d, %v", y.Year, len(posts), err)
		}
	}

	for _, sort := range []PostSort{SortTopAll, SortMostComments, SortOld, SortActive, SortNew} {
		posts, err := e.QueryPosts(PostQuery{CommunityIDs: []int64{cid}, Sort: sort, Limit: total})
		if err != nil || len(posts) != keep {
			t.Errorf("%s lists %d, %v", sort, len(posts), err)
		}
	}
	if posts, _ := e.QueryPosts(PostQuery{CreatorName: "author", Archived: true, Limit: total}); len(posts) != total {
		t.Errorf("of the author: %d", len(posts))
	}

	// Marked: back in the list, for good.
	if err := e.SetPostMeta("test", file(1), flags.PostBBSMarked, 0); err != nil {
		t.Fatal(err)
	}
	if p, _ := e.GetPostMeta(ids[1]); p.Archived() || archivedTotal(t, e, cid) != 19 {
		t.Error("marked, but archived")
	}
	// Deleted: in the recycle bin.
	if _, err := e.DeletePost(ids[2], "author", 0, ""); err != nil {
		t.Fatal(err)
	}
	if _, n, _ := e.ListTakenDownPosts("test", 10, 0); n != 1 || archivedTotal(t, e, cid) != 18 {
		t.Errorf("recycle bin: %d", n)
	}
	files, err := e.ArchivedFiles(cid)
	if err != nil || len(files) != 18 || !files[file(4)] {
		t.Errorf("files: %d, %v", len(files), err)
	}
}
