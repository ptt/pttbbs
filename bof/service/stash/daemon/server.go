// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package daemon answers for stash.svc, by package svcrpc. The commands and
// their fields (those with a ? may be left out):
//
//	Get        root name                      -> found, and the item
//	Put        root name value ttl_sec? if_updated? -> the item
//	Delete     root name                      -> deleted
//	List       root prefix? cursor? limit? include_value?
//	                                          -> json, next_cursor?, value...
//	ListRoots  prefix? cursor? limit?         -> json, next_cursor?
//	Purge      root                           -> removed
//
// An item is the fields name, size, updated, expires and (of Get) value. In
// the lists, json is an array of store.Item without values, or of
// store.RootInfo; with include_value there is a value field for each item,
// in the same order.
package daemon

import (
	"path/filepath"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/service/stash/protocol"
	"bof/service/stash/store"
)

// SocketPath returns $BBSHOME/run/stash.svc.sock.
func SocketPath(bbsHome string) string {
	return filepath.Join(bbsHome, "run", "stash.svc.sock")
}

// NewServer makes the server of a store.
func NewServer(st *store.Store) *svcrpc.Server {
	return &svcrpc.Server{Name: "stash.svc", MaxRequest: 1 << 20,
		Handle: func(cmd string, r *svcrpc.Request) (svcmsg.Msg, error) { return handle(st, cmd, r) }}
}

func addItem(m *svcmsg.Msg, it store.Item) {
	m.Add("name", it.Name)
	m.AddInt("size", int64(it.Size))
	m.AddInt("updated", it.Updated)
	m.AddInt("expires", it.Expires)
}

func addCursor(m *svcmsg.Msg, next string) {
	if next != "" {
		m.Add("next_cursor", next)
	}
}

func handle(st *store.Store, cmd string, r *svcrpc.Request) (m svcmsg.Msg, err error) {
	root, name := r.Text("root"), r.Text("name")
	switch cmd {
	case protocol.CmdGet:
		item, found, err := st.Get(root, name)
		if err != nil {
			return nil, err
		}
		m.AddBool("found", found)
		if found {
			addItem(&m, item)
			m.AddBytes("value", item.Value)
		}

	case protocol.CmdPut:
		value, _ := r.Get("value")
		ttl := r.Int("ttl_sec")
		var ifUpdated *int64
		if _, ok := r.Get("if_updated"); ok {
			v := r.Int("if_updated")
			ifUpdated = &v
		}
		if err := r.Err(); err != nil {
			return nil, err
		}
		item, err := st.Put(root, name, value, ttl, ifUpdated)
		if err != nil {
			return nil, err
		}
		addItem(&m, item)

	case protocol.CmdDelete:
		deleted, err := st.Delete(root, name)
		if err != nil {
			return nil, err
		}
		m.AddBool("deleted", deleted)

	case protocol.CmdList:
		limit, values := int(r.Int("limit")), r.Bool("include_value")
		if err := r.Err(); err != nil {
			return nil, err
		}
		items, next, err := st.List(root, r.Text("prefix"), r.Text("cursor"), limit, values)
		if err != nil {
			return nil, err
		}
		var raw svcmsg.Msg
		for i := range items {
			if values {
				raw.AddBytes("value", items[i].Value)
			}
			items[i].Value = nil
		}
		m.AddJSON(items)
		addCursor(&m, next)
		m = append(m, raw...)

	case protocol.CmdListRoots:
		limit := int(r.Int("limit"))
		if err := r.Err(); err != nil {
			return nil, err
		}
		roots, next, err := st.ListRoots(r.Text("prefix"), r.Text("cursor"), limit)
		if err != nil {
			return nil, err
		}
		m.AddJSON(roots)
		addCursor(&m, next)

	case protocol.CmdPurge:
		removed, err := st.Purge(root)
		if err != nil {
			return nil, err
		}
		m.AddInt("removed", removed)

	default:
		return nil, svcrpc.ErrUnknownCommand
	}
	return m, nil
}
