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

	"bof-site/cbbs"
	"bof/service/register/daemon"
	"bof/service/register/disposable"
	"bof/lib/svcctl"
)

func usage() {
	fmt.Fprintf(os.Stderr, `usage: register.ctl [-bbshome dir] <command> [args]

commands:
  ping                 checks that register.svc answers
  `+svcctl.Usage+`
  metrics              tickets and counts since the start
  send <purpose> <email>
                       mails a code (purpose: register, contact, verify, unlock, confirm)
                       and prints the ticket
  check <ticket> <code>
                       checks a code
  policy <email>       tells whether it may be a contact email and whether it
                       approves the account (etc/email/contact,
                       etc/email/auto_approve)
  update-disposable [-n] [-force] [-url URL]...
                       fetches the lists of disposable email domains (the
                       public one by default) into etc/disposable_domains,
                       with etc/disposable_domains.local and less
                       etc/disposable_domains.allow; for cron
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
	case args[0] == "policy" && len(args) == 2:
		out, err = call(sock, fmt.Sprintf("EMAIL_POLICY %d\n", len(args[1])), args[1])
		if err == nil {
			var c, a int
			fmt.Sscanf(out, "%d %d", &c, &a)
			out = fmt.Sprintf("contact %v, auto_approve %v", c == 1, a == 1)
		}
	case args[0] == "send" && len(args) == 3:
		out, err = call(sock, fmt.Sprintf("EMAIL_SEND %s 0 - %d\n", args[1], len(args[2])), args[2])
	case args[0] == "update-disposable":
		fs := flag.NewFlagSet("update-disposable", flag.ExitOnError)
		dry := fs.Bool("n", false, "dry run: fetch and count, write nothing")
		force := fs.Bool("force", false, "take a list less than half the size of the one now")
		var urls urlList
		fs.Var(&urls, "url", "a list to fetch (more than once for more; default: the public list)")
		fs.Parse(args[1:])
		if len(urls) == 0 {
			urls = disposable.DefaultURLs
		}
		old, n, uerr := disposable.Update(*bbsHome, urls, *force, *dry)
		if uerr != nil {
			err = uerr
		} else {
			out = fmt.Sprintf("%s: %d domains (was %d)", disposable.Path(*bbsHome), n, old)
		}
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

type urlList []string

func (u *urlList) String() string     { return strings.Join(*u, ",") }
func (u *urlList) Set(v string) error { *u = append(*u, v); return nil }
