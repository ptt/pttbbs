// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package ctl implements stash.ctl with optional site commands.
package ctl

import (
	"flag"
	"fmt"
	"os"
	"strconv"

	"bof/lib/svcctl"
	"bof/lib/svcrpc"
	"bof/service/stash/client"
	"bof/service/stash/daemon"
)

// Hooks add site-specific commands to stash.ctl.
type Hooks struct {
	Output   *svcctl.OutputHook
	Commands []svcctl.Command
}

var builtinCommands = []string{"ping", "stop", "restart", "status", "get", "put", "del", "list", "ls-root", "purge"}

// Main runs stash.ctl.
func Main(defaultHome string, h Hooks) {
	if err := svcctl.CheckCommands(builtinCommands, h.Commands); err != nil {
		Fatalf("%v", err)
	}
	bbsHome := flag.String("bbshome", os.Getenv("BBSHOME"), "BBSHOME")
	sock := flag.String("sock", "", "socket path")
	encoding := h.Output.RegisterFlag(flag.CommandLine)
	flag.Parse()
	tty, err := h.Output.Open(encoding)
	if err != nil {
		Fatalf("%v", err)
	}
	if *bbsHome == "" {
		*bbsHome = defaultHome
	}
	if *sock == "" {
		*sock = daemon.SocketPath(*bbsHome)
	}
	c := client.New(*sock)
	args := flag.Args()
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "usage: stash.ctl <status|get|put|del|list|ls-root|purge"+svcctl.CommandNames(h.Commands)+"> ...\n  "+svcctl.CommonUsage)
		os.Exit(2)
	}
	if code, done := svcctl.Common(svcctl.Options{Name: "stash.svc", Socket: *sock, Ping: svcrpc.Ping}, args); done {
		os.Exit(code)
	}
	switch args[0] {
	case "status":
		text, err := svcrpc.Status(*sock)
		if err != nil {
			Fatalf("%v", err)
		}
		fmt.Print(text)
	case "get":
		if len(args) != 3 {
			Fatalf("usage: stash.ctl get <root> <name>")
		}
		item, found, err := c.Get(args[1], args[2])
		if err != nil {
			Fatalf("%v", err)
		}
		if !found {
			os.Exit(1)
		}
		tty.Write(os.Stdout, string(item.Value)+"\n")
	case "put":
		if len(args) < 4 || len(args) > 5 {
			Fatalf("usage: stash.ctl put <root> <name> <value> [ttl_sec]")
		}
		var ttl int64
		if len(args) == 5 {
			var err error
			ttl, err = strconv.ParseInt(args[4], 10, 64)
			if err != nil {
				Fatalf("bad ttl: %v", err)
			}
		}
		item, err := c.Put(args[1], args[2], []byte(tty.Text([]byte(args[3]))), ttl, nil)
		if err != nil {
			Fatalf("%v", err)
		}
		fmt.Printf("%s updated=%d size=%d\n", item.Name, item.Updated, item.Size)
	case "del":
		if len(args) != 3 {
			Fatalf("usage: stash.ctl del <root> <name>")
		}
		deleted, err := c.Delete(args[1], args[2])
		if err != nil {
			Fatalf("%v", err)
		}
		fmt.Printf("deleted=%v\n", deleted)
	case "list":
		if len(args) < 2 || len(args) > 4 {
			Fatalf("usage: stash.ctl list <root> [prefix] [limit]")
		}
		prefix := ""
		limit := 50
		if len(args) >= 3 {
			prefix = args[2]
		}
		if len(args) == 4 {
			var err error
			limit, err = strconv.Atoi(args[3])
			if err != nil {
				Fatalf("bad limit: %v", err)
			}
		}
		items, next, err := c.List(args[1], prefix, "", limit, false)
		if err != nil {
			Fatalf("%v", err)
		}
		for _, it := range items {
			fmt.Printf("%s\tsize=%d\tupdated=%d\texpires=%d\n", it.Name, it.Size, it.Updated, it.Expires)
		}
		if next != "" {
			fmt.Printf("next_cursor=%s\n", next)
		}
	case "ls-root":
		if len(args) > 3 {
			Fatalf("usage: stash.ctl ls-root [prefix] [limit]")
		}
		prefix := ""
		limit := 50
		if len(args) >= 2 {
			prefix = args[1]
		}
		if len(args) == 3 {
			var err error
			limit, err = strconv.Atoi(args[2])
			if err != nil {
				Fatalf("bad limit: %v", err)
			}
		}
		roots, next, err := c.ListRoots(prefix, "", limit)
		if err != nil {
			Fatalf("%v", err)
		}
		for _, r := range roots {
			fmt.Printf("%s\tcount=%d\tbytes=%d\n", r.Root, r.Count, r.Bytes)
		}
		if next != "" {
			fmt.Printf("next_cursor=%s\n", next)
		}
	case "purge":
		if len(args) != 2 {
			Fatalf("usage: stash.ctl purge <root>")
		}
		n, err := c.Purge(args[1])
		if err != nil {
			Fatalf("%v", err)
		}
		fmt.Printf("removed=%d\n", n)
	default:
		if cmd, ok := svcctl.FindCommand(h.Commands, args[0]); ok {
			os.Exit(cmd.Run(svcctl.CommandContext{BBSHome: *bbsHome, Socket: *sock, Out: tty}, args[1:]))
		}
		Fatalf("unknown command: %s", args[0])
	}
}

// Fatalf prints a stash.ctl error to stderr and exits 1.
func Fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "stash.ctl: "+format+"\n", args...)
	os.Exit(1)
}
