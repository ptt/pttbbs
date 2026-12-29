// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package rpc

import (
	"bof/lib/svcmsg"
	"bof/service/bof/flow"
	"bof/service/bof/protocol"
	"bof/service/person/profile"
)

func init() {
	register(map[string]command{
		// Whether a new account may have "value" as "field"; user is the name
		// it is to have, if known.
		protocol.CmdCheckProfile: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			return nil, f.CheckProfile(profile.Field(r.Text("field")), r.Text("value"))
		},
		// user is the new account. It has a password, or the hashes of one.
		protocol.CmdCreateAccount: func(f *flow.Flows, r *request) (m svcmsg.Msg, err error) {
			n := flow.NewAccount{
				Password: r.Text("password"),
				FHash:    r.Text("bbs_fhash"), BHash: r.Text("bbs_bhash"),
				DisplayName: r.Text("display_name"),
				Profile: profile.Profile{
					Realname: r.Text(string(profile.Realname)),
					Career:   r.Text(string(profile.Career)),
					Address:  r.Text(string(profile.Address)),
				},
				Email:        r.Text("email"),
				ContactEmail: r.Text("bbs_contact_email"),
				Over18:       r.Bool("show_nsfw"),
				UFlag:        uint32(r.Int("bbs_uflag")),
			}
			if r.Err() != nil {
				return nil, r.Err()
			}
			id, approved, err := f.CreateAccount(r.Actor, n)
			if err != nil {
				return nil, err
			}
			m.AddInt("person_id", int64(id))
			m.AddInt("bbs_approved", int64(approved))
			return m, nil
		},
	})
}
