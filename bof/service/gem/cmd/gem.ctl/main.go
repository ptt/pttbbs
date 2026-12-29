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
	"bof/service/gem/config"
)

var defaultBBSHome = "/home/bbs"

func main() {
	bbsHome := cmp.Or(os.Getenv("BBSHOME"), defaultBBSHome)
	socket := flag.String("socket", config.Socket(bbsHome), "UNIX socket of gem.svc")
	flag.Parse()
	args := flag.Args()
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: gem.ctl [-socket path] <status|"+svcctl.CommonUsage+">")
		os.Exit(2)
	}
	if code, done := svcctl.Common(svcctl.Options{Name: "gem.svc", Socket: *socket, Ping: svcrpc.Ping}, args); done {
		os.Exit(code)
	}
	if args[0] == "status" || args[0] == "metrics" {
		text, err := svcrpc.Status(*socket)
		if err != nil {
			fmt.Fprintf(os.Stderr, "gem.ctl: %v\n", err)
			os.Exit(1)
		}
		fmt.Print(text)
		return
	}
	fmt.Fprintf(os.Stderr, "gem.ctl: unknown command %q\n", args[0])
	os.Exit(2)
}
