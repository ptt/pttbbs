// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// bof.ctl controls bof.svc.
package main

import (
	"flag"
	"fmt"
	"os"

	"bof/service/bof/rpc"
	"bof/lib/svcctl"
)

var defaultBBSHome = "/home/bbs"

func ping(sock string) error {
	_, err := rpc.Ask(sock, "PING")
	return err
}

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
	opts := svcctl.Options{Name: "bof.svc", Socket: *sock, Ping: ping}
	var err error
	switch flag.Arg(0) {
	case "ping":
		if err = ping(*sock); err == nil {
			fmt.Println("OK")
		}
	case "status":
		var s string
		if s, err = rpc.Ask(*sock, "STATUS"); err == nil {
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
