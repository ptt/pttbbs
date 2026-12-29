// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package importer

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bof-site/siteconst"
	"bof-site/fhdr"
	"bof/lib/flags"
	"bof/lib/svctext"
	"bof/service/nest/model"
	"bof/service/nest/storage"
)

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func readString(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A hidden (what PTT calls locked) post keeps its name. Hiding keeps the
// content as a revision and leaves a placeholder (no comments); showing
// pops the revision back. .DIR gets it with FILE_HIDE.
func TestHidePost(t *testing.T) {
	tempDir := t.TempDir()
	boardDir := filepath.Join(tempDir, "boards", "L", "LockBoard")
	if err := os.MkdirAll(boardDir, 0755); err != nil {
		t.Fatal(err)
	}
	cfg := storage.Config{
		BBSHome: tempDir, Files: BoardFiles(tempDir),
		DataDir:  filepath.Join(tempDir, "engine"),
		CacheDir: "boards",
		Codec:    svctext.UTF8{},
	}
	engine, err := storage.OpenEngine(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { engine.Close() }()

	const (
		mName = "M.1728000001.A.001"
		head  = "作者: userA (A)\n看板: LockBoard\n標題: t\n時間: Thu Oct  3 00:00:00 2024\n\n"
		body  = head + "secret body\n"
	)
	mPath := filepath.Join(boardDir, mName)
	p, err := engine.CreatePost(&model.Post{Community: "LockBoard", PostFile: mName, Title: "t", CreatorName: "userA", Content: body})
	if err != nil {
		t.Fatal(err)
	}
	if !exists(mPath) {
		t.Fatalf("board file not rendered")
	}

	if err := engine.HidePostByCommunityFile("LockBoard", mName, true, "sysop", 1); err != nil {
		t.Fatalf("HidePostByCommunityFile: %v", err)
	}
	got, err := engine.GetPostByCommunityFile("LockBoard", mName)
	if err != nil || got.ID != p.ID || !got.Hidden || got.PostFile != mName {
		t.Fatalf("locked post = %+v, %v", got, err)
	}
	placeholder := head + model.HiddenPostBody + "\n"
	if got.Content != placeholder || readString(t, mPath) != placeholder {
		t.Fatalf("locked post content %q, file %q", got.Content, readString(t, mPath))
	}
	revs, err := engine.ListPostHistory(p.ID)
	if err != nil || len(revs) != 1 || revs[0].Content != body || revs[0].EditorName != "sysop" {
		t.Fatalf("history of a locked post = %+v, %v", revs, err)
	}
	// Hiding again changes nothing; deleting is refused.
	if err := engine.HidePost(p.ID, true, "other", 2); err != nil {
		t.Fatal(err)
	}
	if revs, _ := engine.ListPostHistory(p.ID); len(revs) != 1 {
		t.Fatalf("hiding twice kept %d revisions", len(revs))
	}
	if _, err := engine.RemovePost(p.ID, "mod", 3, ""); err != storage.ErrPostHidden {
		t.Fatalf("RemovePost of a locked post = %v", err)
	}
	// A comment that raced the lock is not rendered.
	if _, err := engine.AddComment(&model.Comment{PostID: p.ID, CreatorName: "userB", Content: "push"}); err != nil {
		t.Fatal(err)
	}
	_ = engine.RenderAndSave(got)
	if readString(t, mPath) != placeholder {
		t.Fatalf("rendering a locked post wrote %q", readString(t, mPath))
	}
	// The site may have its own placeholder.
	if err := os.MkdirAll(filepath.Join(tempDir, "etc"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tempDir, siteconst.FN_HIDDEN_POST), []byte("site text\n"), 0644); err != nil {
		t.Fatal(err)
	}
	_ = engine.RenderAndSave(got)
	if readString(t, mPath) != head+"site text\n" {
		t.Fatalf("site placeholder rendered %q", readString(t, mPath))
	}
	_ = os.Remove(filepath.Join(tempDir, siteconst.FN_HIDDEN_POST))
	// mbbsd syncs filemode with FILE_HIDE, which stays Post.Hidden.
	if err := engine.SetPostMeta("LockBoard", mName, flags.PostBBSMarked|flags.PostHidden, 0); err != nil {
		t.Fatalf("SetPostMeta: %v", err)
	}

	stats, err := SyncDir(engine, SyncDirOptions{BBSHome: tempDir, Board: "LockBoard", Rebuild: true})
	if err != nil {
		t.Fatal(err)
	}
	recs := readDirRecords(t, filepath.Join(boardDir, ".DIR"))
	if len(recs) != 1 || recFilename(recs[0]) != mName || stats.Rendered != 0 ||
		binary.LittleEndian.Uint16(recs[0][fhdr.FilemodeOff:]) != flags.PostBBSMarked|flags.PostHidden {
		t.Fatalf("rebuilt .DIR: %d records, first %q, %d rendered", len(recs), recFilename(recs[0]), stats.Rendered)
	}

	// The lock survives rebuilding SQLite from Pebble.
	engine.FlushDirtyDeltas()
	if _, _, err := engine.RebuildSQLiteFromPebble(); err != nil {
		t.Fatal(err)
	}
	if got, _ := engine.GetPost(p.ID); !got.Hidden || got.Filemode != flags.PostBBSMarked {
		t.Fatalf("post after rebuild: %+v", got)
	}

	if err := engine.HidePost(p.ID, false, "sysop", 1); err != nil {
		t.Fatal(err)
	}
	got, _ = engine.GetPost(p.ID)
	if revs, _ := engine.ListPostHistory(p.ID); got.Hidden || got.Content != body || len(revs) != 0 ||
		!strings.HasPrefix(readString(t, mPath), body) || !strings.Contains(readString(t, mPath), "push") {
		t.Fatalf("unlocked post %+v, %d revisions, file %q", got, len(revs), readString(t, mPath))
	}

	// Importing a hidden post (FILE_HIDE) whose file still has the content,
	// as hidden before the placeholder: hiding it again converts it.
	importDir := filepath.Join(tempDir, "boards", "I", "ImportLock")
	if err := os.MkdirAll(importDir, 0755); err != nil {
		t.Fatal(err)
	}
	article := "作者: userA (A)\n看板: ImportLock\n標題: hidden\n時間: Thu Oct  3 00:00:00 2024\n\nhidden body\n"
	if err := os.WriteFile(filepath.Join(importDir, "M.1728000003.A.003"), []byte(article), 0644); err != nil {
		t.Fatal(err)
	}
	dir := dirFixture{filename: "M.1728000003.A.003", owner: "userA", title: "hidden", filemode: flags.PostHidden}.record()
	if err := os.WriteFile(filepath.Join(importDir, ".DIR"), dir, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportBoard(engine, ImportBoardOptions{BBSHome: tempDir, Board: "ImportLock", Overwrite: true}); err != nil {
		t.Fatal(err)
	}
	hp, err := engine.GetPostByCommunityFile("ImportLock", "M.1728000003.A.003")
	if err != nil || !hp.Hidden || hp.Filemode&flags.PostHidden != 0 || hp.Content == "" {
		t.Fatalf("imported hidden post = %+v, %v", hp, err)
	}
	if err := engine.HidePost(hp.ID, true, "tool", 0); err != nil {
		t.Fatal(err)
	}
	hp, _ = engine.GetPost(hp.ID)
	if revs, _ := engine.ListPostHistory(hp.ID); !model.IsHiddenPostText(hp.Content) || len(revs) != 1 ||
		!strings.Contains(revs[0].Content, "hidden body") {
		t.Fatalf("converted hidden post = %q, %+v", hp.Content, revs)
	}
}
