// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package rpc

import (
	"bof/server/flow"
	"pttbbs/svcmsg"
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
		r.bad("post_id")
	}
	return k
}

func init() {
	register(map[string]command{
		// The title only. bbs_max_pay: the most that a post with this title
		// earns, for sites with such rules.
		"EDIT_POST": func(f *flow.Flows, r *request) (m svcmsg.Msg, err error) {
			id := postKey(r)
			var maxPay *int
			if _, ok := r.Get("bbs_max_pay"); ok {
				n := int(r.Int("bbs_max_pay"))
				maxPay = &n
			}
			if r.err != nil {
				return nil, r.err
			}
			fee, err := f.EditPostTitle(r.Actor, id, r.Text("name"), maxPay, r.Text("reason"))
			m.AddInt("bbs_fee", int64(fee))
			return m, err
		},
		"DELETE_POST": func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			id := postKey(r)
			if r.err != nil {
				return nil, r.err
			}
			d, err := f.DeletePost(r.Actor, id)
			return deleted(d), err
		},
		"REMOVE_POST": func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			id := postKey(r)
			// As Lemmy's RemovePost: 0 puts it back.
			if _, ok := r.Get("removed"); ok && !r.Bool("removed") && r.err == nil {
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
			if r.err != nil {
				return nil, r.err
			}
			d, err := f.RemovePost(r.Actor, id, v)
			return deleted(d), err
		},
	})
}
