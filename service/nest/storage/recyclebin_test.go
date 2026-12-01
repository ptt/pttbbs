// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package storage

import (
	"testing"
	"time"
)

// TestRecycleBin checks the recycle bin of a community: the posts deleted
// or removed, the first taken down first, without those the system took
// down (expired); and that purging removes for good what was taken down
// long ago, but not in a locked community.
func TestRecycleBin(t *testing.T) {
	e, _ := openTestEngine(t)
	deleted := mustCreatePost(t, e, "test", "M.1700000001.A.001", "deleted\n")
	removed := mustCreatePost(t, e, "test", "M.1700000002.A.002", "removed\n")
	expired := mustCreatePost(t, e, "test", "M.1700000003.A.003", "expired\n")
	alive := mustCreatePost(t, e, "test", "M.1700000004.A.004", "alive\n")
	other := mustCreatePost(t, e, "other", "M.1700000005.A.005", "other\n")

	if _, err := e.DeletePost(deleted.ID, "author", 0, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.RemovePost(removed.ID, "boss", 0, "spam"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.RemovePost(expired.ID, SystemTakedownName, 0, "expire"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.RemovePost(other.ID, "boss", 0, "spam"); err != nil {
		t.Fatal(err)
	}

	posts, total, err := e.ListTakenDownPosts("test", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(posts) != 2 || posts[0].ID != deleted.ID || posts[1].ID != removed.ID {
		t.Fatalf("recycle bin: total %d, %d posts %+v", total, len(posts), posts)
	}
	if !posts[0].Deleted || !posts[1].Removed || posts[1].ModPersonName != "boss" || posts[1].Reason != "spam" {
		t.Fatalf("taken down as: %+v %+v", posts[0], posts[1])
	}
	if posts, total, _ := e.ListTakenDownPosts("test", 1, 1); total != 2 || len(posts) != 1 || posts[0].ID != removed.ID {
		t.Fatalf("second page: total %d, %+v", total, posts)
	}
	if posts, total, _ := e.ListTakenDownPosts("test", 0, 0); total != 2 || len(posts) != 0 {
		t.Fatalf("only the total: %d, %+v", total, posts)
	}
	if _, total, _ := e.ListTakenDownPosts("nowhere", 10, 0); total != 0 {
		t.Fatalf("an unknown community has %d", total)
	}

	// Taken back: out of the recycle bin.
	if err := e.UndeletePost(removed.ID); err != nil {
		t.Fatal(err)
	}
	if _, total, _ := e.ListTakenDownPosts("test", 10, 0); total != 1 {
		t.Fatalf("after taking one back: %d", total)
	}

	// Long ago: purged, the expired one too; not the alive one, nor those
	// of a locked community.
	old := time.Now().Add(-48 * time.Hour).Unix()
	for _, id := range []uint64{deleted.ID, expired.ID, other.ID} {
		if _, err := e.metaDB.Exec("UPDATE posts SET deleted_at = ? WHERE id = ?", old, id); err != nil {
			t.Fatal(err)
		}
	}
	cid, _ := e.reg.Lookup("other")
	if err := e.reg.Lock(cid, "sysop", "restoring"); err != nil {
		t.Fatal(err)
	}
	if n, err := e.PurgeTakenDownPosts(24 * time.Hour); err != nil || n != 2 {
		t.Fatalf("PurgeTakenDownPosts = %d, %v; want 2", n, err)
	}
	for _, id := range []uint64{deleted.ID, expired.ID} {
		if p, err := e.GetPost(id); err == nil && p != nil {
			t.Fatalf("post %d not purged", id)
		}
	}
	for _, id := range []uint64{removed.ID, alive.ID, other.ID} {
		if _, err := e.GetPost(id); err != nil {
			t.Fatalf("post %d purged: %v", id, err)
		}
	}
	if _, total, _ := e.ListTakenDownPosts("test", 10, 0); total != 0 {
		t.Fatalf("recycle bin after purging: %d", total)
	}
}
