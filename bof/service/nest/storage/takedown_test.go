// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"slices"
	"strings"
	"testing"

	"bof/lib/svctext"
	"bof/service/nest/model"
)

// TestTakeDownKeepsBodies checks that taking a post or comment down keeps
// its text (Lemmy's deleted/removed plus modlog): the notes are only
// rendered, and putting it back shows the text again.
func TestTakeDownKeepsBodies(t *testing.T) {
	e, _ := openTestEngine(t)
	p := mustCreatePost(t, e, "test", "M.1700000000.A.ABC", "the body\n")
	if _, err := e.AddComment(&model.Comment{PostID: p.ID, CreatorName: "bob", Content: "a comment", CreatedAt: 1700000100}); err != nil {
		t.Fatal(err)
	}

	if _, err := e.RemoveComment(p.ID, 1, "boss", 0, "spam"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.RemovePost(p.ID, "boss", 0, "off topic"); err != nil {
		t.Fatal(err)
	}
	got, err := e.GetPost(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Content != "the body\n" || !got.Removed || got.Reason != "off topic" || got.ModPersonName != "boss" {
		t.Fatalf("removed post: content %q removed %v reason %q by %q", got.Content, got.Removed, got.Reason, got.ModPersonName)
	}
	cs, err := e.GetComments(p.ID, 1, 10)
	if err != nil || len(cs) != 1 {
		t.Fatalf("comments: %v, %v", cs, err)
	}
	if cs[0].Content != "a comment" || !cs[0].Removed || cs[0].Reason != "spam" {
		t.Fatalf("removed comment: %+v", cs[0])
	}
	if out, _ := e.RenderFullPostText(p.ID, svctext.UTF8{}); strings.Contains(string(out), "the body") {
		t.Fatalf("a removed post renders its body:\n%s", out)
	}

	if err := e.UndeletePost(p.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.UndeleteComment(p.ID, 1); err != nil {
		t.Fatal(err)
	}
	out, _ := e.RenderFullPostText(p.ID, svctext.UTF8{})
	if !strings.HasPrefix(string(out), "the body\n") || !strings.Contains(string(out), "a comment") || strings.Contains(string(out), "spam") {
		t.Fatalf("put back:\n%s", out)
	}
}

// TestRestoreComment checks that a moderator restores only what a
// moderator removed, noted in the history of the comment.
func TestRestoreComment(t *testing.T) {
	e, _ := openTestEngine(t)
	p := mustCreatePost(t, e, "test", "M.1700000000.A.ABC", "the body\n")
	for _, who := range []string{"bob", "carol"} {
		if _, err := e.AddComment(&model.Comment{PostID: p.ID, CreatorName: who, Content: "by " + who, CreatedAt: 1700000100}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.RemoveComment(p.ID, 1, "boss", 7, "spam"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.DeleteComment(p.ID, 2, "carol", 0, ""); err != nil {
		t.Fatal(err)
	}

	if _, err := e.RestoreComment(p.ID, 2, "boss", 7, "appeal"); err != ErrCommentNotRemoved {
		t.Fatalf("restored one its creator deleted: %v", err)
	}
	rev, err := e.RestoreComment(p.ID, 1, "boss", 7, "appeal")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.RestoreComment(p.ID, 1, "boss", 7, "again"); err != ErrCommentNotRemoved {
		t.Fatalf("restored twice: %v", err)
	}
	cs, _ := e.GetComments(p.ID, 1, 10)
	if len(cs) != 2 || cs[0].DeletedOrRemoved() || !cs[1].Deleted {
		t.Fatalf("comments: %+v", cs)
	}
	revs, _ := e.ListCommentHistory(p.ID, 1)
	if len(revs) != 2 || revs[0].Action != "remove" || revs[1].Revision != rev {
		t.Fatalf("history: %+v", revs)
	}
	if r := revs[1]; r.Action != "restore" || r.EditorName != "boss" || r.EditorID != 7 || r.Reason != "appeal" || r.Content != "by bob" {
		t.Fatalf("restore revision: %+v", r)
	}

	// As in Lemmy, a deleted comment may be removed too; restoring it
	// leaves it deleted.
	if _, err := e.RemoveComment(p.ID, 2, "boss", 7, "evading"); err != nil {
		t.Fatal(err)
	}
	if cs, _ := e.GetComments(p.ID, 1, 10); !cs[1].Deleted || !cs[1].Removed || cs[1].Reason != "evading" {
		t.Fatalf("deleted and removed: %+v", cs[1])
	}
	if _, err := e.RestoreComment(p.ID, 2, "boss", 7, "appeal"); err != nil {
		t.Fatal(err)
	}
	if cs, _ := e.GetComments(p.ID, 1, 10); !cs[1].Deleted || cs[1].Removed || cs[1].Reason != "" {
		t.Fatalf("restored, still deleted: %+v", cs[1])
	}
}

// TestMarkOldRemovals checks that takedowns kept as "delete" before
// creators could delete become "remove", once.
func TestMarkOldRemovals(t *testing.T) {
	e, _ := openTestEngine(t)
	p := mustCreatePost(t, e, "test", "M.1700000000.A.ABC", "the body\n")
	for _, who := range []string{"bob", "carol"} {
		if _, err := e.AddComment(&model.Comment{PostID: p.ID, CreatorName: who, Content: "by " + who, CreatedAt: 1700000100}); err != nil {
			t.Fatal(err)
		}
	}
	old := &model.CommentRevision{PostID: p.ID, Sequence: 1, Revision: 1, CreatorName: "bob", EditorName: "bob", Action: "delete", Content: "by bob"}
	if err := e.historyDB.Set(model.EncodeCommentHistoryKey(p.ID, 1, 1), model.EncodeRFC822CommentRevision(old), nil); err != nil {
		t.Fatal(err)
	}
	if err := e.historyDB.Delete(oldRemovalsKey, nil); err != nil {
		t.Fatal(err)
	}
	if err := e.markOldRemovals(); err != nil {
		t.Fatal(err)
	}
	// A creator's own delete after that stays one.
	if _, err := e.DeleteComment(p.ID, 2, "carol", 0, ""); err != nil {
		t.Fatal(err)
	}
	if err := e.markOldRemovals(); err != nil {
		t.Fatal(err)
	}
	if r, _ := e.GetCommentHistory(p.ID, 1, 1); r == nil || r.Action != "remove" || r.Content != "by bob" {
		t.Fatalf("old takedown: %+v", r)
	}
	if r, _ := e.GetCommentHistory(p.ID, 2, 1); r == nil || r.Action != "delete" {
		t.Fatalf("own delete: %+v", r)
	}
}

func TestRemoveComments(t *testing.T) {
	e, _ := openTestEngine(t)
	p := mustCreatePost(t, e, "test", "M.1700000000.A.ABC", "the body\n")
	for _, who := range []string{"bob", "carol", "dave"} {
		if _, err := e.AddComment(&model.Comment{PostID: p.ID, CreatorName: who, Content: "by " + who, CreatedAt: 1700000100}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.RemoveComment(p.ID, 2, "boss", 7, "first"); err != nil {
		t.Fatal(err)
	}
	// Those removed already or missing are left out.
	got, err := e.RemoveComments(p.ID, []uint32{1, 2, 3, 99}, "boss", 7, "spam")
	if err != nil || !slices.Equal(got, []uint32{1, 3}) {
		t.Fatalf("removed %v, %v", got, err)
	}
	for seq, reason := range map[uint32]string{1: "spam", 2: "first", 3: "spam"} {
		c, err := e.GetComment(model.MakeCommentID(p.ID, seq))
		if err != nil || !c.Removed || c.Reason != reason {
			t.Errorf("comment %d: %+v, %v", seq, c, err)
		}
	}
	if got, err := e.RemoveComments(p.ID, []uint32{1}, "boss", 7, "again"); err != nil || len(got) != 0 {
		t.Errorf("again: %v, %v", got, err)
	}
	if out, _ := e.RenderFullPostText(p.ID, svctext.UTF8{}); strings.Contains(string(out), "by dave") {
		t.Errorf("renders a removed comment:\n%s", out)
	}
}
