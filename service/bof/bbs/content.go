// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package bbs

/*
#include <stdlib.h>
#include "shim.h"
*/
import "C"

import (
	"unsafe"

	"bof/service/bof/flow"
)

func (b BBS) CreatePost(a flow.Actor, n flow.NewPost) (file string, err error) {
	return b.textAs(a, onBoard(n.Board), func(c []*C.char, out *C.char, sz C.size_t) C.int {
		return C.shim_create_post(c[0], c[1], c[2], c[3], c[4], cbool(n.Markdown), out, sz)
	}, a.Name, a.From, n.Board, n.Title, n.Body)
}

func (b BBS) EditPost(a flow.Actor, id int32, title, body *string) error {
	opt := func(s *string) *C.char {
		if s == nil {
			return nil
		}
		return C.CString(*s)
	}
	t, text := opt(title), opt(body)
	defer C.free(unsafe.Pointer(t))
	defer C.free(unsafe.Pointer(text))
	return b.callAs(a, onPostID(id), func(c []*C.char) C.int { return C.shim_edit_post(c[0], c[1], C.int32_t(id), t, text) }, a.Name, a.From)
}

func (b BBS) LikePost(a flow.Actor, id int32, score int) error {
	return b.callAs(a, onPostID(id), func(c []*C.char) C.int { return C.shim_like_post(c[0], c[1], C.int32_t(id), C.int(score)) }, a.Name, a.From)
}

func (b BBS) CheckComment(a flow.Actor, id int32) error {
	return b.callAs(a, onPostID(id), func(c []*C.char) C.int { return C.shim_check_comment(c[0], C.int32_t(id)) }, a.Name)
}

func (b BBS) CreateComment(a flow.Actor, id int32, text string, vote int) (int, error) {
	var floor C.int
	err := b.callAs(a, onPostID(id), func(c []*C.char) C.int {
		return C.shim_create_comment(c[0], c[1], C.int32_t(id), c[2], C.int(vote), &floor)
	}, a.Name, a.From, text)
	return int(floor), err
}

func (b BBS) EditComment(a flow.Actor, id int32, floor int, content string) error {
	return b.callAs(a, onPostID(id), func(c []*C.char) C.int {
		return C.shim_edit_comment(c[0], c[1], C.int32_t(id), C.int(floor), c[2])
	}, a.Name, a.From, content)
}

func (b BBS) DeleteComment(a flow.Actor, id int32, floor int) error {
	return b.callAs(a, onPostID(id), func(c []*C.char) C.int {
		return C.shim_delete_comment(c[0], c[1], C.int32_t(id), C.int(floor))
	}, a.Name, a.From)
}

func (b BBS) RemoveComment(a flow.Actor, id int32, floor int, r flow.CommentRemoval) error {
	return b.callAs(a, onPostID(id), func(c []*C.char) C.int {
		return C.shim_remove_comment(c[0], c[1], C.int32_t(id), C.int(floor), C.int(r.Vote), c[2], c[3], cbool(r.Removed), c[4])
	}, a.Name, a.From, r.Author, r.Content, r.Reason)
}
