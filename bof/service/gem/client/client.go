// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package client talks to gem.svc (gem.ctl, gw-http, tests).
package client

import (
	"strings"
	"time"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/service/gem/protocol"
	"bof/service/gem/storage"
)

// Client sends commands to the gem.svc at Socket.
type Client struct {
	Socket  string
	Timeout time.Duration // 0: none (imports take long)
}

// Error is an error gem.svc answered with.
type Error = svcrpc.Error

// Call sends a command with svcmsg.Fields(kv).
func (c *Client) Call(cmd string, kv ...any) (svcmsg.Msg, error) {
	return svcrpc.Call(c.Socket, c.Timeout, cmd, svcmsg.Fields(kv...))
}

// Ping checks that gem.svc answers.
func (c *Client) Ping() error {
	_, err := c.Call("PING")
	return err
}

// Listing is a directory, or part of it.
type Listing struct {
	Count   int // entries in the directory
	Totals  storage.Totals
	Records []protocol.Record
}

// Of is the fields that name an entry as gem.svc lists it to role ("": all).
func Of(area string, path []string, index int, name, role string) []any {
	kv := []any{"bbs_gem_area", area, "bbs_path", strings.Join(path, "/"), "bbs_index", index, "bbs_gem_file", name}
	if role != "" {
		kv = append(kv, "role", role)
	}
	return kv
}

// TotalsOf is the totals of an area or a directory.
func TotalsOf(m svcmsg.Msg) storage.Totals {
	n := func(k string) uint64 { return uint64(m.Int(k)) }
	return storage.Totals{Files: n("files"), Dirs: n("dirs"), Links: n("links"), Missing: n("missing"),
		Bytes: n("bytes"), Depth: n("depth")}
}

// List lists directory path of area from offset (limit < 0: all).
func (c *Client) List(area string, path []string, offset, limit int) (*Listing, error) {
	return c.ListAs("all", area, path, offset, limit)
}

// ListAs is List as role sees it.
func (c *Client) ListAs(role, area string, path []string, offset, limit int) (*Listing, error) {
	m, err := c.Call(protocol.CmdBBSGetGems, "bbs_gem_area", area, "bbs_path", strings.Join(path, "/"), "offset", offset, "limit", limit, "role", role)
	if err != nil {
		return nil, err
	}
	l := &Listing{Count: int(m.Int("total")), Totals: TotalsOf(m)}
	l.Records, err = protocol.Records(m)
	return l, err
}

// Get returns the content of a file.
func (c *Client) Get(area string, path []string, index int, name string) ([]byte, error) {
	return c.GetAs("", area, path, index, name)
}

// GetAs is Get as role sees it.
func (c *Client) GetAs(role, area string, path []string, index int, name string) ([]byte, error) {
	return c.Content(protocol.CmdBBSGetGemContent, Of(area, path, index, name, role)...)
}

// Content asks a command that replies a content; renders are in the storage
// encoding (not Msg.Text, which is only for UTF-8).
func (c *Client) Content(cmd string, kv ...any) ([]byte, error) {
	m, err := c.Call(cmd, kv...)
	data, _ := m.Get("content")
	return data, err
}

// Entry returns an entry, its index and (links) its target.
func (c *Client) Entry(area string, path []string, index int, name string) (protocol.Record, int, string, error) {
	return c.EntryAs("", area, path, index, name)
}

// EntryAs is Entry as role sees it.
func (c *Client) EntryAs(role, area string, path []string, index int, name string) (protocol.Record, int, string, error) {
	m, err := c.Call(protocol.CmdBBSGetGem, Of(area, path, index, name, role)...)
	rec, at, err := record(m, err)
	return rec, at, m.Text("bbs_target"), err
}

func record(m svcmsg.Msg, err error) (protocol.Record, int, error) {
	if err != nil {
		return protocol.Record{}, -1, err
	}
	rec, err := protocol.RecordOf(m)
	return rec, int(m.Int("bbs_index")), err
}

// change sends a command with an entry's fields (nil: none).
func (c *Client) change(cmd string, m *storage.Meta, kv ...any) (protocol.Record, int, error) {
	req := svcmsg.Fields(kv...)
	if m != nil {
		protocol.AddMeta(&req, m)
	}
	return record(svcrpc.Call(c.Socket, c.Timeout, cmd, req))
}

// Add adds an entry of kind (file, dir) at pos.
func (c *Client) Add(kind, area string, path []string, pos int, m storage.Meta, data []byte) (protocol.Record, int, error) {
	return c.change(protocol.CmdBBSCreateGem, &m, "kind", kind, "bbs_gem_area", area, "bbs_path", strings.Join(path, "/"), "pos", pos, "content", data)
}

// SetHeader sets the fields of an entry.
func (c *Client) SetHeader(area string, path []string, index int, name string, m storage.Meta) (protocol.Record, error) {
	rec, _, err := c.change(protocol.CmdBBSEditGem, &m, Of(area, path, index, name, "")...)
	return rec, err
}

// Copy copies an entry; m nil keeps the source's fields.
func (c *Client) Copy(src storage.Ref, area string, path []string, pos int, m *storage.Meta) (protocol.Record, int, error) {
	return c.copyOrMove(protocol.CmdBBSCopyGem, src, area, path, pos, m)
}

// Move moves an entry; m nil keeps its fields.
func (c *Client) Move(src storage.Ref, area string, path []string, pos int, m *storage.Meta) (protocol.Record, int, error) {
	return c.copyOrMove(protocol.CmdBBSMoveGem, src, area, path, pos, m)
}

func (c *Client) copyOrMove(cmd string, src storage.Ref, area string, path []string, pos int, m *storage.Meta) (protocol.Record, int, error) {
	return c.change(cmd, m, append(Of(src.Root, src.Path, src.Index, src.Name, ""),
		"to_gem_area", area, "to_path", strings.Join(path, "/"), "pos", pos)...)
}
