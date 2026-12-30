// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package rpc

import (
	"bof/lib/svcmsg"
	"bof/service/bof/flow"
	"bof/service/bof/protocol"
)

// must is a Bool that has to be there.
func (r *request) must(key string) bool {
	if _, ok := r.Get(key); !ok {
		r.Bad(key)
	}
	return r.Bool(key)
}

func report(p flow.Report, err error) (m svcmsg.Msg, _ error) {
	if err != nil {
		return nil, err
	}
	m.AddInt("report_id", int64(p.ID))
	m.AddInt("type", int64(p.Type))
	m.AddInt("published_at", p.Published)
	m.AddInt("updated_at", p.Updated)
	m.AddInt("resolved", b2i(p.Resolved))
	m.AddInt("bbs_floor", int64(p.Floor))
	m.Add("creator_name", p.Creator)
	m.Add("resolver_name", p.Resolver)
	m.Add("community_name", p.Board)
	m.Add("bbs_post_file", p.File)
	m.Add("original_post_name", p.PostName)
	m.Add("original_comment_text", p.Comment)
	m.Add("reason", p.Reason)
	return m, nil
}

func init() {
	register(map[string]command{
		// Lemmy's CreatePostReport or, with a bbs_floor and the text of the
		// comment there, CreateCommentReport.
		protocol.CmdCreateReport: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			id, floor := int32(r.ID("post_id", 32)), int(r.Int("bbs_floor"))
			if r.Err() != nil {
				return nil, r.Err()
			}
			return report(f.BBS.CreateReport(r.Actor, id, floor, r.Text("bbs_comment_text"), r.Text("reason")))
		},
		// type: 1 of a post, 2 of a comment.
		protocol.CmdResolveReport: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			id, typ, resolved := int32(r.ID("report_id", 32)), int(r.Int("type")), r.must("resolved")
			if r.Err() != nil {
				return nil, r.Err()
			}
			return report(f.ResolveReport(r.Actor, r.Text("community_name"), typ, id, resolved))
		},
		protocol.CmdFeaturePost: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			id, on := int32(r.ID("post_id", 32)), r.must("featured")
			if r.Err() != nil {
				return nil, r.Err()
			}
			return nil, f.BBS.FeaturePost(r.Actor, id, on)
		},
		protocol.CmdLockPost: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			id, on := int32(r.ID("post_id", 32)), r.must("locked")
			if r.Err() != nil {
				return nil, r.Err()
			}
			return nil, f.BBS.LockPost(r.Actor, id, on)
		},
		protocol.CmdBBSHidePost: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			id, on := int32(r.ID("post_id", 32)), r.must("hidden")
			if r.Err() != nil {
				return nil, r.Err()
			}
			return nil, f.HidePost(r.Actor, id, on, r.Text("reason"))
		},
		// enable and disable, any number of each: marked, solved, suspicious.
		protocol.CmdBBSSetPostModes: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			id := int32(r.ID("post_id", 32))
			if r.Err() != nil {
				return nil, r.Err()
			}
			return nil, f.SetPostModes(r.Actor, id, r.Texts("enable"), r.Texts("disable"))
		},
	})
}
