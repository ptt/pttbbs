// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"testing"
	"time"
)

// TestRecycleBin checks the recycle bin of a community: the posts deleted
// or removed, the first taken down first, without those the system took
// down (expired); that ArchiveTakenDownPosts hides old ones while keeping
// their data; and that PurgeTakenDownPosts removes them for good. Both
// skip locked communities.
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

	// Long ago: archived out of the recycle bin (data kept), the expired
	// one too; not the alive one, nor those of a locked community.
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
	if n, err := e.ArchiveTakenDownPosts(24 * time.Hour); err != nil || n != 2 {
		t.Fatalf("ArchiveTakenDownPosts = %d, %v; want 2", n, err)
	}
	for _, id := range []uint64{deleted.ID, expired.ID} {
		p, err := e.GetPost(id)
		if err != nil || p == nil {
			t.Fatalf("post %d missing after archive: %v", id, err)
		}
		if p.ArchivedAt == 0 {
			t.Fatalf("post %d not archived", id)
		}
		if revs, err := e.ListPostHistory(id); err != nil || len(revs) == 0 {
			t.Fatalf("post %d history lost: %d, %v", id, len(revs), err)
		}
	}
	for _, id := range []uint64{removed.ID, alive.ID, other.ID} {
		p, err := e.GetPost(id)
		if err != nil {
			t.Fatalf("post %d missing: %v", id, err)
		}
		if p.ArchivedAt != 0 {
			t.Fatalf("post %d unexpectedly archived: %d", id, p.ArchivedAt)
		}
	}
	if _, total, _ := e.ListTakenDownPosts("test", 10, 0); total != 0 {
		t.Fatalf("recycle bin after archiving: %d", total)
	}
	if n, err := e.ArchiveTakenDownPosts(24 * time.Hour); err != nil || n != 0 {
		t.Fatalf("second ArchiveTakenDownPosts = %d, %v; want 0", n, err)
	}
	// Restoring an archived post clears ArchivedAt.
	if err := e.UndeletePost(deleted.ID); err != nil {
		t.Fatal(err)
	}
	if p, err := e.GetPost(deleted.ID); err != nil || p.ArchivedAt != 0 || p.DeletedOrRemoved() {
		t.Fatalf("restored archived post: %+v, %v", p, err)
	}
	// PurgeTakenDownPosts permanently removes old taken-down posts,
	// including archived ones, but skips locked communities.
	if n, err := e.PurgeTakenDownPosts(24 * time.Hour); err != nil || n != 1 {
		t.Fatalf("PurgeTakenDownPosts = %d, %v; want 1", n, err)
	}
	if p, err := e.GetPost(expired.ID); err == nil && p != nil {
		t.Fatalf("expired post %d not purged", expired.ID)
	}
	for _, id := range []uint64{deleted.ID, removed.ID, alive.ID, other.ID} {
		if _, err := e.GetPost(id); err != nil {
			t.Fatalf("post %d purged: %v", id, err)
		}
	}
}
