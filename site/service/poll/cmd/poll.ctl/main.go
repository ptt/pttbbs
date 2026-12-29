// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// poll.ctl talks to poll.svc: restart, stop, ping, metrics, a look at the
// polls (of all boards, of a board, or one), and backups.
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
	"text/tabwriter"
	"time"

	"bof-site/big5uao"
	"bof-site/service/person/legacyslots"
	"bof/service/poll/daemon"
	"bof/service/poll/store"
	"bof-site/term"
	"bof/lib/svcctl"
)

var defaultBBSHome = "/home/bbs"

func usage() {
	fmt.Fprintf(os.Stderr, `usage: poll.ctl [-bbshome dir] [-encoding auto|utf-8|big5] <command> [args]

commands:
  ping                 checks that poll.svc answers
  `+svcctl.Usage+`
  `+svcctl.StopUsage+`
  metrics              counts and times of the requests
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

func call(sock, hdr string) ([]byte, error) { return callWait(sock, hdr, 10*time.Second) }

func callWait(sock, hdr string, wait time.Duration) ([]byte, error) {
	c, err := net.DialTimeout("unix", sock, time.Second)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(wait))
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

// table formats the lines of LIST_POLLS, with local times.
func table(out []byte) []byte {
	var b strings.Builder
	w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tBID\tBOARD\tSTATUS\tFLAGS\tPUBLISHED\tCLOSE_AT\tCLOSED\tVOTERS\tPOST\tTITLE")
	for _, line := range strings.Split(strings.TrimSuffix(string(out), "\n"), "\n") {
		f := strings.SplitN(line, "\t", 11)
		if len(f) != 11 {
			continue
		}
		for _, i := range []int{5, 6, 7} {
			if v, err := strconv.ParseInt(f[i], 10, 64); err == nil && v > 0 {
				f[i] = time.Unix(v, 0).Format("2006-01-02 15:04")
			} else {
				f[i] = "-"
			}
		}
		fmt.Fprintln(w, strings.Join(f, "\t"))
	}
	w.Flush()
	return []byte(b.String())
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
		Ping: func(sock string) error {
			_, err := call(sock, "PING\n")
			return err
		},
	}
	var out []byte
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
	case (args[0] == "running" || args[0] == "all") && len(args) == 1:
		mode := map[string]string{"running": "open", "all": "all"}[args[0]]
		if out, err = call(sock, "LIST_POLLS "+mode+"\n"); err == nil {
			out = table(out)
		}
	case args[0] == "list" && len(args) == 2:
		out, err = call(sock, fmt.Sprintf("GET_POLLS %s 0\n", args[1]))
	case args[0] == "show" && len(args) == 2:
		out, err = call(sock, fmt.Sprintf("GET_POLL_RESULTS %s\n", args[1]))
	case args[0] == "due" && len(args) == 1:
		out, err = call(sock, "LIST_DUE_REPORTS\n")
	case args[0] == "backup" && len(args) <= 2:
		var dir string
		if dir, err = backup(sock, strings.Join(args[1:], "")); err == nil {
			out = []byte(dir + "\n")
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
	if termBig5 {
		out = big5uao.Encode(string(out))
	}
	os.Stdout.Write(out)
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
	if _, err := call(sock, "PING\n"); err == nil {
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
