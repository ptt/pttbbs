// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package client talks to nest.svc (nest.ctl, gw-http, tests); the commands
// are in ../README.md, and what they give in ../protocol.
package client

import (
	"bufio"
	"net"
	"time"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/lib/wire"
)

// Client sends commands to the nest.svc at Socket.
type Client struct {
	Socket  string
	Timeout time.Duration // 0: none (imports take long)
}

// Error is an error nest.svc answered with.
type Error = svcrpc.Error

// Call sends a command with svcmsg.Fields(kv).
func (c *Client) Call(cmd string, kv ...any) (svcmsg.Msg, error) {
	return c.Send(cmd, svcmsg.Fields(kv...))
}

// Send is Call with the fields m, such as wire.Msg of a request in protocol.
func (c *Client) Send(cmd string, m svcmsg.Msg) (svcmsg.Msg, error) {
	return svcrpc.Call(c.Socket, c.Timeout, cmd, m)
}

// List is Call for a reply that is a list of T, each beginning with first.
func List[T any](c *Client, first, cmd string, kv ...any) ([]T, svcmsg.Msg, error) {
	m, err := c.Call(cmd, kv...)
	if err != nil {
		return nil, nil, err
	}
	out, err := wire.List[T](m, first)
	return out, m, err
}

// Watch is Call for a command that tells how far it is, to progress, until
// it is done. nest.svc stops it if the connection is lost.
func (c *Client) Watch(progress func(current, total int64), cmd string, kv ...any) (svcmsg.Msg, error) {
	var fn func(string, int64, int64)
	if progress != nil {
		fn = func(_ string, current, total int64) { progress(current, total) }
	}
	return c.WatchPhase(fn, cmd, kv...)
}

// WatchPhase is Watch with the optional phase label of each progress update.
func (c *Client) WatchPhase(progress func(phase string, current, total int64), cmd string, kv ...any) (svcmsg.Msg, error) {
	conn, err := net.Dial("unix", c.Socket)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if err := svcmsg.Write(conn, cmd, svcmsg.Fields(kv...)); err != nil {
		return nil, err
	}
	r := bufio.NewReader(conn)
	for {
		head, m, err := svcmsg.Read(r, 1<<26)
		switch {
		case err != nil:
			return nil, err
		case head == "PROGRESS":
			if progress != nil {
				progress(m.Text("phase"), m.Int("current"), m.Int("total"))
			}
		case head == "OK":
			return m, nil
		default:
			return nil, &Error{Name: m.Text("error"), Message: m.Text("message")}
		}
	}
}
