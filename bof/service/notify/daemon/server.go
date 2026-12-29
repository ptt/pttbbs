// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package daemon answers for notify.svc, by package svcrpc. The commands and
// their fields (numbers left out are 0):
//
//	Add                json (a store.Notification)       -> json, created
//	List               recipient_id kind unread_only offset limit
//	                                                     -> json (an array)
//	UnreadCount        recipient_id                      -> replies mentions
//	MarkRead           recipient_id id read              -> json
//	MarkAllRead        recipient_id kind                 -> count
//	Clear              recipient_id kind                 -> count
//	MarkTargetDeleted  target_kind target_id deleted     -> count
//	PurgePerson        recipient_id                      -> count
package daemon

import (
	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/service/notify/protocol"
	"bof/service/notify/store"
)

// New makes the server of a store.
func New(st *store.Store) *svcrpc.Server {
	return &svcrpc.Server{Name: "notify.svc", MaxRequest: 1 << 20,
		Handle: func(cmd string, r *svcrpc.Request) (svcmsg.Msg, error) { return handle(st, cmd, r) }}
}

func handle(st *store.Store, cmd string, r *svcrpc.Request) (m svcmsg.Msg, err error) {
	person, kind := uint32(r.Uint("recipient_id", 32)), uint8(r.Uint("kind", 8))
	count := func(n int, err error) (svcmsg.Msg, error) {
		m.AddInt("count", int64(n))
		return m, err
	}
	switch cmd {
	case protocol.CmdAdd:
		var n store.Notification
		if err := r.JSON(&n); err != nil {
			return nil, &svcrpc.Error{Name: svcrpc.BadRequest, Message: err.Error()}
		}
		n, created, err := st.Add(n)
		if err != nil {
			return nil, err
		}
		m.AddJSON(n)
		m.AddBool("created", created)
		return m, nil
	case protocol.CmdList:
		unread, offset, limit := r.Bool("unread_only"), int(r.Int("offset")), int(r.Int("limit"))
		if err := r.Err(); err != nil {
			return nil, err
		}
		items, err := st.List(person, kind, unread, offset, limit)
		if err != nil {
			return nil, err
		}
		m.AddJSON(items)
		return m, nil
	case protocol.CmdUnreadCount:
		if err := r.Err(); err != nil {
			return nil, err
		}
		replies, mentions := st.UnreadCount(person)
		m.AddInt("replies", int64(replies))
		m.AddInt("mentions", int64(mentions))
		return m, nil
	case protocol.CmdMarkRead:
		id, read := r.Uint("id", 64), r.Bool("read")
		if err := r.Err(); err != nil {
			return nil, err
		}
		n, err := st.MarkRead(person, id, read)
		if err != nil {
			return nil, err
		}
		m.AddJSON(n)
		return m, nil
	case protocol.CmdMarkTargetDeleted:
		target, id, deleted := uint8(r.Uint("target_kind", 8)), r.Uint("target_id", 64), r.Bool("deleted")
		if err := r.Err(); err != nil {
			return nil, err
		}
		return count(st.MarkTargetDeleted(target, id, deleted))
	case protocol.CmdMarkAllRead, protocol.CmdClear, protocol.CmdPurgePerson:
		if err := r.Err(); err != nil {
			return nil, err
		}
		switch cmd {
		case protocol.CmdMarkAllRead:
			return count(st.MarkAllRead(person, kind))
		case protocol.CmdClear:
			return count(st.Clear(person, kind))
		}
		return count(st.PurgePerson(person))
	}
	return nil, svcrpc.ErrUnknownCommand
}
