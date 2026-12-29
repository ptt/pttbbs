// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package rpc

import (
	"bof/service/bof/flow"
	"bof/lib/svcmsg"
)

func init() {
	register(map[string]command{
		// Lemmy's BanFromCommunity: ban 1, for so many days, or 0.
		// notified: 0 if the person could not be told.
		"BAN_FROM_COMMUNITY": func(f *flow.Flows, r *request) (m svcmsg.Msg, err error) {
			board, person, reason := r.Text("community_name"), r.Text("person_name"), r.Text("reason")
			ban, days := r.Bool("ban"), int(r.Int("days"))
			if _, ok := r.Get("ban"); !ok {
				r.bad("ban")
			}
			if r.err != nil {
				return nil, r.err
			}
			var res flow.Muted
			if ban {
				res, err = f.Mute(r.Actor, board, person, days, reason)
			} else {
				res, err = f.Unmute(r.Actor, board, person, reason)
			}
			m.AddInt("expires_at", res.Until)
			m.AddInt("notified", b2i(res.Notified))
			return m, err
		},
	})
}
