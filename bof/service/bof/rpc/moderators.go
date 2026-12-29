// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package rpc

import (
	"bof/service/bof/flow"
	"bof/lib/svcmsg"
)

func init() {
	register(map[string]command{
		// The moderators of a board, a person_name each, in place of those
		// it has (Lemmy adds and removes them one by one), and their
		// bbs_moderator_notes and reason, if given. The reply has a granted for each
		// who got the permission of moderators.
		"BBS_SET_MODERATORS": func(f *flow.Flows, r *request) (m svcmsg.Msg, err error) {
			var notes *string
			if _, ok := r.Get("bbs_moderator_notes"); ok {
				n := r.Text("bbs_moderator_notes")
				notes = &n
			}
			granted, err := f.SetModerators(r.Actor, r.Text("community_name"), r.Texts("person_name"), notes, r.Text("reason"))
			for _, g := range granted {
				m.Add("granted", g)
			}
			return m, err
		},
	})
}
