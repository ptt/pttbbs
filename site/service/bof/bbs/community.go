// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package bbs

/*
#include <stdlib.h>
#include "shim.h"
*/
import "C"

import "bof/service/bof/flow"

// asked is a setting: -1 to leave it as it is.
func asked(v *bool) C.int {
	switch {
	case v == nil:
		return -1
	case *v:
		return 1
	}
	return 0
}

func limit(v *int) C.int {
	if v == nil {
		return -1
	}
	return C.int(*v)
}

func (b BBS) EditCommunity(a flow.Actor, board string, e flow.CommunityEdit) error {
	s := C.shim_settings_t{
		hidden:                 asked(e.Hidden),
		nsfw:                   asked(e.NSFW),
		bmcount:                asked(e.Bmcount),
		comments:               asked(e.Comments),
		comment_edit:           asked(e.CommentEdit),
		rating:                 asked(e.Rating),
		downvote:               asked(e.Downvote),
		bnote:                  asked(e.Bnote),
		petition_limit_logins:  limit(e.PetitionLimitLogins),
		petition_limit_badpost: limit(e.PetitionLimitBadpost),
	}
	ss := []string{a.Name, a.From, board}
	if e.Title != nil {
		ss = append(ss, *e.Title)
	}
	return b.callAs(a, onBoard(board), func(c []*C.char) C.int {
		return C.shim_edit_community(c[0], c[1], c[2], append(c, nil)[3], &s)
	}, ss...)
}

func (b BBS) CreateCommunity(a flow.Actor, n flow.NewCommunity) error {
	var of about
	if n.GroupID > 1 {
		of.boardID = n.GroupID
	}
	return b.callAs(a, of, func(c []*C.char) C.int {
		return C.shim_create_community(c[0], c[1], c[2], c[3], C.int(n.GroupID), asked(&n.NSFW), asked(&n.Hidden))
	}, a.Name, a.From, n.Name, n.Title)
}

func (b BBS) SetCommunityFile(a flow.Actor, board, field, text string) error {
	return b.callAs(a, onBoard(board), func(c []*C.char) C.int {
		return C.shim_set_community_file(c[0], c[1], c[2], c[3], c[4])
	}, a.Name, a.From, board, field, text)
}

func (b BBS) SetPostTypes(a flow.Actor, board string, types []flow.PostType) error {
	ss := []string{a.Name, a.From, board}
	for _, t := range types {
		ss = append(ss, t.Name, t.Sample)
	}
	ss = append(ss, "") // never empty after the first three
	return b.callAs(a, onBoard(board), func(c []*C.char) C.int {
		return C.shim_set_post_types(c[0], c[1], c[2], &c[3], C.int(len(types)))
	}, ss...)
}

func (b BBS) SetCommunityUsers(a flow.Actor, board, field string, users []flow.CommunityUser) error {
	ss := []string{a.Name, a.From, board, field}
	for _, u := range users {
		ss = append(ss, u.Name, u.Note)
	}
	ss = append(ss, "")
	return b.callAs(a, onBoard(board), func(c []*C.char) C.int {
		return C.shim_set_community_users(c[0], c[1], c[2], c[3], &c[4], C.int(len(users)))
	}, ss...)
}
