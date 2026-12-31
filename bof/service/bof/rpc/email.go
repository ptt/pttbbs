// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package rpc

import (
	"bof/lib/svcmsg"
	"bof/service/bof/flow"
	"bof/service/bof/protocol"
)

func init() {
	register(map[string]command{
		// accept: also accept the account by it.
		protocol.CmdSetContactEmail: func(f *flow.Flows, r *request) (m svcmsg.Msg, err error) {
			email, accept := r.Text("email"), r.Bool("accept")
			if r.Err() != nil {
				return nil, r.Err()
			}
			return nil, f.SetContactEmail(r.Actor, email, accept)
		},
		protocol.CmdBBSAcceptByPhone: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			return nil, f.AcceptByPhone(r.Actor)
		},
	})
}
