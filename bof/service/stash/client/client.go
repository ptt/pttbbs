// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package client asks stash.svc; see package daemon for the commands. An
// error stash.svc replied with is an *svcrpc.Error.
package client

import (
	"errors"
	"time"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/service/stash/protocol"
	"bof/service/stash/store"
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

func (c *Client) Ping() error { return svcrpc.Ping(c.Socket) }

func entry(root, name string) (m svcmsg.Msg) {
	m.Add("root", root)
	m.Add("name", name)
	return m
}

func item(m svcmsg.Msg) store.Item {
	value, _ := m.Get("value")
	return store.Item{Name: m.Text("name"), Value: value, Size: int(m.Int("size")),
		Updated: m.Int("updated"), Expires: m.Int("expires")}
}

func (c *Client) Get(root, name string) (store.Item, bool, error) {
	r, err := c.call(protocol.CmdGet, entry(root, name))
	if err != nil || r.Int("found") == 0 {
		return store.Item{}, false, err
	}
	return item(r), true, nil
}

func (c *Client) Put(root, name string, value []byte, ttlSec int64, ifUpdated *int64) (store.Item, error) {
	m := entry(root, name)
	m.AddBytes("value", value)
	if ttlSec != 0 {
		m.AddInt("ttl_sec", ttlSec)
	}
	if ifUpdated != nil {
		m.AddInt("if_updated", *ifUpdated)
	}
	r, err := c.call(protocol.CmdPut, m)
	if err != nil {
		return store.Item{}, err
	}
	return item(r), nil
}

func (c *Client) Delete(root, name string) (bool, error) {
	r, err := c.call(protocol.CmdDelete, entry(root, name))
	return r.Int("deleted") != 0, err
}

func (c *Client) List(root, prefix, cursor string, limit int, includeValue bool) ([]store.Item, string, error) {
	var m svcmsg.Msg
	m.Add("root", root)
	m.Add("prefix", prefix)
	m.Add("cursor", cursor)
	m.AddInt("limit", int64(limit))
	m.AddBool("include_value", includeValue)
	r, err := c.call(protocol.CmdList, m)
	if err != nil {
		return nil, "", err
	}
	var items []store.Item
	if err := r.JSON(&items); err != nil {
		return nil, "", err
	}
	i := 0
	for _, f := range r {
		if f.Key == "value" && i < len(items) {
			items[i].Value = f.Value
			i++
		}
	}
	if includeValue && i != len(items) {
		return nil, "", errors.New("stash.svc: values missing")
	}
	return items, r.Text("next_cursor"), nil
}

func (c *Client) ListRoots(prefix, cursor string, limit int) ([]store.RootInfo, string, error) {
	var m svcmsg.Msg
	m.Add("prefix", prefix)
	m.Add("cursor", cursor)
	m.AddInt("limit", int64(limit))
	r, err := c.call(protocol.CmdListRoots, m)
	if err != nil {
		return nil, "", err
	}
	var roots []store.RootInfo
	if err := r.JSON(&roots); err != nil {
		return nil, "", err
	}
	return roots, r.Text("next_cursor"), nil
}

func (c *Client) Purge(root string) (int64, error) {
	var m svcmsg.Msg
	m.Add("root", root)
	r, err := c.call(protocol.CmdPurge, m)
	return r.Int("removed"), err
}
