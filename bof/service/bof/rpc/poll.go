// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package rpc

import (
	"strconv"

	"bof/lib/svcmsg"
	"bof/service/bof/flow"
	"bof/service/bof/protocol"
)

func init() {
	// onPoll is a command on a poll_id, with nothing to tell but errors.
	onPoll := func(do func(*flow.Flows, *request, int64) error) command {
		return func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			id := r.ID("poll_id", 64)
			if r.Err() != nil {
				return nil, r.Err()
			}
			return nil, do(f, r, id)
		}
	}
	register(map[string]command{
		// An option field for each. post_id: 0 if it was not announced.
		protocol.CmdBBSCreatePoll: func(f *flow.Flows, r *request) (m svcmsg.Msg, err error) {
			req := flow.NewPoll{
				Community:  r.Text("community_name"),
				Title:      r.Text("title"),
				Body:       r.Text("body"),
				Options:    r.Texts("option"),
				MaxChoices: int(r.Int("max_choices")),
				CloseAt:    r.Int("close_at"),
				VoteLimits: flow.VoteLimits{
					Private:          r.Bool("private"),
					RegisteredBefore: r.Int("registered_before"),
					MinLoginDays:     int(r.Int("min_login_days")),
				},
				LogVoter:  r.Bool("log_voter"),
				LogIP:     r.Bool("log_ip"),
				LogTime:   r.Bool("log_time"),
				LogChoice: r.Bool("log_choice"),
			}
			if r.Err() != nil {
				return nil, r.Err()
			}
			p, err := f.CreatePoll(r.Actor, req)
			m.AddInt("poll_id", p.PollID)
			m.AddInt("post_id", int64(p.PostID))
			return m, err
		},
		// A choice field, an option ID, for each; comment.
		protocol.CmdBBSVotePoll: onPoll(func(f *flow.Flows, r *request, id int64) error {
			var choices []int64
			for _, c := range r.Texts("choice") {
				v, err := strconv.ParseInt(c, 10, 64)
				if err != nil {
					return flow.ErrInvalid
				}
				choices = append(choices, v)
			}
			return f.VotePoll(r.Actor, id, choices, r.Text("comment"))
		}),
		protocol.CmdClosePoll: onPoll(func(f *flow.Flows, r *request, id int64) error {
			return f.ClosePoll(r.Actor, id)
		}),
		protocol.CmdRemovePoll: onPoll(func(f *flow.Flows, r *request, id int64) error {
			return f.RemovePoll(r.Actor, id, r.Text("reason"))
		}),
		// All those of community_name; removed: how many.
		protocol.CmdRemovePolls: func(f *flow.Flows, r *request) (m svcmsg.Msg, err error) {
			n, err := f.RemovePolls(r.Actor, r.Text("community_name"), r.Text("reason"))
			m.AddInt("removed", int64(n))
			return m, err
		},
	})
}
