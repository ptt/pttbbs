// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package rpc

import (
	"math"

	"bof/lib/svcmsg"
	"bof/service/bof/flow"
	"bof/service/bof/protocol"
)

func init() {
	register(map[string]command{
		// The permissions (bits of the site) to set and clear, for a reason. The reply
		// has the person_id and what the permissions (bbs_perms) are then.
		protocol.CmdBBSSetPerms: func(f *flow.Flows, r *request) (m svcmsg.Msg, err error) {
			set, clear := r.Int("set"), r.Int("clear")
			if set < 0 || set > math.MaxUint32 {
				r.Bad("set")
			}
			if clear < 0 || clear > math.MaxUint32 {
				r.Bad("clear")
			}
			if r.Err() != nil {
				return nil, r.Err()
			}
			id, after, err := f.SetPerms(r.Actor, r.Text("person_name"), uint32(set), uint32(clear), r.Text("reason"))
			if err != nil {
				return nil, err
			}
			m.AddInt("person_id", int64(id))
			m.AddInt("bbs_perms", int64(after))
			return m, nil
		},
		protocol.CmdPurgePerson: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			return nil, f.PurgePerson(r.Actor, r.Text("person_name"), r.Text("reason"))
		},
		protocol.CmdRemovePerson: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			return nil, f.RemovePerson(r.Actor, r.Text("person_name"), r.Text("reason"))
		},
		protocol.CmdRestorePerson: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			return nil, f.RestorePerson(r.Actor, r.Text("person_name"))
		},
		protocol.CmdBBSAdminSetEmail: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			return nil, f.AdminSetEmail(r.Actor, r.Text("person_name"), r.Text("email"), r.Text("reason"))
		},
		protocol.CmdBBSAdminAdjust: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			days, posts := r.optInt("num_login_days"), r.optInt("num_posts")
			if r.Err() != nil {
				return nil, r.Err()
			}
			return nil, f.AdminAdjust(r.Actor, r.Text("person_name"), days, posts, r.Text("reason"))
		},
		protocol.CmdBBSAdminDisable2FA: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			return nil, f.AdminDisable2FA(r.Actor, r.Text("person_name"), r.Text("reason"))
		},
		protocol.CmdBBSAdminResetPassword: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			return nil, f.AdminResetPassword(r.Actor, r.Text("person_name"), r.Text("new_password"), r.Texts("witness"))
		},
		protocol.CmdBBSViolateLaw: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			return nil, f.ViolateLaw(r.Actor, r.Text("person_name"), r.Text("action"), r.Text("reason"))
		},
		protocol.CmdBBSVerifySearch: func(f *flow.Flows, r *request) (m svcmsg.Msg, err error) {
			res, err := f.VerifySearch(r.Actor, r.Text("email"))
			if err != nil {
				return nil, err
			}
			m.AddInt("blocked", b2i(res.Blocked))
			for _, u := range res.Users {
				m.AddInt("person_id", int64(u.PersonID))
				m.Add("userid", u.UserID)
				m.AddInt("time", u.Time)
				m.AddInt("current", b2i(u.Current))
				m.AddInt("deleted", b2i(u.Deleted))
			}
			return m, nil
		},
		protocol.CmdBBSSearchUsers: func(f *flow.Flows, r *request) (m svcmsg.Msg, err error) {
			lim := int(r.Int("limit"))
			if r.Err() != nil {
				return nil, r.Err()
			}
			res, err := f.SearchUsers(r.Actor, r.Text("query"), r.Bool("need_approval"), lim)
			if err != nil {
				return nil, err
			}
			for _, u := range res {
				m.AddInt("person_id", int64(u.PersonID))
				m.Add("userid", u.UserID)
				m.Add("nickname", u.Nickname)
				m.Add("realname", u.Realname)
				m.Add("email", u.Email)
				m.Add("lasthost", u.Lasthost)
				m.AddInt("num_login_days", int64(u.NumLoginDays))
				m.AddInt("num_posts", int64(u.NumPosts))
				m.AddInt("perms", int64(u.Perms))
			}
			return m, nil
		},
		protocol.CmdRemoveCommunity: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			return nil, f.RemoveCommunity(r.Actor, r.Text("community_name"), r.Text("reason"))
		},
	})
}
