// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package model

import "testing"

// Delete is a deletion by the creator, else a removal; Remove is always a
// removal (Lemmy's RemovePost and RemoveComment), even by the creator. The
// two are kept apart, as in Lemmy.
func TestDeleteAndRemove(t *testing.T) {
	var d Deletion
	d.Delete("alice", 1, "alice", 1, "ignored", 100)
	if !d.Deleted || d.Removed || d.Reason != "" || d.DeletedAt != 100 {
		t.Fatalf("Delete by its creator: %+v", d)
	}
	d.Delete("alice", 1, "boss", 2, "spam", 200)
	if !d.Deleted || !d.Removed || d.ModPersonName != "boss" || d.ModPersonID != 2 || d.Reason != "spam" {
		t.Fatalf("Delete by another person: %+v", d)
	}
	d.Unremove()
	if !d.Deleted || d.Removed || d.ModPersonName != "" || d.Reason != "" || d.DeletedAt != 200 {
		t.Fatalf("Unremove: %+v", d)
	}
	d = Deletion{}
	d.Remove("alice", 1, "own rules", 300)
	if d.Deleted || !d.Removed || d.ModPersonName != "alice" || d.Reason != "own rules" || d.DeletedAt != 300 {
		t.Fatalf("Remove by its creator: %+v", d)
	}
	d.Unremove()
	if d.DeletedOrRemoved() || d.DeletedAt != 0 {
		t.Fatalf("Unremove of a removal: %+v", d)
	}
	d.Remove("alice", 1, "own rules", 300)
	d.Restore()
	if d.DeletedOrRemoved() {
		t.Fatalf("Restore: %+v", d)
	}
	if !IsCreator("alice", 0, "alice", 5) || IsCreator("alice", 1, "alice", 5) || IsCreator("alice", 0, "bob", 0) {
		t.Fatalf("IsCreator: by ID when both are known, else by name")
	}
	// BBS user IDs ignore case.
	if !IsCreator("OldUser", 0, "olduser", 0) || !IsCreator("alice", 0, "ALICE", 7) {
		t.Fatalf("IsCreator: names ignore case")
	}
}
