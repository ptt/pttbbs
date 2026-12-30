// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package rpc

import (
	"bof/lib/svcmsg"
	"bof/service/bof/flow"
	"bof/service/bof/protocol"
)

func (r *request) optBool(key string) *bool {
	if _, ok := r.Get(key); !ok {
		return nil
	}
	v := r.Bool(key)
	return &v
}

func (r *request) optText(key string) *string {
	if _, ok := r.Get(key); !ok {
		return nil
	}
	v := r.Text(key)
	return &v
}

func (r *request) optInt(key string) *int {
	if _, ok := r.Get(key); !ok {
		return nil
	}
	v := int(r.Int(key))
	return &v
}

// pairs gives the fields a and b, which come as many times each.
func (r *request) pairs(a, b string) (as, bs []string) {
	if as, bs = r.Texts(a), r.Texts(b); len(as) != len(bs) {
		r.Bad(b)
	}
	return as, bs
}

func init() {
	register(map[string]command{
		// Lemmy's EditCommunity; what is not given stays as it is.
		protocol.CmdEditCommunity: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			e := flow.CommunityEdit{
				Hidden:               r.optBool("hidden"),
				NSFW:                 r.optBool("nsfw"),
				Bmcount:              r.optBool("bbs_bmcount"),
				Comments:             r.optBool("bbs_comments_enabled"),
				CommentEdit:          r.optBool("bbs_comment_edit_enabled"),
				Rating:               r.optBool("bbs_rating_enabled"),
				Downvote:             r.optBool("bbs_downvote_enabled"),
				Bnote:                r.optBool("bbs_bnote"),
				RestrictedPost:       r.optBool("bbs_restricted_post"),
				NoReply:              r.optBool("bbs_no_reply"),
				NoSelfDel:            r.optBool("bbs_no_self_del"),
				Cooldown:             r.optBool("bbs_cooldown"),
				FastCommentPause:     r.optInt("bbs_fast_comment_pause"),
				CommentShowIP:        r.optBool("bbs_comment_show_ip"),
				AlignedComment:       r.optBool("bbs_aligned_comment"),
				Cplog:                r.optBool("bbs_cplog"),
				BmMaskContent:        r.optBool("bbs_bm_mask_content"),
				PetitionLimitLogins:  r.optInt("bbs_petition_limit_logins"),
				PetitionLimitBadpost: r.optInt("bbs_petition_limit_badpost"),
			}
			if _, ok := r.Get("title"); ok {
				t := r.Text("title")
				e.Title = &t
			}
			if _, ok := r.Get("bbs_cooldown_reason"); ok {
				rs := r.Text("bbs_cooldown_reason")
				e.CooldownReason = &rs
			}
			if r.Err() != nil {
				return nil, r.Err()
			}
			return nil, f.EditCommunity(r.Actor, r.Text("community_name"), e)
		},
		protocol.CmdCreateCommunity: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			n := flow.NewCommunity{Name: r.Text("name"), Title: r.Text("title"),
				Class:   r.Text("bbs_class"),
				GroupID: int(r.Int("bbs_group_id")), NSFW: r.Bool("nsfw"), Hidden: r.Bool("hidden"),
				IsGroup: r.Bool("is_group")}
			if r.Err() != nil {
				return nil, r.Err()
			}
			return nil, f.CreateCommunity(r.Actor, n)
		},
		protocol.CmdBBSRenameCommunity: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			return nil, f.RenameCommunity(r.Actor, r.Text("community_name"), r.Text("new_name"))
		},
		protocol.CmdBBSMoveCommunity: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			gid := int(r.Int("bbs_group_id"))
			if r.Err() != nil {
				return nil, r.Err()
			}
			return nil, f.MoveCommunity(r.Actor, r.Text("community_name"), gid, r.optText("bbs_class"), r.optText("title"))
		},
		protocol.CmdBBSCreateCommunityLink: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			gid := int(r.Int("bbs_group_id"))
			if r.Err() != nil {
				return nil, r.Err()
			}
			return nil, f.CreateCommunityLink(r.Actor, r.Text("community_name"), gid)
		},
		protocol.CmdBBSRemoveCommunityLinks: func(f *flow.Flows, r *request) (m svcmsg.Msg, err error) {
			n, err := f.RemoveCommunityLinks(r.Actor, r.Text("community_name"))
			if err != nil {
				return nil, err
			}
			m.AddInt("count", int64(n))
			return m, nil
		},
		protocol.CmdBBSRebuildCommunity: func(f *flow.Flows, r *request) (m svcmsg.Msg, err error) {
			bg, err := f.RebuildCommunity(r.Actor, r.Text("community_name"))
			if err != nil {
				return nil, err
			}
			m.AddInt("in_background", b2i(bg))
			return m, nil
		},
		protocol.CmdBBSMergeCommunities: func(f *flow.Flows, r *request) (m svcmsg.Msg, err error) {
			moved, coll, err := f.MergeCommunities(r.Actor, r.Text("community_name"), r.Text("to_community_name"))
			if err != nil {
				return nil, err
			}
			m.AddInt("moved", int64(moved))
			m.AddInt("collisions", int64(coll))
			return m, nil
		},
		// field: a siteapi.Field. No text removes it.
		protocol.CmdBBSSetCommunityField: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			return nil, f.SetCommunityFile(r.Actor, r.Text("community_name"), r.Text("field"), r.Text("text"))
		},
		// A name and a sample (or "") for each type; none: the default ones.
		protocol.CmdBBSSetPostTags: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			names, samples := r.pairs("name", "sample")
			if r.Err() != nil {
				return nil, r.Err()
			}
			types := make([]flow.PostType, len(names))
			for i := range names {
				types[i] = flow.PostType{Name: names[i], Sample: samples[i]}
			}
			return nil, f.SetPostTypes(r.Actor, r.Text("community_name"), types)
		},
		// A person_name and a note (or "") for each, in place of the list.
		protocol.CmdBBSSetCommunityUsers: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			names, notes := r.pairs("person_name", "note")
			if r.Err() != nil {
				return nil, r.Err()
			}
			users := make([]flow.CommunityUser, len(names))
			for i := range names {
				users[i] = flow.CommunityUser{Name: names[i], Note: notes[i]}
			}
			return nil, f.SetCommunityUsers(r.Actor, r.Text("community_name"), r.Text("field"), users)
		},
	})
}
