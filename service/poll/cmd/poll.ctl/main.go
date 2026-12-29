// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// poll.ctl talks to poll.svc: restart, stop, ping, status, a look at the
// polls (of all boards, of a board, or one), and backups.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"bof-site/legacyslots"
	"bof-site/term"
	"bof/lib/svcctl"
	"bof/lib/svcrpc"
	"bof/service/poll/ctl"
	"bof/service/poll/store"
)

var defaultBBSHome = "/home/bbs"

func main() {
	ctl.Main(defaultBBSHome, ctl.Hooks{
		Output: term.OutputHook(false, `
Texts are kept in UTF-8 and printed in Big5 on Big5 terminals; the byte
counts in show stay those of UTF-8.
`),
		Commands: []svcctl.Command{{
			Name: "convert-persons",
			Usage: `  convert-persons [-dry-run] [-force]
                       rewrites the persons of an old database (packed
                       user_t) to person IDs; poll.svc stopped, after person.svc imported`,
			Run: func(ctx svcctl.CommandContext, args []string) int {
				return convertPersons(ctx.Socket, ctx.BBSHome, args)
			},
		}},
	})
}

// convertPersons runs store.ConvertPersons on the database of bbsHome,
// by the table of legacy slots person.svc wrote at its import.
func convertPersons(sock, bbsHome string, args []string) int {
	fs := flag.NewFlagSet("convert-persons", flag.ExitOnError)
	dryRun := fs.Bool("dry-run", false, "resolve, but write nothing")
	force := fs.Bool("force", false, "convert even with no table of slots or no person resolved")
	fs.Parse(args)
	if err := svcrpc.Ping(sock); err == nil {
		fmt.Fprintln(os.Stderr, "poll.ctl: stop poll.svc first")
		return 1
	}
	st, err := store.OpenForConvert(store.Path(bbsHome))
	if err != nil {
		fmt.Fprintf(os.Stderr, "poll.ctl: %v\n", err)
		return 1
	}
	defer st.Close()
	// What each slot of .PASSWDS held, as person.svc imported it.
	slots, err := legacyslots.Load(legacyslots.Path(bbsHome))
	if err != nil && !(*force && errors.Is(err, os.ErrNotExist)) {
		fmt.Fprintf(os.Stderr, "poll.ctl: %v (has person.svc imported .PASSWDS?)\n", err)
		return 1
	}
	start := time.Now()
	res, err := st.ConvertPersons(func(usernum int, firstlogin uint32) (uint64, error) {
		id, _ := slots.Person(usernum, firstlogin)
		return uint64(id), nil
	}, *dryRun, *force)
	fmt.Printf("persons %d: resolved %d, unknown %d (kept); rows %d; %s%s\n",
		res.Persons, res.Resolved, res.Unknown, res.Rows, time.Since(start).Round(time.Millisecond),
		map[bool]string{true: " (dry run)"}[*dryRun])
	if err != nil {
		fmt.Fprintf(os.Stderr, "poll.ctl: %v\n", err)
		return 1
	}
	return 0
}
