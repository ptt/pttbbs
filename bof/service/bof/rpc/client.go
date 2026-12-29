// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package rpc

import (
	"bufio"
	"fmt"

	"bof/lib/svcctl"
	"bof/lib/svcmsg"
)

// Ask sends PING or STATUS to the bof.svc at sock, for bof.ctl.
func Ask(sock, cmd string) (string, error) {
	conn, err := svcctl.Dial(sock, svcctl.PingTimeout)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	if _, err := conn.Write(svcmsg.Encode(cmd, nil)); err != nil {
		return "", err
	}
	head, m, err := svcmsg.Read(bufio.NewReader(conn), 1<<20)
	if err == nil && head != "OK" {
		err = fmt.Errorf("%s: %s %s", cmd, head, m.Text("error"))
	}
	return m.Text("text"), err
}
