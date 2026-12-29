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

	"bof-site/cbbs"
	"bof/lib/svcmsg"
	"bof/service/nest/client"
	"bof/service/nest/protocol"
)

// moderationBoards returns the boards that may have a modlog: those of
// .BRD that are not links, with or without posts.
func moderationBoards() ([]string, error) {
	boards, skipped, err := boardsToImport(cbbs.BBSHome(), filepath.Join(cbbs.BBSHome(), ".BRD"))
	return append(boards, skipped...), err
}

// boardField names a board; "-" is all of them.
func boardField(board string, more ...any) []any {
	if board == "-" {
		return more
	}
	return append([]any{"community_name", board}, more...)
}

// eachModerationBoard runs cmd (with the fields kv) for board, or for every
// board with --all, and prints what report makes of the reply.
func eachModerationBoard(name string, args []string, report func(m svcmsg.Msg) string, cmd string, kv ...any) int {
	if len(args) < 1 {
		return fail("Usage: nest.ctl %s <board>|--all [--jobs N]", name)
	}
	run := func(board, _ string, _ io.Writer) (func(io.Writer), error) {
		m, err := ask(cmd, append([]any{"community_name", board}, kv...)...)
		if err != nil {
			return nil, err
		}
		return func(w io.Writer) { fmt.Fprintf(w, "    %s\n", report(m)) }, nil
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
	reset := false
	var rest []string
	for _, a := range args {
		if a == "--reset" || a == "-reset" {
			reset = true
		} else {
			rest = append(rest, a)
		}
	}
	return eachModerationBoard("import-moderation", rest, func(m svcmsg.Msg) string {
		say := func(key, what string) string {
			if _, ok := m.Get(key); !ok {
				return what + " imported before"
			}
			return fmt.Sprintf("%d %s", m.Int(key), what)
		}
		return fmt.Sprintf("%s, %s (%d without their post)", say("modlog", "modlog records"), say("reports", "reports"), m.Int("reports_without_post"))
	}, protocol.CmdBBSImportModeration, "reset", reset)
}

func renderModlog(args []string) int {
	return eachModerationBoard("render-modlog", args, func(m svcmsg.Msg) string {
		return fmt.Sprintf("modlog.audit: %d records, %d bytes", m.Int("records"), m.Int("bbs_bytes"))
	}, protocol.CmdBBSRenderModlog)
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
	reports, m, err := client.List[protocol.Report](nest(), "bbs_report_type", protocol.CmdBBSListReports,
		boardField(pos[0], "unresolved_only", opts["-open"] || opts["--open"], "offset", offset, "limit", limit)...)
	if err != nil {
		return fail("reports failed: %v", err)
	}
	fmt.Printf("%d shown, %d unresolved\n", len(reports), m.Int("unresolved"))
	lines := []string{"TYPE\tID\tPUBLISHED\tBOARD\tPOST\tFLOOR\tBY\tRESOLVED\tREASON"}
	for _, r := range reports {
		typ, resolved := "post", "-"
		if r.Type == 2 {
			typ = "comment"
		}
		if r.ViolatesInstanceRules {
			typ += "*" // against the rules of the site
		}
		if r.Resolved {
			resolved = clean(r.Resolver)
		}
		lines = append(lines, toTerm(fmt.Sprintf("%s\t%d\t%s\t%s\t%s\t%d\t%s\t%s\t%s", typ, r.ID, when(r.PublishedAt, "2006-01-02 15:04"),
			clean(r.Community), clean(r.File), r.Floor, clean(r.Creator), resolved, oneLine(strings.ReplaceAll(r.Reason, "\r", "")))))
	}
	table(os.Stdout, lines)
	return 0
}

// listModlog shows the modlog of a board, or of the site (-), newest first.
func listModlog(args []string) int {
	if len(args) < 1 {
		return fail("Usage: nest.ctl modlog <board>|- [kind|-] [limit [before_id]]")
	}
	kind, limit, before := "", 50, int64(0)
	if len(args) > 1 {
		kind = noDash(args[1])
	}
	if len(args) > 2 {
		limit, _ = strconv.Atoi(args[2])
	}
	if len(args) > 3 {
		before, _ = strconv.ParseInt(args[3], 10, 64)
	}
	records, _, err := client.List[protocol.Modlog](nest(), "id", protocol.CmdGetModlog,
		boardField(args[0], "kind", kind, "before_id", before, "limit", limit, "audit", true)...)
	if err != nil {
		return fail("modlog failed: %v", err)
	}
	lines := []string{"ID\tPUBLISHED\tBOARD\tKIND\tMOD\tOTHER\tACTION\tREASON"}
	for _, r := range records {
		kind := clean(r.Kind)
		if r.Undo {
			kind += " (undo)"
		}
		if r.ExpiresAt != 0 {
			kind += " (until " + when(r.ExpiresAt, "2006-01-02") + ")"
		}
		reason := strings.ReplaceAll(oneLine(strings.ReplaceAll(r.Reason, "\r", "")), `\n`, " ")
		lines = append(lines, toTerm(fmt.Sprintf("%d\t%s\t%s\t%s\t%s\t%s\t%s\t%s", r.ID, when(r.PublishedAt, "2006-01-02 15:04"),
			clean(r.Community), kind, clean(r.ModName), clean(r.OtherPerson), clean(r.Action), reason)))
	}
	table(os.Stdout, lines)
	return 0
}

// listBans shows the bans in effect in a board (- for all), or of a person.
func listBans(args []string) int {
	if len(args) < 1 {
		return fail("Usage: nest.ctl bans <board>|- [person]")
	}
	person := ""
	if len(args) > 1 {
		person = noDash(args[1])
	}
	bans, _, err := client.List[protocol.Ban](nest(), "community_name", protocol.CmdBBSListCommunityBans,
		boardField(args[0], "person_name", person)...)
	if err != nil {
		return fail("bans failed: %v", err)
	}
	lines := []string{"BOARD\tPERSON\tSINCE\tUNTIL\tBY\tREASON"}
	for _, b := range bans {
		lines = append(lines, toTerm(fmt.Sprintf("%s\t%s\t%s\t%s\t%s\t%s", b.Community, b.Person, when(b.PublishedAt, "2006-01-02"),
			when(b.ExpiresAt, "2006-01-02"), clean(b.ModName), clean(b.Reason))))
	}
	table(os.Stdout, lines)
	return 0
}

// importBans imports the bans in the homes, once.
func importBans() int {
	m, err := ask(protocol.CmdBBSImportBans)
	if err != nil {
		return fail("import-bans failed: %v", err)
	}
	fmt.Printf("%d bans imported (%d of unknown boards skipped)\n", m.Int("count"), m.Int("skipped"))
	return 0
}

// renderBans writes the cache of the bans in the homes again.
func renderBans(args []string) int {
	board := "-"
	if len(args) > 0 && args[0] != "--all" && args[0] != "-all" {
		board = args[0]
	}
	m, err := ask(protocol.CmdBBSRenderBans, boardField(board)...)
	if err != nil {
		return fail("render-bans failed: %v", err)
	}
	fmt.Printf("%d bans written\n", m.Int("count"))
	return 0
}
