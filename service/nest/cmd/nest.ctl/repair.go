// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	nestproto "bof/service/nest/protocol"
)

// repair: nest.ctl repair [-n] [-comments] [-community A,B] [-strip-nul]
// [-match RE] [-filter CMD], done by nest.svc (REPAIR).
func repair(args []string) int {
	fs := flag.NewFlagSet("repair", flag.ContinueOnError)
	dry := fs.Bool("n", false, "only count what would change")
	comments := fs.Bool("comments", false, "the comments too")
	communities := fs.String("community", "", "only these `boards` (comma separated)")
	stripNUL := fs.Bool("strip-nul", false, "drop the NUL bytes of the texts")
	match := fs.String("match", "", "only texts matching this `regexp` (Go syntax)")
	filter := fs.String("filter", "", "a filter `command` (sh -c; the protocol of gem's RUNBOOK, texts in UTF-8)")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || (!*stripNUL && *filter == "") {
		fmt.Fprintln(os.Stderr, "Usage: nest.ctl repair [-n] [-comments] [-community A,B] [-strip-nul] [-match RE] [-filter CMD]")
		return 2
	}
	var names []string
	if *communities != "" {
		for _, c := range strings.Split(*communities, ",") {
			names = append(names, strings.TrimSpace(c))
		}
	}
	return runRepair("repair", nestproto.CmdRepair, "dry", *dry, "comments", *comments, "strip_nul", *stripNUL, "match", *match,
		"filter", *filter, "community_name", names)
}

func runRepair(name, cmd string, kv ...any) int {
	start := time.Now()
	m, err := ask(cmd, kv...)
	if err != nil {
		return fail("%s failed: %v", name, err)
	}
	fmt.Printf("%s (%v)\n", m.Text("text"), time.Since(start).Round(time.Second))
	return 0
}

// repairNames: nest.ctl repair-names [-n] [-comments], done by nest.svc
// (REPAIR_NAMES).
func repairNames(args []string) int {
	fs := flag.NewFlagSet("repair-names", flag.ContinueOnError)
	dry := fs.Bool("n", false, "only count what would change")
	comments := fs.Bool("comments", false, "scan every comment too (slow)")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "Usage: nest.ctl repair-names [-n] [-comments]")
		return 2
	}
	return runRepair("repair-names", nestproto.CmdRepairNames, "dry", *dry, "comments", *comments)
}
