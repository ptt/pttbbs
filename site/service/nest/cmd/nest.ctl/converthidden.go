// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

// nest.ctl convert-hidden: the online conversion of posts hidden before
// dbe073bd7 (BBS_CONVERT_HIDDEN_POSTS), run in nest.svc.

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

const convertHiddenUsage = "Usage: nest.ctl convert-hidden [start|stop|status] [--dry-run] [--wait] [--list]"

// hiddenStatus is the reply of BBS_CONVERT_HIDDEN_POSTS status.
type hiddenStatus struct {
	state                                       string
	dryRun                                      bool
	scanned, hidden, converted, skipped, failed int
	started, finished                           int64
	listed, errors                              int
	lines                                       []string // listed posts, then errors
}

func parseHiddenStatus(resp string, payload []byte) (*hiddenStatus, error) {
	f := strings.Fields(resp)
	if len(f) < 12 || f[0] != "OK" {
		return nil, fmt.Errorf("%s", resp)
	}
	n := make([]int64, 10)
	for i := range n {
		n[i], _ = strconv.ParseInt(f[i+2], 10, 64)
	}
	st := &hiddenStatus{state: f[1], dryRun: n[0] == 1,
		scanned: int(n[1]), hidden: int(n[2]), converted: int(n[3]), skipped: int(n[4]), failed: int(n[5]),
		started: n[6], finished: n[7], listed: int(n[8]), errors: int(n[9])}
	if s := strings.TrimRight(string(payload), "\n"); s != "" {
		st.lines = strings.Split(s, "\n")
	}
	return st, nil
}

func (st *hiddenStatus) print(w io.Writer) {
	what := "converted"
	if st.dryRun {
		what = "to convert (dry run)"
	}
	fmt.Fprintf(w, "%s: scanned %d posts, %d hidden, %d %s, %d skipped (community locked), %d failed\n",
		st.state, st.scanned, st.hidden, st.converted, what, st.skipped, st.failed)
	if st.started > 0 {
		fmt.Fprintf(w, "started %s", time.Unix(st.started, 0).Format(time.DateTime))
		if st.finished > 0 {
			fmt.Fprintf(w, ", finished %s", time.Unix(st.finished, 0).Format(time.DateTime))
		}
		fmt.Fprintln(w)
	}
}

// printLines prints the posts in st.lines (from index from of the run)
// and, with errors, the errors after them.
func (st *hiddenStatus) printLines(w io.Writer, from int, errors bool) {
	posts := min(len(st.lines), max(st.listed-from, 0))
	for _, l := range st.lines[:posts] {
		fmt.Fprintln(w, toTerm(l))
	}
	if errors {
		for _, l := range st.lines[posts:] {
			fmt.Fprintln(w, "error: "+toTerm(l))
		}
	}
}

func hiddenStatusFrom(from int) (*hiddenStatus, error) {
	resp, payload, err := sendCmd(fmt.Sprintf("BBS_CONVERT_HIDDEN_POSTS status %d\n", from), nil)
	if err != nil {
		return nil, err
	}
	return parseHiddenStatus(resp, payload)
}

func convertHidden(args []string) int {
	return runConvertHidden(args, os.Stdout, 2*time.Second)
}

func runConvertHidden(args []string, stdout io.Writer, poll time.Duration) int {
	fset := flag.NewFlagSet("convert-hidden", flag.ContinueOnError)
	fset.Usage = func() {
		fmt.Fprintln(fset.Output(), convertHiddenUsage)
		fmt.Fprintln(fset.Output(), "  Converts, in nest.svc while it serves, the posts hidden (locked) before")
		fmt.Fprintln(fset.Output(), "  their text was kept in the history. stop and start again resume.")
		fset.PrintDefaults()
	}
	dry := fset.Bool("dry-run", false, "only list the posts to convert (implies --wait)")
	wait := fset.Bool("wait", false, "wait until it ends, printing the progress")
	list := fset.Bool("list", false, "print the posts converted (or found) and the errors")
	pos, opts := splitOpts(args)
	var flags []string
	for o := range opts {
		flags = append(flags, "-"+strings.TrimLeft(o, "-"))
	}
	if err := fset.Parse(flags); err != nil || len(pos) > 1 {
		return 2
	}
	sub := "status"
	if len(pos) == 1 {
		sub = pos[0]
	}
	switch sub {
	case "start":
		d := "0"
		if *dry {
			d = "1"
		}
		resp, _, err := sendCmd("BBS_CONVERT_HIDDEN_POSTS start "+d+"\n", nil)
		if err != nil {
			return fail("convert-hidden: %v", err)
		}
		if !strings.HasPrefix(resp, "OK") {
			return fail("convert-hidden: %s", resp)
		}
		if !*dry && !*wait {
			fmt.Fprintln(stdout, "started; see nest.ctl convert-hidden status")
			return 0
		}
		return waitConvertHidden(stdout, poll, *dry || *list)
	case "stop":
		resp, _, err := sendCmd("BBS_CONVERT_HIDDEN_POSTS stop\n", nil)
		if err != nil {
			return fail("convert-hidden: %v", err)
		}
		if !strings.HasPrefix(resp, "OK") {
			return fail("convert-hidden: %s", resp)
		}
		fmt.Fprintln(stdout, strings.TrimSpace(strings.TrimPrefix(resp, "OK")))
	case "status":
		if *wait {
			return waitConvertHidden(stdout, poll, *list)
		}
		st, err := hiddenStatusFrom(0)
		if err != nil {
			return fail("convert-hidden: %v", err)
		}
		st.print(stdout)
		if *list {
			st.printLines(stdout, 0, true)
		}
	default:
		fset.Usage()
		return 2
	}
	return 0
}

// waitConvertHidden polls the status until the run ends.
func waitConvertHidden(stdout io.Writer, poll time.Duration, list bool) int {
	printed := 0
	var last time.Time
	for ; ; time.Sleep(poll) {
		st, err := hiddenStatusFrom(printed)
		if err != nil {
			return fail("convert-hidden: %v", err)
		}
		running := st.state == "running" || st.state == "stopping"
		if list {
			st.printLines(stdout, printed, !running)
			printed = st.listed
		}
		if !running {
			st.print(stdout)
			if st.state == "failed" {
				return 1
			}
			return 0
		}
		if time.Since(last) >= 30*time.Second {
			st.print(stdout)
			last = time.Now()
		}
	}
}
