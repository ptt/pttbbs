// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"cmp"
	"flag"
	"fmt"
	"os"

	"bof/lib/svcctl"
	"bof/lib/svcrpc"
	"bof/service/person/daemon"
)

var defaultBBSHome = "/home/bbs"

func main() {
	bbsHome := flag.String("bbshome", "", "BBSHOME (default: $BBSHOME, else as built)")
	flag.Parse()
	home := cmp.Or(*bbsHome, os.Getenv("BBSHOME"), defaultBBSHome)
	args := flag.Args()
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: person.ctl [-bbshome dir] <status|"+svcctl.CommonUsage+">")
		os.Exit(2)
	}
	sock := daemon.SocketPath(home)
	if code, done := svcctl.Common(svcctl.Options{Name: "person.svc", Socket: sock, Args: []string{"-bbshome", home}, Ping: svcrpc.Ping}, args); done {
		os.Exit(code)
	}
	if args[0] == "status" || args[0] == "metrics" {
		text, err := svcrpc.Status(sock)
		if err != nil {
			fmt.Fprintf(os.Stderr, "person.ctl: %v\n", err)
			os.Exit(1)
		}
		fmt.Print(text)
		return
	}
	fmt.Fprintf(os.Stderr, "person.ctl: unknown command %q\n", args[0])
	os.Exit(2)
}
