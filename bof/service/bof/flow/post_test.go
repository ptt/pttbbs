// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import (
	"strings"
	"testing"
)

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

func TestEditPostTitleLimit(t *testing.T) {
	b := &titlePostBBS{post: Post{Own: true, Title: "old"}}
	f := &Flows{BBS: b}
	fit := strings.Repeat("中", 31) + "a" // 63 cols
	over := strings.Repeat("中", 32)      // 64 cols
	if err := f.EditPostTitle(Actor{Name: "abc"}, PostKey{ID: 1}, over, ""); err == nil || AsError(err).Message != "name: 64 columns, at most 63" {
		t.Errorf("64 cols: %v", err)
	}
	if err := f.EditPostTitle(Actor{Name: "abc"}, PostKey{ID: 1}, fit, ""); err != nil || b.title != fit {
		t.Errorf("63 cols: err=%v title=%q", err, b.title)
	}
}
