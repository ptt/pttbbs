// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package storage

import (
	"path/filepath"
	"testing"

	"pttbbs/nest/model"
)

func TestRestoreCommunity(t *testing.T) {
	tmpDir := t.TempDir()
	cfg := testEngineConfig(tmpDir)
	cfg.BBSHome = tmpDir
	e, err := OpenEngine(cfg)
	if err != nil {
		t.Fatalf("OpenEngine: %v", err)
	}
	defer e.Close()

	mk := func(board, file, body string) *model.Post {
		t.Helper()
		p, err := e.CreatePost(&model.Post{Community: board, PostFile: file, Title: "t " + file,
			CreatorName: "author", CreatedAt: 1727800000, Content: body})
		if err != nil {
			t.Fatalf("CreatePost: %v", err)
		}
		return p
	}
	comment := func(id uint64, who, text string) {
		t.Helper()
		if _, err := e.AddComment(&model.Comment{PostID: id, CreatorName: who, Content: text, CreatedAt: 1727800100}); err != nil {
			t.Fatalf("AddComment: %v", err)
		}
	}
	a1 := mk("BoardA", "M.1.A.001", "first body")
	a2 := mk("BoardA", "M.2.A.002", "second body")
	b1 := mk("BoardB", "M.3.A.003", "other board")
	comment(a1.ID, "c1", "nice")
	if _, _, err := e.VotePost(a1.ID, "v1", 0, model.VoteUp, 1727800200, ""); err != nil {
		t.Fatalf("VotePost: %v", err)
	}
	if _, _, err := e.UpdatePost(a1.ID, "t edited", "first body edited", "author", 0, 0); err != nil {
		t.Fatalf("UpdatePost: %v", err)
	}
	backup := filepath.Join(tmpDir, "backup")
	if _, err := e.Backup(backup); err != nil {
		t.Fatalf("Backup: %v", err)
	}

	// Since the backup: a comment, a vote and an edit on a1, a2 purged,
	// a3 new, and BoardB changed too.
	comment(a1.ID, "c2", "later")
	if _, _, err := e.VotePost(a1.ID, "v2", 0, model.VoteDown, 1727800300, ""); err != nil {
		t.Fatalf("VotePost: %v", err)
	}
	if _, _, err := e.UpdatePost(a1.ID, "t again", "first body again", "author", 0, 0); err != nil {
		t.Fatalf("UpdatePost: %v", err)
	}
	if err := e.PurgePost(a2.ID); err != nil {
		t.Fatalf("PurgePost: %v", err)
	}
	a3 := mk("BoardA", "M.4.A.004", "newer")
	comment(b1.ID, "c3", "kept")

	dirs, err := ExpandVerifyDirs([]string{backup})
	if err != nil {
		t.Fatalf("ExpandVerifyDirs: %v", err)
	}
	opts := RestoreCommunityOptions{Dirs: dirs, CommunitiesDB: FindCommunitiesDB(dirs), Community: "boarda"}

	dry := opts
	dry.DryRun = true
	res, err := e.RestoreCommunity(dry)
	if err != nil || res.Restored != 2 || res.Purged != 2 || res.Kept != 0 {
		t.Fatalf("dry run = %+v, %v", res, err)
	}
	if _, err := e.GetPost(a3.ID); err != nil {
		t.Fatalf("dry run purged a3: %v", err)
	}

	keep := opts
	keep.KeepNewer = true
	if res, err = e.RestoreCommunity(keep); err != nil || res.Restored != 2 || res.Purged != 1 || res.Kept != 1 {
		t.Fatalf("keep newer = %+v, %v", res, err)
	}
	if _, err := e.GetPost(a3.ID); err != nil {
		t.Fatalf("a3 not kept: %v", err)
	}

	if res, err = e.RestoreCommunity(opts); err != nil || res.Restored != 2 || res.Purged != 3 || res.Kept != 0 {
		t.Fatalf("restore = %+v, %v", res, err)
	}
	if _, err := e.GetPost(a3.ID); err == nil {
		t.Errorf("a3 (newer than the backup) still there")
	}
	got, err := e.GetPost(a1.ID)
	if err != nil {
		t.Fatalf("GetPost(a1): %v", err)
	}
	if got.Title != "t edited" || got.Content != "first body edited" || got.Upvotes != 1 || got.Downvotes != 0 || got.NumComments != 1 {
		t.Errorf("a1 = %+v", got)
	}
	if cs, err := e.GetComments(a1.ID, 1, 100); err != nil || len(cs) != 1 || cs[0].Content != "nice" {
		t.Errorf("comments of a1 = %+v, %v", cs, err)
	}
	if vs, err := e.GetVotes(a1.ID); err != nil || len(vs) != 1 || vs[0].PersonName != "v1" {
		t.Errorf("votes of a1 = %+v, %v", vs, err)
	}
	if revs, err := e.ListPostHistory(a1.ID); err != nil || len(revs) != 1 {
		t.Errorf("history of a1 = %+v, %v", revs, err)
	}
	if got, err := e.GetPost(a2.ID); err != nil || got.Content != "second body" || got.Community != "BoardA" {
		t.Errorf("a2 = %+v, %v", got, err)
	}
	if n, err := e.GetCommentCount(b1.ID); err != nil || n != 1 {
		t.Errorf("BoardB touched: %d comments, %v", n, err)
	}
}

func TestCommunityLock(t *testing.T) {
	dir := t.TempDir()
	r, err := OpenCommunityRegistry(dir)
	if err != nil {
		t.Fatal(err)
	}
	id, err := r.Ensure("Test")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Locked(id); ok {
		t.Fatal("locked at first")
	}
	if err := r.Lock(id, "sysop", "restore"); err != nil {
		t.Fatal(err)
	}
	if err := r.Lock(9999, "sysop", ""); err == nil {
		t.Error("locked an unknown community")
	}
	r.Close()

	if r, err = OpenCommunityRegistry(dir); err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if l, ok := r.Locked(id); !ok || l.LockedBy != "sysop" || l.Reason != "restore" {
		t.Fatalf("lock after reopening = %+v, %v", l, ok)
	}
	if ls := r.Locks(); len(ls) != 1 {
		t.Errorf("Locks = %+v", ls)
	}
	if was, err := r.Unlock(id); err != nil || !was {
		t.Fatalf("Unlock = %v, %v", was, err)
	}
	if was, _ := r.Unlock(id); was {
		t.Error("unlocked twice")
	}
	if _, ok := r.Locked(id); ok {
		t.Error("still locked")
	}
}
