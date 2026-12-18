// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// register.ctl talks to register.svc.
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"pttbbs/bbs"
	"pttbbs/register/daemon"
	"pttbbs/svcctl"
)

func usage() {
	fmt.Fprintf(os.Stderr, `usage: register.ctl [-bbshome dir] <command> [args]

commands:
  ping                 checks that register.svc answers
  `+svcctl.Usage+`
  metrics              tickets and counts since the start
  send <purpose> <email>
                       mails a code (purpose: register, contact, verify, confirm)
                       and prints the ticket
  check <ticket> <code>
                       checks a code
`)
	os.Exit(2)
}

func call(sock, hdr, payload string) (string, error) {
	c, err := net.DialTimeout("unix", sock, 2*time.Second)
	if err != nil {
		return "", err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(15 * time.Second))
	if _, err := io.WriteString(c, hdr+payload); err != nil {
		return "", err
	}
	r := bufio.NewReader(c)
	line, err := r.ReadString('\n')
	if err != nil {
		return "", err
	}
	line = strings.TrimSpace(line)
	if rest, ok := strings.CutPrefix(line, "ERR "); ok {
		return "", errors.New(rest)
	}
	n, err := strconv.Atoi(strings.TrimPrefix(line, "OK "))
	if err != nil || n < 0 {
		return "", fmt.Errorf("bad reply %q", line)
	}
	b := make([]byte, n)
	_, err = io.ReadFull(r, b)
	return string(b), err
}

func main() {
	bbsHome := flag.String("bbshome", bbs.BBSHome(), "BBSHOME")
	flag.Usage = usage
	flag.Parse()
	args := flag.Args()
	if len(args) == 0 {
		usage()
	}
	sock := daemon.SocketPath(*bbsHome)
	var out string
	var err error
	switch {
	case args[0] == "restart":
		os.Exit(svcctl.Main(svcctl.Options{
			Name: "register.svc", Socket: sock, Args: []string{"-bbshome", *bbsHome},
			Ping: func(s string) error { _, err := call(s, "PING\n", ""); return err },
		}, args[1:]))
	case args[0] == "ping" && len(args) == 1:
		if _, err = call(sock, "PING\n", ""); err == nil {
			out = "OK"
		}
	case args[0] == "metrics" && len(args) == 1:
		out, err = call(sock, "METRICS\n", "")
	case args[0] == "send" && len(args) == 3:
		out, err = call(sock, fmt.Sprintf("EMAIL_SEND %s 0 - %d\n", args[1], len(args[2])), args[2])
	case args[0] == "check" && len(args) == 3:
		out, err = call(sock, fmt.Sprintf("EMAIL_CHECK %s %d\n", args[1], len(args[2])), args[2])
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "register.ctl: %v\n", err)
		os.Exit(1)
	}
	fmt.Println(strings.TrimRight(out, "\n"))
}
