// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// register.ctl talks to register.svc.
package main

import (
	"cmp"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"bof/lib/svcctl"
	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/service/register/daemon"
	"bof/service/register/disposable"
	"bof/service/register/protocol"
)

var defaultBBSHome = "/home/bbs"

func usage() {
	fmt.Fprintf(os.Stderr, `usage: register.ctl [-bbshome dir] <command> [args]

commands:
  `+svcctl.CommonUsage+`
  status               commands, tickets and counts since the start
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

const callTimeout = 15 * time.Second // a mail is sent before the reply

func main() {
	bbsHome := flag.String("bbshome", cmp.Or(os.Getenv("BBSHOME"), defaultBBSHome), "BBSHOME")
	flag.Usage = usage
	flag.Parse()
	args := flag.Args()
	if len(args) == 0 {
		usage()
	}
	sock := daemon.SocketPath(*bbsHome)
	ask := func(cmd string, kv ...string) (svcmsg.Msg, error) {
		var m svcmsg.Msg
		for i := 0; i < len(kv); i += 2 {
			m.Add(kv[i], kv[i+1])
		}
		return svcrpc.Call(sock, callTimeout, cmd, m)
	}
	var out string
	var m svcmsg.Msg
	var err error
	if code, done := svcctl.Common(svcctl.Options{
		Name: "register.svc", Socket: sock, Args: []string{"-bbshome", *bbsHome},
		Ping: svcrpc.Ping,
	}, args); done {
		os.Exit(code)
	}
	switch {
	case (args[0] == "status" || args[0] == "metrics") && len(args) == 1:
		out, err = svcrpc.Status(sock)
	case args[0] == "policy" && len(args) == 2:
		m, err = ask(protocol.CmdEmailPolicy, "email", args[1])
		out = fmt.Sprintf("contact %v, auto_approve %v", m.Int("contact") == 1, m.Int("auto_approve") == 1)
	case args[0] == "send" && len(args) == 3:
		m, err = ask(protocol.CmdEmailSend, "purpose", args[1], "person_id", "0", "email", args[2])
		out = m.Text("ticket")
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
		m, err = ask(protocol.CmdEmailCheck, "ticket", args[1], "code", args[2])
		out = fmt.Sprintf("%s %d %s", m.Text("purpose"), m.Int("person_id"), m.Text("email"))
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
