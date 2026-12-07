// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// poll.ctl talks to poll.svc: restart, stop, ping, metrics, and a look at
// the polls of a board or one poll.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"pttbbs/poll/daemon"
	"pttbbs/svcctl"
)

var defaultBBSHome = "/home/bbs"

func usage() {
	fmt.Fprintf(os.Stderr, `usage: poll.ctl [-bbshome dir] <command> [args]

commands:
  ping                 checks that poll.svc answers
  `+svcctl.Usage+`
  `+svcctl.StopUsage+`
  metrics              counts and times of the requests
  list <community_id>  the open polls of a board (its bid)
  show <poll_id>       the results of a poll
  due                  the closed polls whose report is not posted yet
`)
	os.Exit(2)
}

func call(sock, hdr string) ([]byte, error) {
	c, err := net.DialTimeout("unix", sock, time.Second)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.WriteString(c, hdr); err != nil {
		return nil, err
	}
	r := bufio.NewReader(c)
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	f := strings.Fields(line)
	if len(f) == 2 && f[0] == "OK" {
		n, err := strconv.Atoi(f[1])
		if err != nil {
			return nil, fmt.Errorf("bad reply %q", line)
		}
		buf := make([]byte, n)
		_, err = io.ReadFull(r, buf)
		return buf, err
	}
	return nil, fmt.Errorf("%s", strings.TrimSpace(line))
}

func main() {
	bbsHome := flag.String("bbshome", "", "BBSHOME (default: $BBSHOME, else as built)")
	flag.Usage = usage
	flag.Parse()
	if *bbsHome == "" {
		if *bbsHome = os.Getenv("BBSHOME"); *bbsHome == "" {
			*bbsHome = defaultBBSHome
		}
	}
	args := flag.Args()
	if len(args) == 0 {
		usage()
	}
	sock := daemon.SocketPath(*bbsHome)
	opts := svcctl.Options{
		Name:   "poll.svc",
		Socket: sock,
		Args:   []string{"-bbshome", *bbsHome},
		Ping: func(sock string) error {
			_, err := call(sock, "PING\n")
			return err
		},
	}
	var out []byte
	var err error
	switch {
	case args[0] == "restart":
		os.Exit(svcctl.Main(opts, args[1:]))
	case args[0] == "stop":
		os.Exit(svcctl.StopMain(opts, args[1:]))
	case args[0] == "ping" && len(args) == 1:
		if _, err = call(sock, "PING\n"); err == nil {
			fmt.Println("OK")
		}
	case args[0] == "metrics" && len(args) == 1:
		out, err = call(sock, "METRICS\n")
	case args[0] == "list" && len(args) == 2:
		out, err = call(sock, fmt.Sprintf("GET_POLLS %s 0\n", args[1]))
	case args[0] == "show" && len(args) == 2:
		out, err = call(sock, fmt.Sprintf("GET_POLL_RESULTS %s\n", args[1]))
	case args[0] == "due" && len(args) == 1:
		out, err = call(sock, "LIST_DUE_REPORTS\n")
	default:
		usage()
	}
	os.Stdout.Write(out)
	if err != nil {
		fmt.Fprintf(os.Stderr, "poll.ctl: %v\n", err)
		os.Exit(1)
	}
}
