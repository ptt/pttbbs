// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package bbs

/*
#include <stdlib.h>
#include "shim.h"
*/
import "C"

import (
	"bof-site/policy"
	"bof-site/siteconst"
	"bof/service/bof/flow"
	"bof/siteapi"
)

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

// editedSettingKeys returns the setting keys actually requested by e.
func editedSettingKeys(e flow.CommunityEdit) []string {
	var keys []string
	if e.Title != nil {
		keys = append(keys, "title")
	}
	for _, f := range []struct {
		key string
		v   *bool
	}{
		{"hidden", e.Hidden},
		{"nsfw", e.NSFW},
		{"bbs_bmcount", e.Bmcount},
		{"bbs_comments_enabled", e.Comments},
		{"bbs_comment_edit_enabled", e.CommentEdit},
		{"bbs_rating_enabled", e.Rating},
		{"bbs_downvote_enabled", e.Downvote},
		{"bbs_bnote", e.Bnote},
		{"bbs_restricted_post", e.RestrictedPost},
		{"bbs_no_reply", e.NoReply},
		{"bbs_no_self_del", e.NoSelfDel},
		{"bbs_cooldown", e.Cooldown},
		{"bbs_comment_show_ip", e.CommentShowIP},
		{"bbs_aligned_comment", e.AlignedComment},
		{"bbs_cplog", e.Cplog},
		{"bbs_bm_mask_content", e.BmMaskContent},
	} {
		if f.v != nil {
			keys = append(keys, f.key)
		}
	}
	if e.FastCommentPause != nil {
		keys = append(keys, "bbs_fast_comment_pause")
	}
	if e.PetitionLimitLogins != nil {
		keys = append(keys, "bbs_petition_limit_logins")
	}
	if e.PetitionLimitBadpost != nil {
		keys = append(keys, "bbs_petition_limit_badpost")
	}
	return keys
}

func (b BBS) EditCommunity(a flow.Actor, board string, e flow.CommunityEdit) error {
	if b.Rules != nil {
		p, err := b.Rules.PolicyPerson(a.Name)
		if err != nil {
			return err
		}
		pb, ok := b.Rules.PolicyBoardByName(board)
		if !ok {
			return &flow.Error{Name: string(policy.ErrNoCommunity)}
		}
		if v := policy.Ask(b.Rules, &p, siteapi.CanSeeCommunity, policy.Target{Board: &pb}); v.Err == policy.ErrNoCommunity {
			return &flow.Error{Name: string(v.Err)}
		}
		keys := editedSettingKeys(e)
		if len(keys) == 0 {
			if v := policy.Ask(b.Rules, &p, siteapi.CanModerateCommunity, policy.Target{Board: &pb}); !v.OK() {
				return &flow.Error{Name: string(v.Err)}
			}
		} else if bad, v := policy.CheckCommunitySettings(b.Rules, &p, &pb, keys); !v.OK() {
			return &flow.Error{Name: string(v.Err), Message: bad}
		}
		if e.Cooldown != nil && (*e.Cooldown != (pb.Attr&siteconst.BRD_COOLDOWN != 0)) {
			if e.CooldownReason == nil || *e.CooldownReason == "" {
				return &flow.Error{Name: flow.ErrInvalid.Name, Message: "bbs_cooldown_reason"}
			}
		}
	}

	s := C.shim_settings_t{
		hidden:                 asked(e.Hidden),
		nsfw:                   asked(e.NSFW),
		bmcount:                asked(e.Bmcount),
		comments:               asked(e.Comments),
		comment_edit:           asked(e.CommentEdit),
		rating:                 asked(e.Rating),
		downvote:               asked(e.Downvote),
		bnote:                  asked(e.Bnote),
		restricted_post:        asked(e.RestrictedPost),
		no_reply:               asked(e.NoReply),
		no_self_del:            asked(e.NoSelfDel),
		cooldown:               asked(e.Cooldown),
		comment_show_ip:        asked(e.CommentShowIP),
		aligned_comment:        asked(e.AlignedComment),
		cplog:                  asked(e.Cplog),
		bm_mask_content:        asked(e.BmMaskContent),
		fast_comment_pause:     limit(e.FastCommentPause),
		petition_limit_logins:  limit(e.PetitionLimitLogins),
		petition_limit_badpost: limit(e.PetitionLimitBadpost),
	}
	ss := []string{a.Name, a.From, board}
	titleIdx, reasonIdx := -1, -1
	if e.Title != nil {
		titleIdx = len(ss)
		ss = append(ss, *e.Title)
	}
	if e.CooldownReason != nil {
		reasonIdx = len(ss)
		ss = append(ss, *e.CooldownReason)
	}
	return b.callAs(a, onBoard(board), func(c []*C.char) C.int {
		var title, reason *C.char
		if titleIdx >= 0 {
			title = c[titleIdx]
		}
		if reasonIdx >= 0 {
			reason = c[reasonIdx]
		}
		return C.shim_edit_community(c[0], c[1], c[2], title, reason, &s)
	}, ss...)
}

func (b BBS) CreateCommunity(a flow.Actor, n flow.NewCommunity) error {
	var of about
	if n.GroupID > 1 {
		of.boardID = n.GroupID
	}
	return b.callAs(a, of, func(c []*C.char) C.int {
		return C.shim_create_community(c[0], c[1], c[2], c[3], c[4], C.int(n.GroupID), asked(&n.NSFW), asked(&n.Hidden), asked(&n.IsGroup))
	}, a.Name, a.From, n.Name, n.Title, n.Class)
}

func (b BBS) RenameCommunity(a flow.Actor, board, newName string) error {
	return b.callAs(a, onBoard(board), func(c []*C.char) C.int {
		return C.shim_rename_community(c[0], c[1], c[2], c[3])
	}, a.Name, a.From, board, newName)
}

func (b BBS) MoveCommunity(a flow.Actor, board string, groupID int, class, title *string) error {
	if groupID > 0 {
		if err := b.mayMove(a, board, groupID); err != nil {
			return err
		}
	}
	// What is nil stays as it is.
	ss, at := []string{a.Name, a.From, board}, map[*string]int{}
	for _, v := range []*string{class, title} {
		if v != nil {
			at[v] = len(ss)
			ss = append(ss, *v)
		}
	}
	return b.callAs(a, onBoard(board), func(c []*C.char) C.int {
		given := func(v *string) *C.char {
			if i := at[v]; i > 0 {
				return c[i]
			}
			return nil
		}
		return C.shim_move_community(c[0], c[1], c[2], C.int(groupID), given(class), given(title))
	}, ss...)
}

func (b BBS) CreateCommunityLink(a flow.Actor, board string, groupID int) error {
	return b.callAs(a, about{boardID: groupID}, func(c []*C.char) C.int {
		return C.shim_create_community_link(c[0], c[1], c[2], C.int(groupID))
	}, a.Name, a.From, board)
}

func (b BBS) RemoveCommunityLinks(a flow.Actor, board string) (int, error) {
	var n C.int
	err := b.callAs(a, onBoard(board), func(c []*C.char) C.int {
		return C.shim_remove_community_links(c[0], c[1], c[2], &n)
	}, a.Name, a.From, board)
	return int(n), err
}

func (b BBS) RebuildCommunity(a flow.Actor, board string) (bool, error) {
	var bg C.int
	err := b.callAs(a, onBoard(board), func(c []*C.char) C.int {
		return C.shim_rebuild_community(c[0], c[1], c[2], &bg)
	}, a.Name, a.From, board)
	return bg != 0, err
}

func (b BBS) MergeCommunities(a flow.Actor, from, to string) (int, int, error) {
	var moved, coll C.int
	err := b.callAs(a, onBoard(to), func(c []*C.char) C.int {
		return C.shim_merge_communities(c[0], c[1], c[2], c[3], &moved, &coll)
	}, a.Name, a.From, to, from)
	return int(moved), int(coll), err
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
