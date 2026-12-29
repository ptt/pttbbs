// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"path/filepath"
	"testing"

	"bof/service/nest/model"
)

// TestLastCommentAt checks that the time of the last comment survives a
// rebuild, and that an import takes it from the comments.
func TestLastCommentAt(t *testing.T) {
	e, _ := openTestEngine(t)
	want := func(id uint64, at int64) {
		t.Helper()
		if p, err := e.GetPostMeta(id); err != nil || p.LastCommentAt != at {
			t.Fatalf("GetPostMeta(%d) = %+v, %v; want LastCommentAt %d", id, p, err, at)
		}
	}
	live, err := e.CreatePost(&model.Post{Community: "Test", PostFile: "M.1700000000.A.001", Title: "t", CreatorName: "a", CreatedAt: 1700000000, Content: "body"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.AddComment(&model.Comment{PostID: live.ID, CreatorName: "b", Content: "c", CreatedAt: 1700000500}); err != nil {
		t.Fatal(err)
	}
	e.FlushDirtyDeltas()
	want(live.ID, 1700000500)

	imported := &model.Post{Community: "Test", PostFile: "M.1700000001.A.002", Title: "t2", CreatorName: "a", CreatedAt: 1700000001, Content: "body"}
	if err := e.ImportPostBatch([]*ImportedPostData{{
		Post:     imported,
		Comments: []*model.Comment{{CreatorName: "b", Content: "c", CreatedAt: 1700000900}},
	}}, ""); err != nil {
		t.Fatal(err)
	}
	want(imported.ID, 1700000900)

	if _, _, err := e.RebuildSQLiteFromPebble(); err != nil {
		t.Fatal(err)
	}
	want(live.ID, 1700000500)
	want(imported.ID, 1700000900)
}

// TestMissingIndexes checks that sqlIndexes has every index of the schema,
// and that opening an older database creates the ones it lacks.
func TestMissingIndexes(t *testing.T) {
	e, _ := openTestEngine(t)
	mustCreateMarkdown(t, e)
	var n int
	if err := e.metaDB.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND sql IS NOT NULL").Scan(&n); err != nil || n != len(sqlIndexes) {
		t.Errorf("the schema has %d indexes, sqlIndexes %d (%v)", n, len(sqlIndexes), err)
	}
	if got := missingIndexes(e.metaDB); len(got) != 0 {
		t.Errorf("missing %v in a new database", got)
	}
	if _, err := e.metaDB.Exec("DROP INDEX idx_posts_listed_active"); err != nil {
		t.Fatal(err)
	}
	if got := missingIndexes(e.metaDB); len(got) != 1 || got[0] != "idx_posts_listed_active" {
		t.Errorf("missing = %v", got)
	}
	db, err := openMetaDB(filepath.Join(e.cfg.DataDir, "meta.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if got := missingIndexes(db); len(got) != 0 {
		t.Errorf("still missing %v after opening", got)
	}
}
