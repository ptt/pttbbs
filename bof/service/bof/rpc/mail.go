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
			return mailMsg(p), err
		},
		// Who of each recipient_name can get a mail, again as recipient_name,
		// and a bad_recipient and bad_reason for each of the others.
		protocol.CmdBBSCheckGroupPrivateMessage: func(f *flow.Flows, r *request) (m svcmsg.Msg, err error) {
			c, err := f.CheckGroupMail(r.Actor, r.Texts("recipient_name"))
			if err != nil {
				return nil, err
			}
			for _, name := range c.Recipients {
				m.Add("recipient_name", name)
			}
			for _, b := range c.Bad {
				m.Add("bad_recipient", b.Name)
				m.Add("bad_reason", b.Error)
			}
			m.AddInt("bbs_free", int64(c.Free))
			m.AddInt("bbs_chargeable", int64(c.Chargeable))
			m.AddInt("bbs_cost", int64(c.Cost))
			m.AddInt("bbs_can_afford", b2i(c.CanAfford))
			return m, nil
		},
		// One batch, of at most flow.GroupMailBatch; bbs_listed_recipient are
		// those of all batches. The mail told is the copy of the sender.
		protocol.CmdBBSCreateGroupPrivateMessage: func(f *flow.Flows, r *request) (m svcmsg.Msg, err error) {
			n := flow.NewGroupMail{
				GroupMailText: flow.GroupMailText{Title: r.Text("bbs_title"), Content: r.Text("content"), Raw: r.Bool("bbs_raw")},
				Recipients:    r.Texts("recipient_name"), Listed: r.Texts("bbs_listed_recipient"),
				Charge: r.Bool("bbs_charge"), SaveCopy: r.Bool("bbs_save_copy"),
			}
			if r.Err() != nil {
				return nil, r.Err()
			}
			res, err := f.SendGroupMail(r.Actor, n)
			if err != nil {
				return nil, err
			}
			m = mailMsg(res.Copy)
			m.AddInt("sent", int64(res.Sent))
			m.AddInt("bbs_cost", int64(res.Cost))
			for _, b := range res.Failed {
				m.Add("bad_recipient", b.Name)
				m.Add("bad_reason", b.Error)
			}
			return m, nil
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

func mailMsg(p flow.Mail) (m svcmsg.Msg) {
	m.AddInt("id", int64(p.ID))
	m.Add("bbs_file", p.File)
	m.Add("creator_name", p.Creator)
	m.Add("bbs_owner", p.Owner)
	m.Add("bbs_title", p.Title)
	m.AddInt("published_at", p.Published)
	m.AddInt("copied", b2i(p.Copied))
	return m
}
