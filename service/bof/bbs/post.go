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

func key(p flow.PostKey) (k C.shim_key_t) {
	k.id = C.int32_t(p.ID)
	setText(k.board[:], p.Board)
	setText(k.file[:], p.File)
	return k
}

// setText copies s, as much as fits, into to, which is all zeros.
func setText(to []C.char, s string) {
	for i := 0; i < len(s) && i < len(to)-1; i++ {
		to[i] = C.char(s[i])
	}
}

func post(id flow.PostKey, p *C.shim_post_t) flow.Post {
	return flow.Post{
		PostKey:      id,
		OnBoard:      C.GoString(&p.board[0]),
		Title:        C.GoString(&p.title[0]),
		Date:         C.GoString(&p.date[0]),
		Owner:        C.GoString(&p.owner[0]),
		Author:       C.GoString(&p.author[0]),
		Own:          p.own != 0,
		CanModerate:  p.can_moderate != 0,
		MayPost:      check(p.may_post),
		MayDelete:    check(p.may_delete),
		Pinned:       p.pinned != 0,
		Marked:       p.marked != 0,
		Hidden:       p.hidden != 0,
		Petition:     p.petition != 0,
		Anonymous:    p.anonymous != 0,
		RunsBoards:   p.runs_boards != 0,
		BadPosts:     p.bad_posts != 0,
		NoSelfDelete: p.no_self_delete != 0,
		ReadOnly:     p.read_only != 0,
		Earned:       int(p.earned),
	}
}

func (b BBS) Post(a flow.Actor, id flow.PostKey) (flow.Post, error) {
	k := key(id)
	var p C.shim_post_t
	err := b.callAs(a, onPost(&k), func(c []*C.char) C.int { return C.shim_post(c[0], &k, &p) }, a.Name)
	if err != nil {
		return flow.Post{}, err
	}
	return post(id, &p), nil
}

func (b BBS) AllowedTitle(a flow.Actor, board, title string) (string, error) {
	return b.textAs(a, onBoard(board), func(c []*C.char, out *C.char, sz C.size_t) C.int {
		return C.shim_allowed_title(c[0], c[1], c[2], out, sz)
	}, a.Name, board, title)
}

func (b BBS) PostFile(a flow.Actor, id flow.PostKey) ([]byte, error) {
	k := key(id)
	var out *C.char
	var n C.size_t
	err := b.callAs(a, onPost(&k), func(c []*C.char) C.int { return C.shim_post_file(c[0], &k, &out, &n) }, a.Name)
	defer C.free(unsafe.Pointer(out))
	if err != nil {
		return nil, err
	}
	return C.GoBytes(unsafe.Pointer(out), C.int(n)), nil
}

func (b BBS) SetPostTitle(a flow.Actor, id flow.PostKey, title string, byMod bool, reason string) error {
	k := key(id)
	return b.callAs(a, onPost(&k), func(c []*C.char) C.int {
		return C.shim_set_post_title(c[0], c[1], &k, c[2], cbool(byMod), c[3])
	}, a.Name, a.From, title, reason)
}

func gone(g *C.shim_gone_t, err error) (flow.Gone, error) {
	return flow.Gone{Archived: C.GoString(&g.archived[0]), ContentResult: int(g.content_result)}, err
}

func (b BBS) DeletePost(a flow.Actor, id flow.PostKey) (flow.Gone, error) {
	k := key(id)
	var g C.shim_gone_t
	return gone(&g, b.callAs(a, onPost(&k), func(c []*C.char) C.int {
		return C.shim_delete_post(c[0], c[1], &k, &g)
	}, a.Name, a.From))
}

func (b BBS) RemovePost(a flow.Actor, id flow.PostKey, r flow.Removal) (flow.Gone, error) {
	k := key(id)
	var g C.shim_gone_t
	return gone(&g, b.callAs(a, onPost(&k), func(c []*C.char) C.int {
		return C.shim_remove_post(c[0], c[1], &k, cbool(r.KeepRecord), cbool(r.BadPost), c[2], c[3], &g)
	}, a.Name, a.From, r.Title, r.Reason))
}

func (BBS) PostKeyOf(id int32) (flow.PostKey, error) {
	var k C.shim_key_t
	err := call(func([]*C.char) C.int { return C.shim_post_key(C.int32_t(id), &k) })
	return flow.PostKey{Board: C.GoString(&k.board[0]), File: C.GoString(&k.file[0])}, err
}

func (b BBS) RemovePosts(a flow.Actor, board string, files []string, reason, posts string) (int, error) {
	var n C.int
	ss := append([]string{a.Name, a.From, board, reason, posts}, files...)
	ss = append(ss, "") // never empty after the first five
	err := b.callAs(a, onBoard(board), func(c []*C.char) C.int {
		return C.shim_remove_posts(c[0], c[1], c[2], &c[5], C.int(len(files)), c[3], c[4], &n)
	}, ss...)
	return int(n), err
}

func (b BBS) RestorePost(a flow.Actor, id int32, reason string) (flow.Post, error) {
	var p C.shim_post_t
	err := b.callAs(a, onPostID(id), func(c []*C.char) C.int {
		return C.shim_restore_post(c[0], c[1], C.int32_t(id), c[2], &p)
	}, a.Name, a.From, reason)
	return post(flow.PostKey{ID: id}, &p), err
}

func (b BBS) UnpayPost(a flow.Actor, id int32) error {
	return b.callAs(a, onPostID(id), func(c []*C.char) C.int { return C.shim_unpay_post(c[0], c[1], C.int32_t(id)) }, a.Name, a.From)
}

func (BBS) Pay(person string, money, posts int, clamp bool, reason string) error {
	return call(func(c []*C.char) C.int {
		return C.shim_pay(c[0], C.int64_t(money), C.int(posts), cbool(clamp), c[1])
	}, person, reason)
}

func (BBS) MailFile(person, title, body string, file []byte) error {
	var p *C.char
	if len(file) > 0 {
		b := C.CBytes(file)
		defer C.free(b)
		p = (*C.char)(b)
	}
	return call(func(c []*C.char) C.int {
		return C.shim_mail_file(c[0], c[1], c[2], p, C.size_t(len(file)))
	}, person, title, body)
}
