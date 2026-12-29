// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// readmark.ctl manages the read marks: talks to readmark.svc, and reads
// its backups.
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"bof/service/readmark/daemon"
	"bof/service/readmark/marks"
	"bof/lib/svcctl"
)

var defaultBBSHome = "/home/bbs"

func usage() {
	fmt.Fprintf(os.Stderr, `usage: readmark.ctl [-bbshome dir] <command> [args]

commands:
  ping                 checks that readmark.svc answers
  `+svcctl.Usage+`
  metrics              counts and times of the requests, Pebble's metrics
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
	switch args[0] {
	case "restart":
		os.Exit(svcctl.Main(svcctl.Options{
			Name:   "readmark.svc",
			Socket: c.sock,
			Args:   []string{"-bbshome", *bbsHome},
			Ping: func(sock string) error {
				_, err := client{sock: sock}.call("PING\n", nil)
				return err
			},
		}, args[1:]))
	case "metrics":
		var out []byte
		if out, err = c.call("METRICS\n", nil); err == nil {
			os.Stdout.Write(out)
		}
	case "ping":
		_, err = c.call("PING\n", nil)
		if err == nil {
			fmt.Println("OK")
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
		_, err = c.call(fmt.Sprintf("DELETE %s\n", args[1]), nil)
	case "rename":
		if len(args) != 3 {
			usage()
		}
		_, err = c.call(fmt.Sprintf("RENAME %s %s\n", args[1], args[2]), nil)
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

func (c client) call(hdr string, payload []byte) ([]byte, error) {
	return c.callWait(hdr, payload, 30*time.Second)
}

func (c client) callWait(hdr string, payload []byte, wait time.Duration) ([]byte, error) {
	conn, err := net.DialTimeout("unix", c.sock, 3*time.Second)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(wait))
	if _, err := io.WriteString(conn, hdr); err != nil {
		return nil, err
	}
	if _, err := conn.Write(payload); err != nil {
		return nil, err
	}
	r := bufio.NewReader(conn)
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	f := strings.Fields(line)
	if len(f) != 2 || f[0] != "OK" {
		return nil, errors.New(strings.TrimSpace(line))
	}
	n, err := strconv.Atoi(f[1])
	if err != nil {
		return nil, err
	}
	buf := make([]byte, n)
	_, err = io.ReadFull(r, buf)
	return buf, err
}

func fmtTime(t uint32) string {
	if t == 0 {
		return "-"
	}
	return time.Unix(int64(t), 0).Format("2006-01-02 15:04:05")
}

func dump(c client, id string) error {
	p, err := c.call(fmt.Sprintf("LOAD %s 0\n", id), nil)
	if err != nil {
		return err
	}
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
