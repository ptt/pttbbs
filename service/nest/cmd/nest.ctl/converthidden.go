// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

// nest.ctl upgrade-hidden: the online conversion of posts hidden before
// dbe073bd7 (BBS_CONVERT_HIDDEN_POSTS), run in nest.svc.

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"bof/lib/svcmsg"
	"bof/service/nest/client"
	"bof/service/nest/protocol"
)

const convertHiddenUsage = "Usage: nest.ctl upgrade-hidden [start|stop|status] [--dry-run] [--wait] [--list]"

// hiddenStatus is the reply of BBS_CONVERT_HIDDEN_POSTS status, with the
// posts asked for.
type hiddenStatus struct {
	svcmsg.Msg
	posts []protocol.HiddenPost
}

func (st *hiddenStatus) print(w io.Writer) {
	what := "converted"
	if st.Int("dry") == 1 {
		what = "to convert (dry run)"
	}
	fmt.Fprintf(w, "%s: scanned %d posts, %d hidden, %d %s, %d skipped (community locked), %d failed\n",
		orDash(st.Text("state")), st.Int("scanned"), st.Int("hidden"), st.Int("converted"), what, st.Int("skipped"), st.Int("failed"))
	if started := st.Int("started_at"); started > 0 {
		fmt.Fprintf(w, "started %s", when(started, time.DateTime))
		if finished := st.Int("finished_at"); finished > 0 {
			fmt.Fprintf(w, ", finished %s", when(finished, time.DateTime))
		}
		fmt.Fprintln(w)
	}
}

// printLines prints the posts and, with errors, the errors after them.
func (st *hiddenStatus) printLines(w io.Writer, errors bool) {
	for _, p := range st.posts {
		fmt.Fprintln(w, toTerm(fmt.Sprintf("%d\t%s\t%s\t%s\t%s", p.ID, clean(p.Community), clean(p.File), orDash(clean(p.Hider)), clean(p.Name))))
	}
	if errors {
		for _, l := range st.Texts("problem") {
			fmt.Fprintln(w, "error: "+toTerm(clean(l)))
		}
	}
}

// hiddenStatusFrom has the posts found from index from of the run.
func hiddenStatusFrom(from int) (*hiddenStatus, error) {
	posts, m, err := client.List[protocol.HiddenPost](nest(), "post_id", protocol.CmdBBSConvertHiddenPosts, "do", "status", "from", from)
	return &hiddenStatus{m, posts}, err
}

func convertHidden(args []string) int {
	return runConvertHidden(args, os.Stdout, 2*time.Second)
}

func runConvertHidden(args []string, stdout io.Writer, poll time.Duration) int {
	fset := flag.NewFlagSet("upgrade-hidden", flag.ContinueOnError)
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
		if _, err := ask(protocol.CmdBBSConvertHiddenPosts, "do", "start", "dry", *dry); err != nil {
			return fail("upgrade-hidden: %v", err)
		}
		if !*dry && !*wait {
			fmt.Fprintln(stdout, "started; see nest.ctl upgrade-hidden status")
			return 0
		}
		return waitConvertHidden(stdout, poll, *dry || *list)
	case "stop":
		m, err := ask(protocol.CmdBBSConvertHiddenPosts, "do", "stop")
		if err != nil {
			return fail("upgrade-hidden: %v", err)
		}
		fmt.Fprintln(stdout, orDash(m.Text("state")))
	case "status":
		if *wait {
			return waitConvertHidden(stdout, poll, *list)
		}
		st, err := hiddenStatusFrom(0)
		if err != nil {
			return fail("upgrade-hidden: %v", err)
		}
		st.print(stdout)
		if *list {
			st.printLines(stdout, true)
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
			return fail("upgrade-hidden: %v", err)
		}
		state := st.Text("state")
		running := state == "running" || state == "stopping"
		if list {
			st.printLines(stdout, !running)
			printed += len(st.posts)
		}
		if !running {
			st.print(stdout)
			if state == "failed" {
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
