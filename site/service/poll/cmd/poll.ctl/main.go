// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// poll.ctl talks to poll.svc: restart, stop, ping, status, a look at the
// polls (of all boards, of a board, or one), and backups.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"bof-site/big5uao"
	"bof-site/service/person/legacyslots"
	"bof-site/term"
	"bof/lib/svcctl"
	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/service/poll/client"
	"bof/service/poll/daemon"
	"bof/service/poll/protocol"
	"bof/service/poll/store"
)

var defaultBBSHome = "/home/bbs"

func usage() {
	fmt.Fprintf(os.Stderr, `usage: poll.ctl [-bbshome dir] [-encoding auto|utf-8|big5] <command> [args]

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
  convert-persons [-dry-run] [-force]
                       rewrites the persons of an old database (packed
                       user_t) to person IDs; poll.svc stopped, after person.svc imported

Texts are kept in UTF-8 and printed in Big5 on Big5 terminals; the byte
counts in show stay those of UTF-8.
`)
	os.Exit(2)
}

func main() {
	bbsHome := flag.String("bbshome", "", "BBSHOME (default: $BBSHOME, else as built)")
	encoding := flag.String("encoding", "auto", term.EncodingUsage)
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
	termBig5, err := term.TermIsBig5(*encoding, false)
	if err != nil {
		fmt.Fprintf(os.Stderr, "poll.ctl: %v\n", err)
		os.Exit(2)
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
	case args[0] == "convert-persons":
		os.Exit(convertPersons(sock, *bbsHome, args[1:]))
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
		usage()
	}
	text := []byte(out)
	if termBig5 {
		text = big5uao.Encode(out)
	}
	os.Stdout.Write(text)
	if err != nil {
		fmt.Fprintf(os.Stderr, "poll.ctl: %v\n", err)
		os.Exit(1)
	}
}

// convertPersons runs store.ConvertPersons on the database of bbsHome,
// by the table of legacy slots person.svc wrote at its import.
func convertPersons(sock, bbsHome string, args []string) int {
	fs := flag.NewFlagSet("convert-persons", flag.ExitOnError)
	dryRun := fs.Bool("dry-run", false, "resolve, but write nothing")
	force := fs.Bool("force", false, "convert even with no table of slots or no person resolved")
	fs.Parse(args)
	if err := svcrpc.Ping(sock); err == nil {
		fmt.Fprintln(os.Stderr, "poll.ctl: stop poll.svc first")
		return 1
	}
	st, err := store.OpenForConvert(store.Path(bbsHome))
	if err != nil {
		fmt.Fprintf(os.Stderr, "poll.ctl: %v\n", err)
		return 1
	}
	defer st.Close()
	// What each slot of .PASSWDS held, as person.svc imported it.
	slots, err := legacyslots.Load(legacyslots.Path(bbsHome))
	if err != nil && !(*force && errors.Is(err, os.ErrNotExist)) {
		fmt.Fprintf(os.Stderr, "poll.ctl: %v (has person.svc imported .PASSWDS?)\n", err)
		return 1
	}
	start := time.Now()
	res, err := st.ConvertPersons(func(usernum int, firstlogin uint32) (uint64, error) {
		id, _ := slots.Person(usernum, firstlogin)
		return uint64(id), nil
	}, *dryRun, *force)
	fmt.Printf("persons %d: resolved %d, unknown %d (kept); rows %d; %s%s\n",
		res.Persons, res.Resolved, res.Unknown, res.Rows, time.Since(start).Round(time.Millisecond),
		map[bool]string{true: " (dry run)"}[*dryRun])
	if err != nil {
		fmt.Fprintf(os.Stderr, "poll.ctl: %v\n", err)
		return 1
	}
	return 0
}
