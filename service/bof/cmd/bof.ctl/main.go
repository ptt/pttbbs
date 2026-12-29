// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// bof.ctl controls bof.svc.
package main

import (
	"flag"
	"fmt"
	"os"

	"bof/lib/svcctl"
	"bof/lib/svcrpc"
	"bof/service/bof/rpc"
)

var defaultBBSHome = "/home/bbs"

func main() { svcctl.Exit(run()) }

func run() int {
	sock := flag.String("socket", rpc.SocketPath(defaultBBSHome), "socket of bof.svc")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: bof.ctl [-socket path] <command>\n\n"+
			"  ping     Check that bof.svc answers\n"+
			"  status   Show the commands done, and their times\n"+
			"  %s\n  %s\n", svcctl.Usage, svcctl.StopUsage)
	}
	flag.Parse()
	opts := svcctl.Options{Name: "bof.svc", Socket: *sock, Ping: svcrpc.Ping}
	var err error
	switch flag.Arg(0) {
	case "ping":
		if err = svcrpc.Ping(*sock); err == nil {
			fmt.Println("OK")
		}
	case "status":
		var s string
		if s, err = svcrpc.Status(*sock); err == nil {
			fmt.Print(s)
		}
	case "restart":
		return svcctl.Main(opts, flag.Args()[1:])
	case "stop":
		return svcctl.StopMain(opts, flag.Args()[1:])
	default:
		flag.Usage()
		return 1
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "bof.ctl: %v\n", err)
		return 1
	}
	return 0
}
