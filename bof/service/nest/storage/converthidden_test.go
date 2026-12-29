// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"os"
	"strings"
	"testing"

	"bof/service/nest/model"
)

// hideOldStyle hides p as nest.svc did before dbe073bd7: Hidden alone.
func hideOldStyle(t *testing.T, e *Engine, p *model.Post) {
	t.Helper()
	p.Hidden = true
	if err := putPost(e.postsDB, p); err != nil {
		t.Fatal(err)
	}
	if _, err := e.metaDB.Exec(`UPDATE posts SET locked = 1 WHERE id = ?`, p.ID); err != nil {
		t.Fatal(err)
	}
}

func TestConvertHiddenPosts(t *testing.T) {
	e, _ := openTestEngine(t)
	defer func(n int) { convertHiddenBatch = n }(convertHiddenBatch)
	convertHiddenBatch = 2
	const head = "作者: a (A)\n看板: B\n標題: t\n時間: Thu Oct  3 00:00:00 2024\n\n"
	shown := mustCreatePost(t, e, "B", "M.1.A.001", head+"shown\n")
	old := mustCreatePost(t, e, "B", "M.2.A.002", head+"secret two\n")
	newer := mustCreatePost(t, e, "B", "M.3.A.003", head+"secret three\n")
	noHider := mustCreatePost(t, e, "B", "M.4.A.004", head+"secret four\n")
	locked := mustCreatePost(t, e, "L", "M.5.A.005", head+"secret five\n")
	for _, p := range []*model.Post{old, noHider, locked} {
		hideOldStyle(t, e, p)
	}
	if err := e.HidePost(newer.ID, true, "mod2", 2); err != nil {
		t.Fatal(err)
	}
	mod := e.Communities().Moderation()
	mod.AddModlog(&ModlogEntry{CommunityID: old.CommunityID, Kind: ModlogHidePost, PostID: old.ID, ModPersonName: "mod1", ModPersonID: 1})
	if err := e.Communities().Lock(locked.CommunityID, "op", "restore"); err != nil {
		t.Fatal(err)
	}

	// Readers do not get the text an older lock kept.
	if got, _ := e.GetPost(old.ID); strings.Contains(got.ShownContent(), "secret") {
		t.Errorf("ShownContent = %q", got.ShownContent())
	}
	if hits, _ := e.SearchPosts(PostSearch{Keyword: "secret two"}); len(hits) != 0 {
		t.Errorf("search found %d hidden posts", len(hits))
	}

	var total ConvertHiddenStep
	sum := func(st ConvertHiddenStep) {
		total.Scanned += st.Scanned
		total.Hidden += st.Hidden
		total.Converted += st.Converted
		total.Skipped += st.Skipped
		total.Failed += st.Failed
		total.Posts = append(total.Posts, st.Posts...)
	}
	// A dry run lists them and changes nothing.
	if err := e.ConvertHiddenPosts(context.Background(), true, sum); err != nil {
		t.Fatal(err)
	}
	if total.Scanned != 5 || total.Hidden != 4 || total.Converted != 2 || total.Skipped != 1 ||
		len(total.Posts) != 2 || total.Posts[0].ID != old.ID || total.Posts[0].Hider != "mod1" ||
		total.Posts[1].ID != noHider.ID || total.Posts[1].Hider != "" {
		t.Fatalf("dry run = %+v", total)
	}
	if got, _ := e.GetPost(old.ID); !strings.Contains(got.Content, "secret two") {
		t.Fatalf("dry run changed %q", got.Content)
	}
	if after, _ := e.hiddenCursor(); after != 0 {
		t.Fatalf("dry run kept cursor %d", after)
	}

	// Stopped after the first step, it resumes there.
	total = ConvertHiddenStep{}
	ctx, cancel := context.WithCancel(context.Background())
	err := e.ConvertHiddenPosts(ctx, false, func(st ConvertHiddenStep) { sum(st); cancel() })
	if err != context.Canceled || total.Scanned != 2 || total.Converted != 1 {
		t.Fatalf("stopped run = %v, %+v", err, total)
	}
	if after, done := e.hiddenCursor(); after != old.ID || done {
		t.Fatalf("cursor = %d, %v", after, done)
	}
	if err := e.ConvertHiddenPosts(context.Background(), false, sum); err != nil {
		t.Fatal(err)
	}
	if total.Scanned != 5 || total.Converted != 2 || total.Skipped != 1 || total.Failed != 0 {
		t.Fatalf("run = %+v", total)
	}
	placeholder := head + model.HiddenPostBody + "\n"
	for _, c := range []struct {
		p      *model.Post
		text   string
		editor string
	}{{old, "secret two", "mod1"}, {noHider, "secret four", ""}, {newer, "secret three", "mod2"}} {
		got, _ := e.GetPost(c.p.ID)
		revs, _ := e.ListPostHistory(c.p.ID)
		if !got.Hidden || got.Content != placeholder || len(revs) != 1 ||
			!strings.Contains(revs[0].Content, c.text) || revs[0].EditorName != c.editor {
			t.Errorf("post %d = %q, history %+v", c.p.ID, got.Content, revs)
		}
		if b, _ := os.ReadFile(e.BoardFilePath(got)); string(b) != placeholder {
			t.Errorf("file of post %d = %q", c.p.ID, b)
		}
	}
	if got, _ := e.GetPost(locked.ID); !strings.Contains(got.Content, "secret five") {
		t.Errorf("post in a locked community converted: %q", got.Content)
	}
	if got, _ := e.GetPost(shown.ID); got.Hidden || got.Content != head+"shown\n" {
		t.Errorf("shown post = %+v", got)
	}
	if _, done := e.hiddenCursor(); !done {
		t.Error("not done")
	}

	// Run again (done): it starts over and converts what was skipped.
	if _, err := e.Communities().Unlock(locked.CommunityID); err != nil {
		t.Fatal(err)
	}
	total = ConvertHiddenStep{}
	if err := e.ConvertHiddenPosts(context.Background(), false, sum); err != nil {
		t.Fatal(err)
	}
	if total.Scanned != 5 || total.Converted != 1 || total.Posts[0].ID != locked.ID {
		t.Fatalf("second run = %+v", total)
	}
	if revs, _ := e.ListPostHistory(old.ID); len(revs) != 1 {
		t.Errorf("converted twice: %d revisions", len(revs))
	}
}
