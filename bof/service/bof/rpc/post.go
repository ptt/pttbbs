// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package rpc

import (
	"strconv"

	"bof/lib/svcmsg"
	"bof/service/bof/flow"
	"bof/service/bof/protocol"
)

// deleted tells what came of a post: where its content is, the money that its
// author gave back, and whether the author got it by mail.
func deleted(d flow.Deleted) (m svcmsg.Msg) {
	m.Add("bbs_archived_path", d.Archived)
	m.AddInt("bbs_content_result", int64(d.ContentResult))
	m.AddInt("bbs_fee", int64(d.Fee))
	m.AddInt("notified", b2i(d.Mailed))
	return m
}

// postKey reads post_id, or community_name and bbs_post_file.
func postKey(r *request) (k flow.PostKey) {
	if _, ok := r.Get("post_id"); ok {
		k.ID = int32(r.ID("post_id", 32))
		return k
	}
	k.Board, k.File = r.Text("community_name"), r.Text("bbs_post_file")
	if k.Board == "" || k.File == "" {
		r.Bad("post_id")
	}
	return k
}

func init() {
	register(map[string]command{
		// The title only.
		protocol.CmdEditPost: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			id := postKey(r)
			if r.Err() != nil {
				return nil, r.Err()
			}
			return nil, f.EditPostTitle(r.Actor, id, r.Text("name"), r.Text("reason"))
		},
		protocol.CmdDeletePost: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			id := postKey(r)
			if r.Err() != nil {
				return nil, r.Err()
			}
			d, err := f.DeletePost(r.Actor, id)
			return deleted(d), err
		},
		// A post_id for each, or a bbs_post_file. removed: how many; those
		// pinned or marked are left out. notified: how many got theirs back.
		protocol.CmdBBSRemovePosts: func(f *flow.Flows, r *request) (m svcmsg.Msg, err error) {
			board := r.Text("community_name")
			var ids []flow.PostKey
			for _, v := range r.Texts("post_id") {
				n, err := strconv.ParseInt(v, 10, 32)
				if err != nil || n <= 0 {
					r.Bad("post_id")
				}
				ids = append(ids, flow.PostKey{ID: int32(n)})
			}
			for _, v := range r.Texts("bbs_post_file") {
				ids = append(ids, flow.PostKey{Board: board, File: v})
			}
			if r.Err() != nil {
				return nil, r.Err()
			}
			removed, notified, err := f.RemovePosts(r.Actor, board, ids, r.Text("reason"))
			m.AddInt("removed", int64(removed))
			m.AddInt("notified", int64(notified))
			return m, err
		},
		protocol.CmdRemovePost: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			id := postKey(r)
			// As Lemmy's RemovePost: 0 puts it back.
			if _, ok := r.Get("removed"); ok && !r.Bool("removed") && r.Err() == nil {
				if id.ID == 0 {
					return nil, &flow.Error{Name: flow.ErrInvalid.Name, Message: "post_id"}
				}
				notified, err := f.RestorePost(r.Actor, id.ID, r.Text("reason"))
				var m svcmsg.Msg
				m.AddInt("notified", b2i(notified))
				return m, err
			}
			v := flow.Removal{
				Reason: r.Text("reason"), Title: r.Text("bbs_title"),
				KeepRecord: r.Bool("bbs_keep_record"), BadPost: r.Bool("bbs_bad_post"),
			}
			if r.Err() != nil {
				return nil, r.Err()
			}
			d, err := f.RemovePost(r.Actor, id, v)
			return deleted(d), err
		},
	})
}
