// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package svcrpc

import (
	"bufio"
	"fmt"
	"net"
	"time"

	"bof/lib/svcmsg"
)

const (
	dialTimeout = 2 * time.Second
	askTimeout  = 5 * time.Second // of Ping and Status
	maxReply    = 64 << 20
)

// Call sends a command to the service at sock and gives the fields of its
// reply; it waits as long as that takes if timeout is 0. An error it replied
// with is an *Error; any other is of the connection, and what was asked may
// have been done all the same.
func Call(sock string, timeout time.Duration, cmd string, m svcmsg.Msg) (svcmsg.Msg, error) {
	dial := dialTimeout
	if timeout > 0 {
		dial = min(dial, timeout)
	}
	conn, err := net.DialTimeout("unix", sock, dial)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if timeout > 0 {
		conn.SetDeadline(time.Now().Add(timeout))
	}
	if err := svcmsg.Write(conn, cmd, m); err != nil {
		return nil, err
	}
	head, reply, err := svcmsg.Read(bufio.NewReader(conn), maxReply)
	if err != nil {
		return nil, err
	}
	if name := reply.Text("error"); head == "ERR" && name != "" {
		return nil, &Error{name, reply.Text("message")}
	}
	if head != "OK" {
		return nil, fmt.Errorf("svcrpc: reply %q", head)
	}
	return reply, nil
}

// Ping asks whether the service at sock answers.
func Ping(sock string) error {
	_, err := Call(sock, askTimeout, "PING", nil)
	return err
}

// Status is the text of STATUS.
func Status(sock string) (string, error) {
	m, err := Call(sock, askTimeout, "STATUS", nil)
	return m.Text("text"), err
}
