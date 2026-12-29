// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// readmark.ctl manages the read marks: talks to readmark.svc, and reads
// its backups.
package main

import (
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"bof-site/siteconst"
	"bof/lib/svcctl"
	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/service/readmark/daemon"
	"bof/service/readmark/marks"
	"bof/service/readmark/protocol"
	"bof/siteapi"
)

var defaultBBSHome = "/home/bbs"

func usage() {
	fmt.Fprintf(os.Stderr, `usage: readmark.ctl [-bbshome dir] <command> [args]

commands:
  `+svcctl.CommonUsage+`
  status               counts and times of the requests, Pebble's metrics
  dump <userid>        prints the read marks of userid (from readmark.svc)
  delete <userid>      drops the read marks of userid
  rename <from> <to>   moves the read marks of from to to (an account renamed)
  backup [name]        Pebble checkpoint under db/readmark.db/backup/
  daily-backup [flags] [name]
                       for cron: checkpoint, copy, verify, prune
                       ([backup] of etc/readmark.svc.conf; -h)
  verify-backup <dir>  checks a backup read only
  extract-backup <userid> <dir> | -list <dir>
                       prints the read marks of userid in a backup (as dump);
                       -list lists the people
`)
	os.Exit(2)
}

func main() {
	siteapi.SiteLimits = siteconst.Limits()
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
	c := client{sock: daemon.SocketPath(*bbsHome)}
	var err error
	if code, done := svcctl.Common(svcctl.Options{
		Name:   "readmark.svc",
		Socket: c.sock,
		Args:   []string{"-bbshome", *bbsHome},
		Ping:   svcrpc.Ping,
	}, args); done {
		os.Exit(code)
	}
	switch args[0] {
	case "status", "metrics":
		var text string
		if text, err = svcrpc.Status(c.sock); err == nil {
			fmt.Print(text)
		}
	case "dump":
		if len(args) != 2 {
			usage()
		}
		err = dump(c, args[1])
	case "delete":
		if len(args) != 2 {
			usage()
		}
		_, err = c.call(protocol.CmdBBSDeleteReadMarks, "name", args[1])
	case "rename":
		if len(args) != 3 {
			usage()
		}
		_, err = c.call(protocol.CmdBBSRenameReadMarks, "name", args[1], "new_name", args[2])
	case "backup":
		if len(args) > 2 {
			usage()
		}
		var dir string
		if dir, err = c.backup(strings.Join(args[1:], "")); err == nil {
			fmt.Println(dir)
		}
	case "daily-backup":
		os.Exit(dailyBackup(c, *bbsHome, args[1:]))
	case "extract-backup":
		err = extractBackup(args[1:])
	case "verify-backup":
		if len(args) != 2 {
			usage()
		}
		var ok bool
		if ok, err = verifyBackup(args[1]); err == nil && !ok {
			fmt.Println("PROBLEMS FOUND")
			os.Exit(1)
		} else if err == nil {
			fmt.Println("OK")
		}
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "readmark.ctl: %v\n", err)
		os.Exit(1)
	}
}

type client struct{ sock string }

// callTimeout is long for BACKUP: it links the tables but copies the WAL.
const callTimeout = 5 * time.Minute

// call sends a command with the fields kv: keys and their values.
func (c client) call(cmd string, kv ...string) (svcmsg.Msg, error) {
	var m svcmsg.Msg
	for i := 0; i < len(kv); i += 2 {
		m.Add(kv[i], kv[i+1])
	}
	return svcrpc.Call(c.sock, callTimeout, cmd, m)
}

func fmtTime(t uint32) string {
	if t == 0 {
		return "-"
	}
	return time.Unix(int64(t), 0).Format("2006-01-02 15:04:05")
}

func dump(c client, id string) error {
	m, err := c.call(protocol.CmdBBSGetReadMarks, "name", id)
	if err != nil {
		return err
	}
	p, _ := m.Get("marks")
	boards, err := marks.Decode(p)
	if err != nil {
		return err
	}
	printBoards(boards)
	return nil
}

// printBoards prints boards by bid, as dump does.
func printBoards(boards []marks.Board) {
	sort.Slice(boards, func(i, j int) bool { return boards[i].BID < boards[j].BID })
	for _, b := range boards {
		fmt.Printf("board %d: w=%s reset=%s ranges=%d recent=%d toggles=%d\n",
			b.BID, fmtTime(b.W), fmtTime(b.Reset), len(b.Ranges), len(b.Recent), len(b.Toggles))
		for _, r := range b.Ranges {
			fmt.Printf("  [%s, %s] seen %s\n", fmtTime(r.Lo), fmtTime(r.Hi), fmtTime(r.Seen))
		}
		for _, g := range b.Toggles {
			fmt.Printf("  %s unread=%v at %s\n", fmtTime(g.Create), g.Unread, fmtTime(g.At))
		}
	}
}
