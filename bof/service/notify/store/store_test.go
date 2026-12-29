// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestStoreLifecycle(t *testing.T) {
	now := time.Unix(1800000000, 0)
	s, err := Open(filepath.Join(t.TempDir(), "notify.db"), Options{
		MaxPerUser: 5,
		MaxAgeDays: 90,
		Now:        func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// Add mention then upgrade to reply on same target.
	n1, created, err := s.Add(Notification{
		RecipientID: 10, Kind: KindMention, TargetKind: TargetComment,
		CommunityID: 1, PostID: 100, CommentID: 100<<16 | 2, Floor: 2,
		CreatorID: 20, CreatorName: "bob", CreatedAt: now.Unix(),
	})
	if err != nil || !created || n1.Kind != KindMention {
		t.Fatalf("add mention: %+v %v %v", n1, created, err)
	}
	if r, m := s.UnreadCount(10); r != 0 || m != 1 {
		t.Fatalf("unread = %d/%d", r, m)
	}

	n2, created, err := s.Add(Notification{
		RecipientID: 10, Kind: KindReply, TargetKind: TargetComment,
		CommunityID: 1, PostID: 100, CommentID: 100<<16 | 2, Floor: 2,
		CreatorID: 20, CreatorName: "bob", CreatedAt: now.Unix(),
	})
	if err != nil || created || n2.ID != n1.ID || n2.Kind != KindReply {
		t.Fatalf("upgrade to reply: %+v %v %v", n2, created, err)
	}
	if r, m := s.UnreadCount(10); r != 1 || m != 0 {
		t.Fatalf("unread after upgrade = %d/%d", r, m)
	}

	// Duplicate mention is ignored when reply already exists.
	_, created, err = s.Add(Notification{
		RecipientID: 10, Kind: KindMention, TargetKind: TargetComment,
		CommunityID: 1, PostID: 100, CommentID: 100<<16 | 2, Floor: 2,
		CreatorID: 20, CreatorName: "bob", CreatedAt: now.Unix(),
	})
	if err != nil || created {
		t.Fatalf("dup mention should be skipped: %v %v", created, err)
	}

	// Delete target marks notification deleted and read.
	if ch, err := s.MarkTargetDeleted(TargetComment, 100<<16|2, true); err != nil || ch != 1 {
		t.Fatalf("mark deleted: %d %v", ch, err)
	}
	if r, m := s.UnreadCount(10); r != 0 || m != 0 {
		t.Fatalf("unread after delete = %d/%d", r, m)
	}

	// Add 6 more to verify MaxPerUser=5 pruning.
	for i := 1; i <= 6; i++ {
		if _, _, err := s.Add(Notification{
			RecipientID: 10, Kind: KindMention, TargetKind: TargetComment,
			CommunityID: 1, PostID: 100, CommentID: 100<<16 | uint64(10+i),
			CreatedAt: now.Unix() + int64(i),
		}); err != nil {
			t.Fatal(err)
		}
	}
	items, err := s.List(10, KindAll, false, 0, 20)
	if err != nil || len(items) != 5 {
		t.Fatalf("expected 5 pruned items, got %d (%v)", len(items), err)
	}
	if r, m := s.UnreadCount(10); r != 0 || m != 5 {
		t.Fatalf("unread after prune = %d/%d", r, m)
	}

	// Mark all mentions read.
	if ch, err := s.MarkAllRead(10, KindMention); err != nil || ch != 5 {
		t.Fatalf("mark all read: %d %v", ch, err)
	}
	if r, m := s.UnreadCount(10); r != 0 || m != 0 {
		t.Fatalf("unread after mark all = %d/%d", r, m)
	}

	// Purge clears all.
	if rem, err := s.PurgePerson(10); err != nil || rem != 5 {
		t.Fatalf("purge: %d %v", rem, err)
	}
}
