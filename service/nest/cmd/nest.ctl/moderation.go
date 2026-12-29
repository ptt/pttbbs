// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

// The modlog and the reports of nest.svc: importing them from the
// files of the boards, writing the audit records again, listing reports.

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"bof-site/cbbs"
)

// moderationBoards returns the boards that may have a modlog: those of
// .BRD that are not links, with or without posts.
func moderationBoards() ([]string, error) {
	boards, skipped, err := boardsToImport(bbs.BBSHome(), filepath.Join(bbs.BBSHome(), ".BRD"))
	return append(boards, skipped...), err
}

// eachModerationBoard runs the one line command cmd for board, or for
// every board with --all, and prints what report makes of the reply.
func eachModerationBoard(name string, args []string, cmd string, report func(resp string) string) int {
	if len(args) < 1 {
		return fail("Usage: nest.ctl %s <board>|--all [--jobs N]", name)
	}
	run := func(board, _ string, _ io.Writer) (func(io.Writer), error) {
		c := strings.Replace(cmd, "<board>", board, 1)
		if c == cmd {
			c += " " + board
		}
		resp, _, err := sendCmd(c+"\n", nil)
		if err != nil {
			return nil, err
		}
		if !strings.HasPrefix(resp, "OK") {
			return nil, fmt.Errorf("%s", resp)
		}
		return func(w io.Writer) { fmt.Fprintf(w, "    %s\n", report(resp)) }, nil
	}
	if args[0] != "--all" && args[0] != "-all" {
		rep, err := run(args[0], "", nil)
		if err != nil {
			return fail("%s %s: %v", name, args[0], err)
		}
		rep(os.Stdout)
		return 0
	}
	jobs := 1
	for i := 1; i+1 < len(args); i++ {
		if args[i] == "--jobs" || args[i] == "-jobs" || args[i] == "-j" {
			jobs, _ = strconv.Atoi(args[i+1])
		}
	}
	boards, err := moderationBoards()
	if err != nil {
		return fail("%s --all: read .BRD failed: %v", name, err)
	}
	failed := eachBoard(boards, jobs, run)
	fmt.Printf("[+] %d boards done, %d failed\n", len(boards)-len(failed), len(failed))
	if len(failed) > 0 {
		fmt.Printf("    Failed: %s\n", strings.Join(failed, " "))
		return 1
	}
	return 0
}

// importModeration imports the modlog and reports of boards, once; with
// --reset, the modlog again (see BBS_IMPORT_MODERATION).
func importModeration(args []string) int {
	cmd := "BBS_IMPORT_MODERATION"
	var rest []string
	for _, a := range args {
		if a == "--reset" || a == "-reset" {
			cmd = "BBS_IMPORT_MODERATION <board> reset"
		} else {
			rest = append(rest, a)
		}
	}
	return eachModerationBoard("import-moderation", rest, cmd, func(resp string) string {
		f := strings.Fields(resp) // OK <modlog> <reports> <without post>
		if len(f) < 4 {
			return resp
		}
		say := func(n, what string) string {
			if n == "-" {
				return what + " imported before"
			}
			return n + " " + what
		}
		return fmt.Sprintf("%s, %s (%s without their post)", say(f[1], "modlog records"), say(f[2], "reports"), f[3])
	})
}

func renderModlog(args []string) int {
	return eachModerationBoard("render-modlog", args, "BBS_RENDER_MODLOG", func(resp string) string {
		f := strings.Fields(resp) // OK <records> <bytes>
		if len(f) < 3 {
			return resp
		}
		return fmt.Sprintf("modlog.audit: %s records, %s bytes", f[1], f[2])
	})
}

// listReports shows the reports of a board, or of the site (-).
func listReports(args []string) int {
	pos, opts := splitOpts(args)
	if len(pos) < 1 {
		return fail("Usage: nest.ctl reports <board>|- [-open] [limit [offset]]")
	}
	limit, offset := 50, 0
	if len(pos) > 1 {
		limit, _ = strconv.Atoi(pos[1])
	}
	if len(pos) > 2 {
		offset, _ = strconv.Atoi(pos[2])
	}
	open := 0
	if opts["-open"] || opts["--open"] {
		open = 1
	}
	resp, payload, err := sendCmd(fmt.Sprintf("LIST_REPORTS %s %d %d %d\n", pos[0], open, offset, limit), nil)
	if err != nil {
		return fail("reports failed: %v", err)
	}
	if !strings.HasPrefix(resp, "OK") {
		return fail("reports failed: %s", resp)
	}
	f := strings.Fields(resp)
	if len(f) >= 3 {
		fmt.Printf("%s shown, %s unresolved\n", f[1], f[2])
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 8, 2, ' ', 0)
	fmt.Fprintf(w, "TYPE\tID\tPUBLISHED\tBOARD\tPOST\tFLOOR\tBY\tRESOLVED\tREASON\n")
	for _, line := range strings.Split(strings.TrimRight(toTerm(string(payload)), "\n"), "\n") {
		c := strings.Split(line, "\t")
		if len(c) < 16 {
			continue
		}
		typ := "post"
		if c[0] == "2" {
			typ = "comment"
		}
		at, _ := strconv.ParseInt(c[2], 10, 64)
		resolved := "-"
		if c[4] == "1" {
			resolved = c[10]
		}
		if c[6] == "1" {
			typ += "*" // against the rules of the site
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", typ, c[1],
			time.Unix(at, 0).Format("2006-01-02 15:04"), c[11], c[12], c[5], c[9], resolved, c[15])
	}
	w.Flush()
	return 0
}

// listModlog shows the modlog of a board, or of the site (-), newest first.
func listModlog(args []string) int {
	if len(args) < 1 {
		return fail("Usage: nest.ctl modlog <board>|- [kind|-] [limit [before_id]]")
	}
	kind, limit, before := "-", 50, int64(0)
	if len(args) > 1 {
		kind = args[1]
	}
	if len(args) > 2 {
		limit, _ = strconv.Atoi(args[2])
	}
	if len(args) > 3 {
		before, _ = strconv.ParseInt(args[3], 10, 64)
	}
	resp, payload, err := sendCmd(fmt.Sprintf("GET_MODLOG %s %s 0 - 0 0 %d %d 1\n", args[0], kind, before, limit), nil)
	if err != nil {
		return fail("modlog failed: %v", err)
	}
	if !strings.HasPrefix(resp, "OK") {
		return fail("modlog failed: %s", resp)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 8, 2, ' ', 0)
	fmt.Fprintf(w, "ID\tPUBLISHED\tBOARD\tKIND\tMOD\tOTHER\tACTION\tREASON\n")
	for _, line := range strings.Split(strings.TrimRight(toTerm(string(payload)), "\n"), "\n") {
		c := strings.Split(line, "\t")
		if len(c) < 16 {
			continue
		}
		at, _ := strconv.ParseInt(c[2], 10, 64)
		kind := c[1]
		if c[4] == "1" {
			kind += " (undo)"
		}
		if len(c) > 16 && c[16] != "0" {
			until, _ := strconv.ParseInt(c[16], 10, 64)
			kind += " (until " + time.Unix(until, 0).Format("2006-01-02") + ")"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", c[0], time.Unix(at, 0).Format("2006-01-02 15:04"),
			c[3], kind, c[6], c[8], c[11], strings.ReplaceAll(c[12], `\n`, " "))
	}
	w.Flush()
	return 0
}

// listBans shows the bans in effect in a board (- for all), or of a person.
func listBans(args []string) int {
	if len(args) < 1 {
		return fail("Usage: nest.ctl bans <board>|- [person]")
	}
	person := "-"
	if len(args) > 1 {
		person = args[1]
	}
	resp, payload, err := sendCmd(fmt.Sprintf("LIST_COMMUNITY_BANS %s %s\n", args[0], person), nil)
	if err != nil {
		return fail("bans failed: %v", err)
	}
	if !strings.HasPrefix(resp, "OK") {
		return fail("bans failed: %s", resp)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 8, 2, ' ', 0)
	fmt.Fprintf(w, "BOARD\tPERSON\tSINCE\tUNTIL\tBY\tREASON\n")
	for _, line := range strings.Split(strings.TrimRight(toTerm(string(payload)), "\n"), "\n") {
		c := strings.Split(line, "\t")
		if len(c) < 7 {
			continue
		}
		since, _ := strconv.ParseInt(c[3], 10, 64)
		until, _ := strconv.ParseInt(c[4], 10, 64)
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", c[0], c[1], time.Unix(since, 0).Format("2006-01-02"),
			time.Unix(until, 0).Format("2006-01-02"), c[5], c[6])
	}
	w.Flush()
	return 0
}

// importBans imports the bans in the homes, once.
func importBans() int {
	resp, _, err := sendCmd("BBS_IMPORT_BANS\n", nil)
	if err != nil {
		return fail("import-bans failed: %v", err)
	}
	f := strings.Fields(resp)
	if len(f) < 3 || f[0] != "OK" {
		return fail("import-bans failed: %s", resp)
	}
	fmt.Printf("%s bans imported (%s of unknown boards skipped)\n", f[1], f[2])
	return 0
}

// renderBans writes the cache of the bans in the homes again.
func renderBans(args []string) int {
	board := "-"
	if len(args) > 0 && args[0] != "--all" && args[0] != "-all" {
		board = args[0]
	}
	resp, _, err := sendCmd(fmt.Sprintf("BBS_RENDER_BANS %s\n", board), nil)
	if err != nil {
		return fail("render-bans failed: %v", err)
	}
	if !strings.HasPrefix(resp, "OK") {
		return fail("render-bans failed: %s", resp)
	}
	fmt.Printf("%s bans written\n", strings.TrimSpace(strings.TrimPrefix(resp, "OK")))
	return 0
}
