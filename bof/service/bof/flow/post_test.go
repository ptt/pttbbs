// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import "testing"

type titlePostBBS struct {
	BBS
	post  Post
	title string
}

func (b *titlePostBBS) Post(Actor, PostKey) (Post, error) { return b.post, nil }
func (b *titlePostBBS) AllowedTitle(_ Actor, _, title string) (string, error) {
	return title, nil
}
func (b *titlePostBBS) SetPostTitle(_ Actor, _ PostKey, title string, _ bool, _ string) error {
	b.title = title
	return nil
}

func TestEditPostTitleSpaces(t *testing.T) {
	b := &titlePostBBS{post: Post{Own: true, Title: "old"}}
	f := &Flows{BBS: b}
	in := " \u3000a  b\u3000\u3000c\td\u3000 "
	want := "a  b\u3000\u3000c d"
	if err := f.EditPostTitle(Actor{Name: "abc"}, PostKey{ID: 1}, in, ""); err != nil {
		t.Fatal(err)
	}
	if b.title != want {
		t.Errorf("got %q, want %q", b.title, want)
	}
}
