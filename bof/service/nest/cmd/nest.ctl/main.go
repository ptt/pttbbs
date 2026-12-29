// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"cmp"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"bof/lib/svcctl"
	"bof/lib/svcrpc"
)

var defaultBBSHome = "/home/bbs"

func main() {
	bbsHome := flag.String("bbshome", "", "BBSHOME (default: $BBSHOME, else as built)")
	socket := flag.String("socket", "", "UNIX socket of nest.svc")
	flag.Parse()
	home := cmp.Or(*bbsHome, os.Getenv("BBSHOME"), defaultBBSHome)
	sock := cmp.Or(*socket, filepath.Join(home, "run", "nest.svc.sock"))
	args := flag.Args()
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: nest.ctl [-bbshome dir] [-socket path] <status|"+svcctl.CommonUsage+">")
		os.Exit(2)
	}
	if code, done := svcctl.Common(svcctl.Options{Name: "nest.svc", Socket: sock, Ping: svcrpc.Ping}, args); done {
		os.Exit(code)
	}
	if args[0] == "status" || args[0] == "metrics" {
		text, err := svcrpc.Status(sock)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nest.ctl: %v\n", err)
			os.Exit(1)
		}
		fmt.Print(text)
		return
	}
	fmt.Fprintf(os.Stderr, "nest.ctl: unknown command %q\n", args[0])
	os.Exit(2)
}
