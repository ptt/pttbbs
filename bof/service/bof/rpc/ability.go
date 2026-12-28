// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package rpc

import (
	"bof/lib/svcmsg"
	"bof/service/bof/flow"
	"bof/service/bof/protocol"
	"bof/siteapi"
)

const maxAbilities = 64

func init() {
	register(map[string]command{
		// Whether user may do each ability to bbs_board_id, a post in it
		// (creator_name, published_at, hidden, locked, deleted) or
		// person_name, those that are given. The reply has an error ("":
		// allowed) and a why for each, in order.
		protocol.CmdBBSCheckAbilities: func(f *flow.Flows, r *request) (m svcmsg.Msg, err error) {
			var abilities []siteapi.Ability
			for _, a := range r.Texts("ability") {
				abilities = append(abilities, siteapi.Ability(a))
			}
			if n := len(abilities); n == 0 || n > maxAbilities {
				r.Bad("ability")
			}
			of := flow.AbilityTarget{Person: r.Text("person_name")}
			if _, ok := r.Get("bbs_board_id"); ok {
				of.BoardID = int32(r.ID("bbs_board_id", 32))
			}
			if _, ok := r.Get("creator_name"); ok {
				of.Post = &flow.AbilityPost{
					Creator: r.Text("creator_name"), MadeAt: r.Int("published_at"),
					Hidden: r.Bool("hidden"), Locked: r.Bool("locked"), Deleted: r.Bool("deleted"),
				}
			}
			if r.Err() != nil {
				return nil, r.Err()
			}
			vs, err := f.Rules.Check(r.Actor, abilities, of)
			for _, v := range vs {
				m.Add("error", v.Error)
				m.Add("why", string(v.Why))
			}
			return m, err
		},
		// What user is to every board: a byte for each place in the board
		// cache, for lists. complete is 0 if it is to be asked again soon.
		protocol.CmdBBSGetCommunityAccess: func(f *flow.Flows, r *request) (m svcmsg.Msg, err error) {
			access, complete, err := f.Rules.CommunityAccess(r.Actor)
			m.Add("access", string(access))
			m.AddInt("complete", b2i(complete))
			return m, err
		},
	})
}
