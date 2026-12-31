// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package rpc

import (
	"strconv"

	"bof/lib/svcmsg"
	"bof/service/bof/flow"
	"bof/service/bof/protocol"
)

func init() {
	// The floor of a comment: it is named by its post and that.
	floor := func(r *request) int { return int(r.ID("bbs_floor", 17)) }
	register(map[string]command{
		protocol.CmdCreatePost: func(f *flow.Flows, r *request) (m svcmsg.Msg, err error) {
			n := flow.NewPost{Board: r.Text("community_name"), Title: r.Text("name"), Body: r.Text("body"),
				Markdown: r.Bool("markdown")}
			if r.Err() != nil {
				return nil, r.Err()
			}
			id, file, err := f.CreatePost(r.Actor, n)
			if err != nil {
				return nil, err
			}
			m.AddInt("post_id", int64(id))
			m.Add("bbs_post_file", file)
			return m, nil
		},
		// By its author. Those not there stay as they are.
		protocol.CmdBBSEditOwnPost: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			id := int32(r.ID("post_id", 32))
			if r.Err() != nil {
				return nil, r.Err()
			}
			opt := func(key string) *string {
				v, ok := r.Get(key)
				if !ok {
					return nil
				}
				s := string(v)
				return &s
			}
			return nil, f.EditPost(r.Actor, id, opt("name"), opt("body"))
		},
		protocol.CmdCreatePostLike: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			id, score := int32(r.ID("post_id", 32)), int(r.Int("score"))
			if r.Err() != nil {
				return nil, r.Err()
			}
			return nil, f.LikePost(r.Actor, id, score)
		},
		// Whether user may comment on a post, and so vote for its comments.
		protocol.CmdBBSCheckComment: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			id := int32(r.ID("post_id", 32))
			if r.Err() != nil {
				return nil, r.Err()
			}
			_, err := f.BBS.CheckComment(r.Actor, id, 0)
			return nil, err
		},
		protocol.CmdCreateComment: func(f *flow.Flows, r *request) (m svcmsg.Msg, err error) {
			id, vote := int32(r.ID("post_id", 32)), int(r.Int("bbs_vote"))
			if r.Err() != nil {
				return nil, r.Err()
			}
			n, err := f.CreateComment(r.Actor, id, r.Text("content"), vote)
			if err != nil {
				return nil, err
			}
			m.AddInt("bbs_floor", int64(n))
			return m, nil
		},
		protocol.CmdEditComment: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			id, n := int32(r.ID("post_id", 32)), floor(r)
			if r.Err() != nil {
				return nil, r.Err()
			}
			return nil, f.EditComment(r.Actor, id, n, r.Text("content"))
		},
		protocol.CmdDeleteComment: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			id, n := int32(r.ID("post_id", 32)), floor(r)
			if r.Err() != nil {
				return nil, r.Err()
			}
			return nil, f.BBS.DeleteComment(r.Actor, id, n)
		},
		// person_name and content are of the comment, for the modlog.
		protocol.CmdRemoveComment: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			id, n := int32(r.ID("post_id", 32)), floor(r)
			c := flow.CommentRemoval{Vote: int(r.Int("bbs_vote")), Author: r.Text("person_name"),
				Content: r.Text("content"), Reason: r.Text("reason"), Removed: r.Bool("removed")}
			if r.Err() != nil {
				return nil, r.Err()
			}
			return nil, f.RemoveComment(r.Actor, id, n, c)
		},
		// A bbs_floor for each. removed: how many; notified: how many authors
		// got theirs back.
		protocol.CmdBBSRemoveComments: func(f *flow.Flows, r *request) (m svcmsg.Msg, err error) {
			id := postKey(r)
			var floors []int
			for _, v := range r.Texts("bbs_floor") {
				n, err := strconv.ParseInt(v, 10, 32)
				if err != nil || n <= 0 {
					r.Bad("bbs_floor")
				}
				floors = append(floors, int(n))
			}
			if r.Err() != nil {
				return nil, r.Err()
			}
			removed, notified, err := f.RemoveComments(r.Actor, id, floors, r.Text("reason"))
			m.AddInt("removed", int64(removed))
			m.AddInt("notified", int64(notified))
			return m, err
		},
	})
}
