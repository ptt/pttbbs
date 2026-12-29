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
		protocol.CmdRemoveCommunity: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			return nil, f.RemoveCommunity(r.Actor, r.Text("community_name"), r.Text("reason"))
		},
	})
}
