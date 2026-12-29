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
		// What a petition needs depends on its type, see flow.NewPetition.
		protocol.CmdBBSCreatePetition: func(f *flow.Flows, r *request) (m svcmsg.Msg, err error) {
			p, err := f.CreatePetition(r.Actor, flow.NewPetition{
				Community:   r.Text("community_name"),
				Type:        r.Text("petition_type"),
				Topic:       r.Text("topic"),
				BoardName:   r.Text("board_name"),
				BoardTitle:  r.Text("board_title"),
				BoardClass:  r.Text("board_class"),
				Moderators:  r.Text("moderators"),
				TargetUser:  r.Text("target_user"),
				Description: r.Text("description"),
			})
			m.AddInt("post_id", int64(p.PostID))
			m.AddInt("poll_id", p.PollID)
			m.Add("bbs_post_file", p.File)
			return m, err
		},
		// Whether user may open and sign petitions of the board: OK, or why
		// not.
		protocol.CmdBBSCheckPetition: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			return nil, f.CheckPetition(r.Actor, r.Text("community_name"))
		},
		// support: 1 for, 0 against. listed: 0 if the list of signatures in
		// the post could not be written.
		protocol.CmdBBSSignPetition: func(f *flow.Flows, r *request) (m svcmsg.Msg, err error) {
			id, support := int32(r.ID("post_id", 32)), r.Bool("support")
			if _, ok := r.Get("support"); !ok {
				r.Bad("support")
			}
			if r.Err() != nil {
				return nil, r.Err()
			}
			listed, err := f.SignPetition(r.Actor, id, support, r.Text("reason"))
			m.AddInt("listed", b2i(listed))
			return m, err
		},
	})
}

func b2i(b bool) int64 {
	if b {
		return 1
	}
	return 0
}
