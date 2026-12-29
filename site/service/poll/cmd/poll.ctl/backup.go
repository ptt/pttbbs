// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"bof/lib/svcctl"
	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/service/poll/protocol"
	"bof/service/poll/store"
)

func backup(sock, name string) (string, error) {
	var m svcmsg.Msg
	m.Add("name", name)
	r, err := svcrpc.Call(sock, 10*time.Minute, protocol.CmdBackup, m) // the whole database
	return r.Text("path"), err
}

// verifyBackup checks a backup read only, without poll.svc.
func verifyBackup(dir string) (bool, error) {
	rep, err := store.VerifyBackup(dir)
	if err != nil {
		return false, err
	}
	fmt.Printf("%s: %d polls (%d open), %d voters, %s, %d problems\n", dir, rep.Polls, rep.Open,
		rep.Voters, svcctl.HumanBytes(rep.Bytes), len(rep.Problems))
	for _, p := range rep.Problems {
		fmt.Println("  " + p)
	}
	return rep.OK(), nil
}

// dailyBackup is "poll.ctl daily-backup", for cron (as readmark.ctl's): a
// copy by BACKUP <name>, a copy of that to another disk (-dest), -verify,
// then pruning of the daily-* backups only. The flags default to [backup]
// of poll.svc.conf.
//
// To put one back: stop poll.svc, copy its poll.sqlite3 over
// db/poll.db/poll.sqlite3, remove poll.sqlite3-wal and -shm there.
func dailyBackup(sock, bbsHome string, args []string) (rc int) {
	b, err := svcctl.LoadBackup(filepath.Join(bbsHome, "etc", "poll.svc.conf"), bbsHome)
	if err != nil {
		fmt.Fprintf(os.Stderr, "daily-backup: %v\n", err)
		return 1
	}
	verifyDue, _ := svcctl.VerifyDue(b.Verify, time.Now())
	fset := flag.NewFlagSet("daily-backup", flag.ContinueOnError)
	fset.Usage = func() {
		fmt.Fprintln(fset.Output(), "Usage: poll.ctl daily-backup [flags] [name]")
		fmt.Fprintln(fset.Output(), "  name defaults to daily-YYYYMMDD-HHMM; only daily-* backups are pruned.")
		fmt.Fprintln(fset.Output(), "  The defaults come from [backup] of poll.svc.conf.")
		fset.PrintDefaults()
	}
	dest := fset.String("dest", b.Dest, "copy the backup to `dir`/<name> (e.g. a backup disk)")
	keepLocal := fset.Int("keep-local", b.KeepLocal, "backups to keep next to the data")
	keep := fset.Int("keep", b.Keep, "copies to keep under -dest")
	verify := fset.Bool("verify", verifyDue, "verify the backup read only (the local one; the copy is not read back)")
	logPath := fset.String("log", b.Log, "append the output to `file` (- for stdout)")
	if err := fset.Parse(args); err != nil {
		return 2
	}
	if *keepLocal < 1 || *keep < 1 {
		fmt.Fprintln(os.Stderr, "daily-backup: -keep-local and -keep must be at least 1")
		return 2
	}
	if *dest != "" {
		if *dest, err = filepath.Abs(*dest); err != nil {
			fmt.Fprintf(os.Stderr, "daily-backup: %v\n", err)
			return 2
		}
	}
	if fset.NArg() > 1 {
		fset.Usage()
		return 2
	}
	name := svcctl.DailyBackupPrefix + time.Now().Format("20060102-1504")
	if fset.NArg() > 0 {
		name = fset.Arg(0)
	}
	if strings.ContainsAny(name, "/\\ ") || name == "." || name == ".." || name == svcctl.LatestLink {
		fmt.Fprintf(os.Stderr, "daily-backup: invalid name %q\n", name)
		return 2
	}
	if *logPath == "-" {
		*logPath = ""
	}
	end, err := svcctl.StartBackup(filepath.Join(bbsHome, "run", "poll.backup.lock"), *logPath, "poll.ctl daily-backup "+name)
	if err != nil {
		fmt.Fprintf(os.Stderr, "daily-backup: %v\n", err)
		return 1
	}
	defer func() { end(rc) }()

	start := time.Now()
	local, err := backup(sock, name)
	if err != nil {
		fmt.Fprintf(os.Stderr, "daily-backup: %v\n", err)
		return 1
	}
	fmt.Printf("Backup %s taken in %v.\n", local, time.Since(start).Round(time.Millisecond))

	if *dest != "" {
		t := time.Now()
		if err := os.MkdirAll(*dest, 0755); err != nil {
			fmt.Fprintf(os.Stderr, "daily-backup: %v\n", err)
			return 1
		}
		svcctl.RemoveStaleTmpDirs(*dest)
		dst := filepath.Join(*dest, name)
		_, copied, err := svcctl.CopyIncremental(local, dst, "")
		if err != nil {
			fmt.Fprintf(os.Stderr, "daily-backup: copy: %v\n", err)
			return 1
		}
		fmt.Printf("Copied to %s in %v (%s).\n", dst, time.Since(t).Round(time.Second), svcctl.HumanBytes(copied))
	}
	if *verify {
		if ok, err := verifyBackup(local); err != nil || !ok {
			// Keep everything for inspection; do not prune good old backups.
			fmt.Fprintf(os.Stderr, "daily-backup: %s does not verify (%v): nothing pruned\n", local, err)
			return 1
		}
	}
	// Good: point latest at it, next to the data and in dest.
	for _, root := range []string{filepath.Dir(local), *dest} {
		if root == "" {
			continue
		}
		if err := svcctl.UpdateLatest(root, name); err != nil {
			fmt.Fprintf(os.Stderr, "daily-backup: %v\n", err)
			rc = 1
		}
	}
	var errs []error
	if *dest != "" {
		n, err := svcctl.PruneBackups(*dest, *keep)
		errs = append(errs, err)
		if n > 0 {
			fmt.Printf("Pruned %d old copies.\n", n)
		}
	}
	n, err := svcctl.PruneBackups(filepath.Dir(local), *keepLocal)
	errs = append(errs, err)
	if n > 0 {
		fmt.Printf("Pruned %d old local backups.\n", n)
	}
	if err := errors.Join(errs...); err != nil {
		fmt.Fprintf(os.Stderr, "daily-backup: prune: %v\n", err)
		rc = 1
	}
	if *dest == "" {
		fmt.Println("Note: without -dest the backup is on the same disk as the data.")
	}
	return rc
}
