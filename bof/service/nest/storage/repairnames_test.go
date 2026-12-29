// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"testing"

	"github.com/cockroachdb/pebble"

	"bof/service/nest/model"
)

func TestRepairNames(t *testing.T) {
	const big5, name = "[\xa8t\xb2\xce]", "[系統]"
	e, _ := openTestEngine(t)
	p := mustCreatePost(t, e, "A", "M.1.A.001", "body")
	ok := mustCreatePost(t, e, "A", "M.2.A.001", "body")

	// New names are kept in UTF-8 whatever they come in.
	created, err := e.CreatePost(&model.Post{Community: "A", PostFile: "M.3.A.001", Title: "t", CreatorName: big5, Content: "x"})
	if err != nil || created.CreatorName != name {
		t.Fatalf("created by %q: %v", created.CreatorName, err)
	}

	// Kept in Big5 by older versions.
	p.CreatorName = big5
	if err := putPostMeta(e.postsDB, p); err != nil {
		t.Fatal(err)
	}
	if _, err := e.metaDB.Exec(`UPDATE posts SET creator_name = ? WHERE id = ?`, big5, p.ID); err != nil {
		t.Fatal(err)
	}
	c := &model.Comment{PostID: ok.ID, Sequence: 1, CreatorName: big5, Content: "hi", CreatedAt: 1727800001}
	_ = e.commentsDB.Set(model.EncodeCommentKey(ok.ID, 1), model.EncodeRFC822Comment(c), pebble.Sync)
	_ = e.commentsDB.Set(model.EncodeAuthorCommentKey(big5, c.CreatedAt, ok.ID, 1), nil, pebble.Sync)
	if _, _, err := e.AddCrosspost("A", "M.1.A.001", "B", "M.9.A.001", "bob", 0, 1727800002, false); err != nil {
		t.Fatal(err)
	}
	x := &model.CrosspostRecord{SourcePostID: p.ID, TargetPostFile: "M.9.A.001", CreatorName: big5, CreatedAt: 1727800002}
	_ = e.postsDB.Set(model.EncodeCrosspostKey(p.ID, 1), model.EncodeRFC822Crosspost(x), pebble.Sync)
	if _, err := e.metaDB.Exec(`UPDATE crossposts SET creator_name = ?`, big5); err != nil {
		t.Fatal(err)
	}
	if _, err := e.reg.db.Exec(`INSERT INTO person (name, deleted, published) VALUES (?, 1, 1)`, big5); err != nil {
		t.Fatal(err)
	}
	if err := e.reg.loadPersons(); err != nil {
		t.Fatal(err)
	}

	st, err := e.RepairNames(RepairNamesOptions{Comments: true, DryRun: true})
	if err != nil || st != (RepairNamesStats{Posts: 1, Crossposts: 1, Comments: 1, Persons: 1}) {
		t.Fatalf("dry run: %s %v", st, err)
	}
	st, err = e.RepairNames(RepairNamesOptions{Comments: true})
	if err != nil || st != (RepairNamesStats{Posts: 1, Crossposts: 1, Comments: 1, Persons: 1}) {
		t.Fatalf("%s %v", st, err)
	}
	if got, _ := e.GetPost(p.ID); got.CreatorName != name {
		t.Errorf("post by %q", got.CreatorName)
	}
	if meta, _, _ := e.readPostRecord(p.ID); meta["CreatorName"] != name {
		t.Errorf("post record by %q", meta["CreatorName"])
	}
	if cs, _ := e.GetComments(ok.ID, 1, 10); len(cs) != 1 || cs[0].CreatorName != name {
		t.Errorf("comments %+v", cs)
	}
	if v, closer, err := e.commentsDB.Get(model.EncodeAuthorCommentKey(name, c.CreatedAt, ok.ID, 1)); err != nil {
		t.Errorf("author key: %v", err)
	} else {
		_ = v
		closer.Close()
	}
	if _, _, err := e.commentsDB.Get(model.EncodeAuthorCommentKey(big5, c.CreatedAt, ok.ID, 1)); err == nil {
		t.Error("old author key left")
	}
	if xs, _ := e.GetCrossposts("A", "M.1.A.001"); len(xs) != 1 || xs[0].CreatorName != name {
		t.Errorf("crossposts %+v", xs)
	}
	var n int
	_ = e.metaDB.QueryRow(`SELECT COUNT(*) FROM crossposts WHERE creator_name = ?`, name).Scan(&n)
	if n != 1 {
		t.Errorf("crosspost rows %d", n)
	}
	if per, err := e.reg.Person(0, big5); err != nil || per.Name != name {
		t.Errorf("person %+v %v", per, err)
	}

	// Nothing left.
	st, err = e.RepairNames(RepairNamesOptions{Comments: true})
	if err != nil || st != (RepairNamesStats{}) {
		t.Errorf("again: %s %v", st, err)
	}
}

func TestFixNameHeader(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"CreatorName: [\xa8t\xb2\xce]\nCreatorID: 0\n\nbody", "CreatorName: [系統]\nCreatorID: 0\n\nbody"},
		{"Title: t\nCreatorName:   \xbc\xc6.\n", "Title: t\nCreatorName: 數.\n"},
		{"CreatorName: bob\n", "CreatorName: bob\n"},
		{"Title: t\n\nCreatorName: \xa8t\n", "Title: t\n\nCreatorName: \xa8t\n"},
	} {
		if got, _ := fixNameHeader([]byte(c.in)); string(got) != c.want {
			t.Errorf("fixNameHeader(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestRepairNamesStops(t *testing.T) {
	e, _ := openTestEngine(t)
	mustCreatePost(t, e, "A", "M.1.A.001", "body")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := e.RepairNames(RepairNamesOptions{Ctx: ctx}); err != context.Canceled {
		t.Errorf("err %v", err)
	}
}
