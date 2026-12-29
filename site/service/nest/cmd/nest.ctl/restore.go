// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

// nest.ctl restore-community: the posts of a board as a backup has them
// (RESTORE_COMMUNITY); nest.svc locks the board meanwhile.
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
	header := fmt.Sprintf("RESTORE_COMMUNITY %s %d %d %d %s\n", fset.Arg(0), boolInt(*keep), boolInt(*dry), *id, strings.Join(dirs, " "))
	start := time.Now()
	resp, payload, err := sendCmd(header, nil)
	if err != nil {
		return fail("restore-community failed: %v", err)
	}
	var restored, purged, kept, skipped, records int
	var backupID int64
	if n, _ := fmt.Sscanf(resp, "OK %d %d %d %d %d %d", &restored, &purged, &kept, &skipped, &backupID, &records); n < 6 {
		return fail("restore-community failed: %s", resp)
	}
	lines := strings.Split(strings.TrimRight(string(payload), "\n"), "\n")
	verb := "Restored"
	if *dry {
		verb = "Would restore"
	}
	fmt.Printf("%s %d posts of %s (#%d in the backup", verb, restored, fset.Arg(0), backupID)
	if len(lines) > 0 && lines[0] != "" {
		fmt.Printf(", from %s", lines[0])
	}
	fmt.Printf("); %d posts purged first, %d newer kept.\n", purged, kept)
	if skipped > 0 {
		fmt.Printf("%d posts of the backup are now in other boards and were left there: %s\n", skipped, strings.Join(lines[1:], " "))
	}
	if !*dry {
		fmt.Printf(".DIR written with %d records (the old one kept as .DIR.bak-<time>) in %v.\n", records, time.Since(start).Round(time.Second))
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
	resp, _, err := sendCmd(strings.TrimRight(fmt.Sprintf("LOCK_COMMUNITY %s %s %s", args[0], by, fromTerm(strings.Join(args[1:], " "))), " ")+"\n", nil)
	if err != nil {
		return fail("lock-community failed: %v", err)
	}
	if !strings.HasPrefix(resp, "OK") {
		return fail("lock-community failed: %s", resp)
	}
	if all {
		fmt.Printf("%s communities locked: only reads until 'nest.ctl unlock-community -all'.\n", strings.TrimSpace(strings.TrimPrefix(resp, "OK")))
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
	if args[0] == "-all" {
		resp, _, err := sendCmd("UNLOCK_COMMUNITY *\n", nil)
		if err != nil || !strings.HasPrefix(resp, "OK") {
			return fail("unlock-community failed: %v %s", err, resp)
		}
		fmt.Printf("%s communities unlocked.\n", strings.TrimSpace(strings.TrimPrefix(resp, "OK")))
		return 0
	}
	resp, _, err := sendCmd(fmt.Sprintf("UNLOCK_COMMUNITY %s\n", args[0]), nil)
	if err != nil {
		return fail("unlock-community failed: %v", err)
	}
	f := strings.Fields(resp)
	if len(f) < 3 || f[0] != "OK" {
		return fail("unlock-community failed: %s", resp)
	}
	if f[2] == "0" {
		fmt.Printf("Community '%s' was not locked.\n", args[0])
	} else {
		fmt.Printf("Community '%s' unlocked.\n", args[0])
	}
	return 0
}

// listCommunityLocks: nest.ctl locks.
func listCommunityLocks() int {
	resp, payload, err := sendCmd("LIST_COMMUNITY_LOCKS\n", nil)
	if err != nil {
		return fail("locks failed: %v", err)
	}
	if !strings.HasPrefix(resp, "OK") {
		return fail("locks failed: %s", resp)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 8, 2, ' ', 0)
	fmt.Fprintf(w, "ID\tNAME\tBY\tSINCE\tREASON\n")
	for _, line := range strings.Split(strings.TrimRight(toTerm(string(payload)), "\n"), "\n") {
		cols := strings.SplitN(line, "\t", 5)
		if len(cols) < 5 {
			continue
		}
		since, _ := strconv.ParseInt(cols[3], 10, 64)
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", cols[0], cols[1], cols[2], time.Unix(since, 0).Format("2006-01-02 15:04"), cols[4])
	}
	w.Flush()
	return 0
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
