// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package ctl implements poll.ctl with optional site encoding and commands.
package ctl

import (
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"bof/lib/svcctl"
	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/service/poll/client"
	"bof/service/poll/daemon"
	"bof/service/poll/protocol"
)

// Hooks add site-specific encoding and commands to poll.ctl.
type Hooks struct {
	UsageFlags   string
	UsageExtra   string
	UsageFooter  string
	PrepareOut   func() (encode func(string) []byte, err error)
	ExtraCommand func(sock, bbsHome, cmd string, args []string) (code int, handled bool)
}

func printUsage(h Hooks) {
	fmt.Fprintf(os.Stderr, `usage: poll.ctl [-bbshome dir]`+h.UsageFlags+` <command> [args]

commands:
  ping                 checks that poll.svc answers
  `+svcctl.Usage+`
  `+svcctl.StopUsage+`
  status               counts and times of the requests
  running              the open polls of all boards
  all                  every poll in the database
  list <community_id>  the open polls of a board (its bid)
  show <poll_id>       the results of a poll
  due                  the closed polls whose report is not posted yet
  backup [name]        a copy of the database under db/poll.db/backup/
  daily-backup [flags] [name]
                       for cron: backup, copy, verify, prune
                       ([backup] of etc/poll.svc.conf; -h)
  verify-backup <dir>  checks a backup read only
`+h.UsageExtra+h.UsageFooter)
	os.Exit(2)
}

// Main runs poll.ctl.
func Main(defaultHome string, h Hooks) {
	bbsHome := flag.String("bbshome", "", "BBSHOME (default: $BBSHOME, else as built)")
	flag.Usage = func() { printUsage(h) }
	flag.Parse()
	if *bbsHome == "" {
		if *bbsHome = os.Getenv("BBSHOME"); *bbsHome == "" {
			*bbsHome = defaultHome
		}
	}
	args := flag.Args()
	if len(args) == 0 {
		printUsage(h)
	}
	var encode func(string) []byte
	if h.PrepareOut != nil {
		var err error
		encode, err = h.PrepareOut()
		if err != nil {
			fmt.Fprintf(os.Stderr, "poll.ctl: %v\n", err)
			os.Exit(2)
		}
	}
	sock := daemon.SocketPath(*bbsHome)
	opts := svcctl.Options{
		Name:   "poll.svc",
		Socket: sock,
		Args:   []string{"-bbshome", *bbsHome},
		Ping:   svcrpc.Ping,
	}
	polls := client.Client{SockPath: sock}
	call := func(cmd string, m svcmsg.Msg) (svcmsg.Msg, error) {
		return svcrpc.Call(sock, 10*time.Second, cmd, m)
	}
	id := func(bits int) int64 {
		n, err := strconv.ParseInt(args[1], 10, bits)
		if err != nil {
			fmt.Fprintf(os.Stderr, "poll.ctl: %q is not an ID\n", args[1])
			os.Exit(1)
		}
		return n
	}
	var out string
	var err error
	switch {
	case args[0] == "restart":
		os.Exit(svcctl.Main(opts, args[1:]))
	case args[0] == "stop":
		os.Exit(svcctl.StopMain(opts, args[1:]))
	case args[0] == "ping" && len(args) == 1:
		if err = svcrpc.Ping(sock); err == nil {
			out = "OK\n"
		}
	case (args[0] == "status" || args[0] == "metrics") && len(args) == 1:
		out, err = svcrpc.Status(sock)
	case (args[0] == "running" || args[0] == "all") && len(args) == 1:
		var m, r svcmsg.Msg
		m.AddBool("open", args[0] == "running")
		if r, err = call(protocol.CmdListPolls, m); err == nil {
			var l []client.Listed
			err = r.JSON(&l)
			out = table(l)
		}
	case args[0] == "list" && len(args) == 2:
		var l []client.Brief
		l, err = polls.OpenPolls(int32(id(32)), 0)
		for _, p := range l {
			out += briefLine(p)
		}
	case args[0] == "show" && len(args) == 2:
		var d client.Detail
		if d, err = polls.Results(id(64)); err == nil {
			out = show(d)
		}
	case args[0] == "due" && len(args) == 1:
		var r svcmsg.Msg
		r, err = call(protocol.CmdListDueReports, nil)
		for _, id := range r.Texts("poll_id") {
			out += id + "\n"
		}
	case args[0] == "backup" && len(args) <= 2:
		var dir string
		if dir, err = backup(sock, strings.Join(args[1:], "")); err == nil {
			out = dir + "\n"
		}
	case args[0] == "daily-backup":
		os.Exit(dailyBackup(sock, *bbsHome, args[1:]))
	case args[0] == "verify-backup" && len(args) == 2:
		ok, err := verifyBackup(args[1])
		if err != nil {
			fmt.Fprintf(os.Stderr, "poll.ctl: %v\n", err)
		}
		if err != nil || !ok {
			os.Exit(1)
		}
		os.Exit(0)
	default:
		if h.ExtraCommand != nil {
			if code, handled := h.ExtraCommand(sock, *bbsHome, args[0], args[1:]); handled {
				os.Exit(code)
			}
		}
		printUsage(h)
	}
	text := []byte(out)
	if encode != nil {
		text = encode(out)
	}
	os.Stdout.Write(text)
	if err != nil {
		fmt.Fprintf(os.Stderr, "poll.ctl: %v\n", err)
		os.Exit(1)
	}
}
