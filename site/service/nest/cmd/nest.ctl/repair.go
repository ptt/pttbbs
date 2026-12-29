// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"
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
	spec := map[string]any{"comments": *comments, "strip_nul": *stripNUL, "match": *match, "filter": *filter}
	if *communities != "" {
		var names []string
		for _, c := range strings.Split(*communities, ",") {
			names = append(names, strings.TrimSpace(c))
		}
		spec["communities"] = names
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		return fail("repair failed: %v", err)
	}
	d := "0"
	if *dry {
		d = "1"
	}
	start := time.Now()
	resp, _, err := sendCmd(fmt.Sprintf("REPAIR %s %d\n", d, len(raw)), raw)
	if err != nil {
		return fail("repair failed: %v", err)
	}
	if !strings.HasPrefix(resp, "OK") {
		return fail("repair failed: %s", resp)
	}
	fmt.Printf("%s (%v)\n", strings.TrimPrefix(resp, "OK "), time.Since(start).Round(time.Second))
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
	b := func(v bool) int {
		if v {
			return 1
		}
		return 0
	}
	start := time.Now()
	resp, _, err := sendCmd(fmt.Sprintf("REPAIR_NAMES %d %d\n", b(*dry), b(*comments)), nil)
	if err != nil {
		return fail("repair-names failed: %v", err)
	}
	if !strings.HasPrefix(resp, "OK") {
		return fail("repair-names failed: %s", resp)
	}
	fmt.Printf("%s (%v)\n", strings.TrimPrefix(resp, "OK "), time.Since(start).Round(time.Second))
	return 0
}
