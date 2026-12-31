// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

type contBBS struct {
	*bbs
	idErr     error
	calls     int
	postTitle string
	created   NewPost
	edited    *string
	notMod    bool
}

func (b *contBBS) CreatePost(_ Actor, n NewPost) (string, error) {
	b.calls++
	b.created = n
	return "M.1.A.000", nil
}
func (b *contBBS) EditPost(_ Actor, _ int32, title, _ *string) error {
	b.calls++
	b.edited = title
	return nil
}
func (b *contBBS) PostID(string, string) (int32, error) { return 9, b.idErr }
func (b *contBBS) LikePost(Actor, int32, int) error     { b.calls++; return nil }
func (b *contBBS) CreateComment(Actor, int32, string, int) (int, error) {
	b.calls++
	return 3, nil
}
func (b *contBBS) Post(Actor, PostKey) (Post, error) {
	title := b.postTitle
	if title == "" {
		title = "Hello"
	}
	return Post{OnBoard: "Test", Title: title, CanModerate: !b.notMod}, nil
}
func (b *contBBS) RemoveComment(Actor, int32, int, CommentRemoval) error {
	b.calls++
	return nil
}

func (b *contBBS) Comments(_ Actor, _ PostKey, floors []int) (out []Comment, _ error) {
	for _, n := range floors {
		out = append(out, Comment{Floor: n, Author: []string{"bob", "amy", "mod"}[n%3], Content: fmt.Sprint("text", n)})
	}
	return out, nil
}
func (b *contBBS) RemoveComments(_ Actor, _ PostKey, cs []Comment, _ string) (int, error) {
	b.calls++
	return len(cs), nil
}

func TestContent(t *testing.T) {
	b := &contBBS{bbs: &bbs{}}
	f, a := &Flows{BBS: b}, Actor{Name: "a"}
	if id, file, err := f.CreatePost(a, NewPost{Board: "Test", Title: "Hello"}); id != 9 || file == "" || err != nil {
		t.Error(id, file, err)
	}
	// It is posted, whatever is known of it.
	b.idErr = errors.New("unknown")
	if id, file, err := f.CreatePost(a, NewPost{Board: "Test", Title: "Hello"}); id != 0 && id != 9 || file == "" || err != nil {
		t.Error(id, file, err)
	}
	b.calls = 0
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

func TestPostTitleLimits(t *testing.T) {
	b := &contBBS{bbs: &bbs{}}
	f, a := &Flows{BBS: b}, Actor{Name: "a"}
	new59 := strings.Repeat("中", 29) + "a" // 59 cols
	new60 := strings.Repeat("中", 30)       // 60 cols
	re63 := "Re: " + new59                 // 63 cols
	re64 := "Re: " + new60                 // 64 cols
	fw63 := "fw: " + new59                 // 63 cols

	if _, _, err := f.CreatePost(a, NewPost{Board: "Test", Title: "  \n"}); err == nil || AsError(err).Message != "name is required" {
		t.Errorf("empty: %v", err)
	}
	if _, _, err := f.CreatePost(a, NewPost{Board: "Test", Title: new60}); err == nil || AsError(err).Message != "name: 60 columns, at most 59" {
		t.Errorf("new 60: %v", err)
	}
	if _, _, err := f.CreatePost(a, NewPost{Board: "Test", Title: re64}); err == nil || AsError(err).Message != "name: 64 columns, at most 63" {
		t.Errorf("re 64: %v", err)
	}
	if b.calls != 0 {
		t.Fatalf("rejected posts reached BBS: %d", b.calls)
	}
	for _, ok := range []string{new59, re63, fw63} {
		if _, _, err := f.CreatePost(a, NewPost{Board: "Test", Title: " " + ok + "\t"}); err != nil || b.created.Title != ok {
			t.Errorf("%q: err=%v created=%q", ok, err, b.created.Title)
		}
	}

	// EditPost caps changed titles at 63, while letting an existing 64-col title stay.
	b.postTitle = re64
	if err := f.EditPost(a, 1, &re64, nil); err != nil {
		t.Errorf("unchanged 64: %v", err)
	}
	changed64 := "Re: " + strings.Repeat("字", 30)
	if err := f.EditPost(a, 1, &changed64, nil); err == nil || AsError(err).Message != "name: 64 columns, at most 63" {
		t.Errorf("changed 64: %v", err)
	}
	if err := f.EditPost(a, 1, &re63, nil); err != nil || b.edited == nil || *b.edited != re63 {
		t.Errorf("edit 63: err=%v edited=%v", err, b.edited)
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

func TestRemoveComments(t *testing.T) {
	b := &contBBS{bbs: &bbs{}}
	f, mod := &Flows{BBS: b}, Actor{Name: "mod"}
	// One mail for each author, none to the moderator.
	removed, mailed, err := f.RemoveComments(mod, PostKey{ID: 5}, []int{4, 1, 3, 2, 1}, "spam")
	if err != nil || removed != 4 || mailed != 2 || b.calls != 1 {
		t.Fatalf("removed=%d mailed=%d calls=%d err=%v", removed, mailed, b.calls, err)
	}
	if _, mailed, err = f.RemoveComments(mod, PostKey{ID: 5}, []int{4, 1}, "spam"); err != nil || mailed != 1 || !strings.Contains(b.body, "\n\ntext1\n\ntext4\n") {
		t.Errorf("mailed=%d body=%q err=%v", mailed, b.body, err)
	}
	// Many are not mailed.
	b.log = nil
	var many []int
	for i := 1; i <= maxMailedComments+1; i++ {
		many = append(many, i)
	}
	if removed, mailed, err = f.RemoveComments(mod, PostKey{ID: 5}, many, "spam"); err != nil || removed != len(many) || mailed != 0 || len(b.log) != 0 {
		t.Errorf("many: removed=%d mailed=%d log=%v err=%v", removed, mailed, b.log, err)
	}
	b.calls, b.notMod = 0, true
	if _, _, err = f.RemoveComments(mod, PostKey{ID: 5}, []int{1}, "spam"); err == nil || b.calls != 0 {
		t.Errorf("not a moderator: calls=%d err=%v", b.calls, err)
	}
	if _, _, err = f.RemoveComments(mod, PostKey{ID: 5}, []int{1}, " "); err == nil {
		t.Error("without a reason")
	}
}
