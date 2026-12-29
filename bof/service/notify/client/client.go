// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package client asks notify.svc; see package daemon for the commands. An
// error notify.svc replied with is an *svcrpc.Error.
package client

import (
	"strconv"
	"time"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/service/notify/protocol"
	"bof/service/notify/store"
)

type Client struct {
	Socket  string
	Timeout time.Duration
}

func New(socket string) *Client {
	return &Client{Socket: socket, Timeout: 5 * time.Second}
}

func (c *Client) call(method string, m svcmsg.Msg) (svcmsg.Msg, error) {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return svcrpc.Call(c.Socket, timeout, method, m)
}

func (c *Client) count(method string, m svcmsg.Msg) (int, error) {
	r, err := c.call(method, m)
	return int(r.Int("count")), err
}

func (c *Client) Ping() error { return svcrpc.Ping(c.Socket) }

func of(recipientID uint32) (m svcmsg.Msg) {
	m.AddInt("recipient_id", int64(recipientID))
	return m
}

func ofKind(recipientID uint32, kind uint8) svcmsg.Msg {
	m := of(recipientID)
	m.AddInt("kind", int64(kind))
	return m
}

func (c *Client) Add(n store.Notification) (store.Notification, bool, error) {
	var m svcmsg.Msg
	m.AddJSON(n)
	var out store.Notification
	r, err := c.call(protocol.CmdAdd, m)
	if err == nil {
		err = r.JSON(&out)
	}
	return out, r.Int("created") != 0, err
}

func (c *Client) List(recipientID uint32, kind uint8, unreadOnly bool, offset, limit int) ([]store.Notification, error) {
	m := ofKind(recipientID, kind)
	m.AddBool("unread_only", unreadOnly)
	m.AddInt("offset", int64(offset))
	m.AddInt("limit", int64(limit))
	var out []store.Notification
	r, err := c.call(protocol.CmdList, m)
	if err == nil {
		err = r.JSON(&out)
	}
	return out, err
}

func (c *Client) UnreadCount(recipientID uint32) (replies, mentions int, err error) {
	r, err := c.call(protocol.CmdUnreadCount, of(recipientID))
	return int(r.Int("replies")), int(r.Int("mentions")), err
}

func (c *Client) MarkRead(recipientID uint32, id uint64, read bool) (store.Notification, error) {
	m := of(recipientID)
	m.Add("id", strconv.FormatUint(id, 10))
	m.AddBool("read", read)
	var out store.Notification
	r, err := c.call(protocol.CmdMarkRead, m)
	if err == nil {
		err = r.JSON(&out)
	}
	return out, err
}

func (c *Client) MarkAllRead(recipientID uint32, kind uint8) (int, error) {
	return c.count(protocol.CmdMarkAllRead, ofKind(recipientID, kind))
}

func (c *Client) MarkTargetDeleted(targetKind uint8, targetID uint64, deleted bool) (int, error) {
	var m svcmsg.Msg
	m.AddInt("target_kind", int64(targetKind))
	m.Add("target_id", strconv.FormatUint(targetID, 10))
	m.AddBool("deleted", deleted)
	return c.count(protocol.CmdMarkTargetDeleted, m)
}

func (c *Client) Clear(recipientID uint32, kind uint8) (int, error) {
	return c.count(protocol.CmdClear, ofKind(recipientID, kind))
}

func (c *Client) PurgePerson(recipientID uint32) (int, error) {
	return c.count(protocol.CmdPurgePerson, of(recipientID))
}
