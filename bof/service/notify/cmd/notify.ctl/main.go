// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"cmp"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strconv"

	"bof/lib/svcctl"
	"bof/lib/svcrpc"
	"bof/service/notify/client"
	"bof/service/notify/config"
	"bof/service/notify/store"
)

var defaultBBSHome = "/home/bbs"

func main() {
	bbsHome := flag.String("bbshome", cmp.Or(os.Getenv("BBSHOME"), defaultBBSHome), "BBSHOME directory")
	socket := flag.String("socket", "", "unix socket path")
	flag.Parse()

	args := flag.Args()
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: notify.ctl status | unread <uid> | list <uid> | purge <uid>\n  "+svcctl.CommonUsage)
		os.Exit(2)
	}
	sock := cmp.Or(*socket, config.SocketPath(*bbsHome))
	c := client.New(sock)
	if code, done := svcctl.Common(svcctl.Options{Name: "notify.svc", Socket: sock, Ping: svcrpc.Ping}, args); done {
		os.Exit(code)
	}
	switch args[0] {
	case "status":
		text, err := svcrpc.Status(sock)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Print(text)
	case "unread":
		if len(args) < 2 {
			os.Exit(2)
		}
		uid, _ := strconv.ParseUint(args[1], 10, 32)
		r, m, err := c.UnreadCount(uint32(uid))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("replies=%d mentions=%d\n", r, m)
	case "list":
		if len(args) < 2 {
			os.Exit(2)
		}
		uid, _ := strconv.ParseUint(args[1], 10, 32)
		items, err := c.List(uint32(uid), store.KindAll, false, 0, 50)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		_ = json.NewEncoder(os.Stdout).Encode(items)
	case "purge":
		if len(args) < 2 {
			os.Exit(2)
		}
		uid, _ := strconv.ParseUint(args[1], 10, 32)
		n, err := c.PurgePerson(uint32(uid))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("purged=%d\n", n)
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n", args[0])
		os.Exit(2)
	}
}
