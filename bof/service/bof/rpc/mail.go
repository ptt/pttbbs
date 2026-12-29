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
		// The reply is the mail of the recipient; copied: whether the sender
		// got one, if bbs_save_copy asked for it.
		protocol.CmdCreatePrivateMessage: func(f *flow.Flows, r *request) (m svcmsg.Msg, err error) {
			n := flow.NewMail{Recipient: r.Text("recipient_name"), Title: r.Text("bbs_title"),
				Content: r.Text("content"), SaveCopy: r.Bool("bbs_save_copy")}
			if r.Err() != nil {
				return nil, r.Err()
			}
			p, err := f.SendMail(r.Actor, n)
			m.AddInt("id", int64(p.ID))
			m.Add("bbs_file", p.File)
			m.Add("creator_name", p.Creator)
			m.Add("bbs_owner", p.Owner)
			m.Add("bbs_title", p.Title)
			m.AddInt("published_at", p.Published)
			m.AddInt("copied", b2i(p.Copied))
			return m, err
		},
		// These are of the mailbox of user.
		protocol.CmdMarkPrivateMessageAsRead: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			read := r.must("read")
			if r.Err() != nil {
				return nil, r.Err()
			}
			return nil, f.MarkMailRead(r.Actor, r.Text("bbs_file"), read)
		},
		protocol.CmdMarkAllPrivateMessagesAsRead: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			return nil, f.BBS.MarkAllMailsRead(r.Actor)
		},
		protocol.CmdDeletePrivateMessage: func(f *flow.Flows, r *request) (svcmsg.Msg, error) {
			deleted := r.must("deleted")
			if r.Err() != nil {
				return nil, r.Err()
			}
			return nil, f.DeleteMail(r.Actor, r.Text("bbs_file"), deleted)
		},
	})
}
