// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"bof/service/nest/client"
	"bof/service/nest/protocol"
)

// nest.ctl restore-community: the posts of a board as a backup has them
// (BBS_RESTORE_COMMUNITY); nest.svc locks the board meanwhile.
func restoreCommunity(args []string) int {
	fset := flag.NewFlagSet("restore-community", flag.ContinueOnError)
	fset.Usage = func() {
		fmt.Fprintln(fset.Output(), "Usage: nest.ctl restore-community [flags] <community> <backup_dir>...")
		fmt.Fprintln(fset.Output(), "  backup_dir: as for extract-backup (<dest>/<name> of daily-backup -dest, every <dest>/shard-*/<name> with several engines).")
		fset.PrintDefaults()
	}
	keep := fset.Bool("keep-newer", false, "keep the posts that the backup does not have (written or moved here since)")
	dry := fset.Bool("dry-run", false, "only tell what would be done")
	id := fset.Int64("id", 0, "the community ID in the backup (e.g. of a board deleted since; see extract-backup -list)")
	if err := fset.Parse(args); err != nil {
		return 2
	}
	if fset.NArg() < 2 {
		fset.Usage()
		return 2
	}
	var dirs []string
	for _, d := range fset.Args()[1:] {
		abs, err := filepath.Abs(d)
		if err != nil {
			return fail("restore-community: %v", err)
		}
		dirs = append(dirs, abs)
	}
	start := time.Now()
	m, err := ask(protocol.CmdBBSRestoreCommunity, "community_name", fset.Arg(0), "keep_newer", *keep, "dry", *dry, "backup_id", *id, "dir", dirs)
	if err != nil {
		return fail("restore-community failed: %v", err)
	}
	verb := "Restored"
	if *dry {
		verb = "Would restore"
	}
	fmt.Printf("%s %d posts of %s (#%d in the backup", verb, m.Int("restored"), fset.Arg(0), m.Int("backup_id"))
	if dir := m.Text("dir"); dir != "" {
		fmt.Printf(", from %s", dir)
	}
	fmt.Printf("); %d posts purged first, %d newer kept.\n", m.Int("purged"), m.Int("kept"))
	if skipped := m.Texts("skipped_post_id"); len(skipped) > 0 {
		fmt.Printf("%d posts of the backup are now in other boards and were left there: %s\n", len(skipped), strings.Join(skipped, " "))
	}
	if !*dry {
		fmt.Printf(".DIR written with %d records (the old one kept as .DIR.bak-<time>) in %v.\n", m.Int("records"), time.Since(start).Round(time.Second))
	}
	return 0
}

// lockCommunity: nest.ctl lock-community <community> [reason...].
func lockCommunity(args []string) int {
	if len(args) < 1 {
		return fail("Usage: nest.ctl lock-community <community>|-all [reason]")
	}
	by := os.Getenv("SUDO_USER")
	if by == "" {
		by = os.Getenv("USER")
	}
	if by == "" {
		by = "nest.ctl"
	}
	if args[0] == "*" {
		return fail("use -all for every community")
	}
	all := args[0] == "-all"
	if all {
		args[0] = "*"
	}
	m, err := ask(protocol.CmdBBSLockCommunity, "community_name", args[0], "locked_by", by,
		"reason", strings.TrimRight(fromTerm(strings.Join(args[1:], " ")), " "))
	if err != nil {
		return fail("lock-community failed: %v", err)
	}
	if all {
		fmt.Printf("%d communities locked: only reads until 'nest.ctl unlock-community -all'.\n", m.Int("count"))
		return 0
	}
	fmt.Printf("Community '%s' locked: only reads until 'nest.ctl unlock-community %s'.\n", args[0], args[0])
	return 0
}

// unlockCommunity: nest.ctl unlock-community <community>|#<id>.
func unlockCommunity(args []string) int {
	if len(args) < 1 {
		return fail("Usage: nest.ctl unlock-community <community>|#<id>|-all")
	}
	if args[0] == "*" {
		return fail("use -all for every community")
	}
	all := args[0] == "-all"
	if all {
		args[0] = "*"
	}
	m, err := ask(protocol.CmdBBSUnlockCommunity, "community_name", args[0])
	if err != nil {
		return fail("unlock-community failed: %v", err)
	}
	switch n := m.Int("count"); {
	case all:
		fmt.Printf("%d communities unlocked.\n", n)
	case n == 0:
		fmt.Printf("Community '%s' was not locked.\n", args[0])
	default:
		fmt.Printf("Community '%s' unlocked.\n", args[0])
	}
	return 0
}

// listCommunityLocks: nest.ctl locks.
func listCommunityLocks() int {
	locks, _, err := client.List[protocol.Lock](nest(), "community_id", protocol.CmdBBSListCommunityLocks)
	if err != nil {
		return fail("locks failed: %v", err)
	}
	lines := []string{"ID\tNAME\tBY\tSINCE\tREASON"}
	for _, l := range locks {
		lines = append(lines, toTerm(fmt.Sprintf("%d\t%s\t%s\t%s\t%s", l.CommunityID, l.Community, l.LockedBy,
			when(l.LockedAt, "2006-01-02 15:04"), clean(l.Reason))))
	}
	table(os.Stdout, lines)
	return 0
}
