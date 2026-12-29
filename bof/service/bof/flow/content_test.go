// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import (
	"errors"
	"strings"
	"testing"
)

type contBBS struct {
	*bbs
	idErr error
	calls int
}

func (b *contBBS) CreatePost(Actor, NewPost) (string, error) { return "M.1.A.000", nil }
func (b *contBBS) PostID(string, string) (int32, error)      { return 9, b.idErr }
func (b *contBBS) LikePost(Actor, int32, int) error          { b.calls++; return nil }
func (b *contBBS) CreateComment(Actor, int32, string, int) (int, error) {
	b.calls++
	return 3, nil
}
func (b *contBBS) Post(Actor, PostKey) (Post, error) {
	return Post{OnBoard: "Test", Title: "Hello"}, nil
}
func (b *contBBS) RemoveComment(Actor, int32, int, CommentRemoval) error {
	b.calls++
	return nil
}

func TestContent(t *testing.T) {
	b := &contBBS{bbs: &bbs{}}
	f, a := &Flows{BBS: b}, Actor{Name: "a"}
	if id, file, err := f.CreatePost(a, NewPost{Board: "Test"}); id != 9 || file == "" || err != nil {
		t.Error(id, file, err)
	}
	// It is posted, whatever is known of it.
	b.idErr = errors.New("unknown")
	if id, file, err := f.CreatePost(a, NewPost{Board: "Test"}); id != 0 && id != 9 || file == "" || err != nil {
		t.Error(id, file, err)
	}
	for _, score := range []int{-2, 2} {
		if f.LikePost(a, 1, score) == nil {
			t.Errorf("score %d was taken", score)
		}
		if _, err := f.CreateComment(a, 1, "x", score); err == nil {
			t.Errorf("vote %d was taken", score)
		}
	}
	if _, err := f.CreateComment(a, 1, "", 0); err == nil || b.calls != 0 {
		t.Error(err, b.calls)
	}
	if n, err := f.CreateComment(a, 1, "x", 1); n != 3 || err != nil {
		t.Error(n, err)
	}
}

func TestRemoveCommentMail(t *testing.T) {
	b := &contBBS{bbs: &bbs{}}
	f, mod := &Flows{BBS: b}, Actor{Name: "mod"}
	// Removing someone else's comment mails the reason and text.
	if err := f.RemoveComment(mod, 5, 2, CommentRemoval{Author: "bob", Content: "bad text", Reason: "spam", Removed: true}); err != nil {
		t.Fatal(err)
	}
	if len(b.log) != 1 || b.log[0] != "notify" || !strings.Contains(b.body, "原因: spam") ||
		!strings.Contains(b.body, "原文供您留存：\n\nbad text") {
		t.Fatalf("log=%v title=%q body=%q", b.log, b.title, b.body)
	}
	// Restoring or removing one's own comment sends nothing.
	b.log = nil
	if err := f.RemoveComment(mod, 5, 2, CommentRemoval{Author: "bob", Content: "bad text", Removed: false}); err != nil {
		t.Fatal(err)
	}
	if err := f.RemoveComment(mod, 5, 2, CommentRemoval{Author: "mod", Content: "own", Reason: "typo", Removed: true}); err != nil {
		t.Fatal(err)
	}
	if len(b.log) != 0 {
		t.Fatalf("unexpected log=%v", b.log)
	}
}

func TestRemovalNeedsReason(t *testing.T) {
	b := &contBBS{bbs: &bbs{}}
	f, mod := &Flows{BBS: b}, Actor{Name: "mod"}
	for _, reason := range []string{"", " \n"} {
		_, post := f.RemovePost(mod, PostKey{ID: 5}, Removal{Reason: reason})
		_, _, posts := f.RemovePosts(mod, "Test", []PostKey{{ID: 5}}, reason)
		comment := f.RemoveComment(mod, 5, 2, CommentRemoval{Author: "bob", Reason: reason, Removed: true})
		for _, err := range []error{post, posts, comment} {
			var e *Error
			if !errors.As(err, &e) || e.Name != ErrInvalid.Name || e.Message != "reason is required" {
				t.Errorf("reason %q: %v", reason, err)
			}
		}
	}
	if b.calls != 0 {
		t.Error("removed without a reason")
	}
}
