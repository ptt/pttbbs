// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"pttbbs/readmark/marks"
	"pttbbs/readmark/store"
	"pttbbs/svcctl"
)

func (c client) backup(name string) (string, error) {
	hdr := "BACKUP\n"
	if name != "" {
		hdr = "BACKUP " + name + "\n"
	}
	out, err := c.callWait(hdr, nil, 5*time.Minute)
	return string(out), err
}

// verifyBackup opens a backup read only (without readmark.svc) and checks it.
func verifyBackup(dir string) (bool, error) {
	rep, err := store.VerifyBackup(dir)
	if err != nil {
		return false, err
	}
	fmt.Printf("%s: %d persons, %d boards, %s, %d problems\n", dir, rep.Persons, rep.Boards,
		svcctl.HumanBytes(rep.Bytes), rep.NProblems)
	for _, p := range rep.Problems {
		fmt.Println("  " + p)
	}
	return rep.OK(), nil
}

// dailyBackup is "readmark.ctl daily-backup", for cron (as mailbox.ctl's):
// a checkpoint by BACKUP <name>, a copy to another disk (-dest) with the
// tables of the last copy hard-linked, -verify, then pruning of the daily-*
// backups only. The flags default to [backup] of readmark.svc.conf.
func dailyBackup(c client, bbsHome string, args []string) (rc int) {
	b, err := svcctl.LoadBackup(filepath.Join(bbsHome, "etc", "readmark.svc.conf"), bbsHome)
	if err != nil {
		fmt.Fprintf(os.Stderr, "daily-backup: %v\n", err)
		return 1
	}
	verifyDue, _ := svcctl.VerifyDue(b.Verify, time.Now())
	fset := flag.NewFlagSet("daily-backup", flag.ContinueOnError)
	fset.Usage = func() {
		fmt.Fprintln(fset.Output(), "Usage: readmark.ctl daily-backup [flags] [name]")
		fmt.Fprintln(fset.Output(), "  name defaults to daily-YYYYMMDD-HHMM; only daily-* backups are pruned.")
		fmt.Fprintln(fset.Output(), "  The defaults come from [backup] of readmark.svc.conf.")
		fset.PrintDefaults()
	}
	dest := fset.String("dest", b.Dest, "copy the backup to `dir`/<name> (e.g. a backup disk)")
	keepLocal := fset.Int("keep-local", b.KeepLocal, "checkpoints to keep next to the data (they pin deleted tables on disk)")
	keep := fset.Int("keep", b.Keep, "copies to keep under -dest")
	verify := fset.Bool("verify", verifyDue, "verify the checkpoint read only (after the copy, which is not read back)")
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
	end, err := svcctl.StartBackup(filepath.Join(bbsHome, "run", "readmark.backup.lock"), *logPath, "readmark.ctl daily-backup "+name)
	if err != nil {
		fmt.Fprintf(os.Stderr, "daily-backup: %v\n", err)
		return 1
	}
	defer func() { end(rc) }()

	start := time.Now()
	checkpoint, err := c.backup(name)
	if err != nil {
		fmt.Fprintf(os.Stderr, "daily-backup: %v\n", err)
		return 1
	}
	fmt.Printf("Checkpoint %s taken in %v.\n", checkpoint, time.Since(start).Round(time.Millisecond))

	if *dest != "" {
		t := time.Now()
		if err := os.MkdirAll(*dest, 0755); err != nil {
			fmt.Fprintf(os.Stderr, "daily-backup: %v\n", err)
			return 1
		}
		svcctl.RemoveStaleTmpDirs(*dest)
		dst := filepath.Join(*dest, name)
		linked, copied, err := svcctl.CopyIncremental(checkpoint, dst, svcctl.LatestBackupDir(*dest))
		if err != nil {
			fmt.Fprintf(os.Stderr, "daily-backup: copy: %v\n", err)
			return 1
		}
		fmt.Printf("Copied to %s in %v (copied %s, hard-linked %s).\n", dst,
			time.Since(t).Round(time.Second), svcctl.HumanBytes(copied), svcctl.HumanBytes(linked))
	}
	// The local checkpoint: reading the copy back from dest (NFS) is slow.
	if *verify {
		if ok, err := verifyBackup(checkpoint); err != nil || !ok {
			// Keep everything for inspection; do not prune good old backups.
			fmt.Fprintf(os.Stderr, "daily-backup: %s does not verify (%v): nothing pruned\n", checkpoint, err)
			return 1
		}
	}
	// Good: point latest at it, next to the data and in dest.
	for _, root := range []string{filepath.Dir(checkpoint), *dest} {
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
	n, err := svcctl.PruneBackups(filepath.Dir(checkpoint), *keepLocal)
	errs = append(errs, err)
	if n > 0 {
		fmt.Printf("Pruned %d old checkpoints.\n", n)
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

// extractBackup prints the read marks of a person in a backup (or writes
// them as a .readmark with -o), or lists the persons: read only, without
// readmark.svc.
func extractBackup(args []string) error {
	fset := flag.NewFlagSet("extract-backup", flag.ContinueOnError)
	fset.Usage = func() {
		fmt.Fprintln(fset.Output(), "Usage: readmark.ctl extract-backup [-o file] <userid> <backup_dir>")
		fmt.Fprintln(fset.Output(), "       readmark.ctl extract-backup -list <backup_dir>")
		fset.PrintDefaults()
	}
	out := fset.String("o", "", "write a new .readmark `file` (as home/<c>/<id>/.readmark) instead of printing")
	list := fset.Bool("list", false, "list the people of the backup instead")
	if err := fset.Parse(args); err != nil {
		os.Exit(2)
	}
	if (*list && fset.NArg() != 1) || (!*list && fset.NArg() != 2) {
		fset.Usage()
		os.Exit(2)
	}
	bk, err := store.OpenBackup(fset.Arg(fset.NArg() - 1))
	if err != nil {
		return err
	}
	defer bk.Close()
	if *list {
		ps, err := bk.Persons()
		for _, p := range ps {
			fmt.Printf("%-12s published %d  %d boards\n", p.ID, p.Published, p.Boards)
		}
		return err
	}
	p, boards, err := bk.Marks(fset.Arg(0))
	if err != nil {
		return err
	}
	if len(boards) == 0 {
		return fmt.Errorf("%s: no read marks in %s", fset.Arg(0), fset.Arg(1))
	}
	if *out == "" {
		fmt.Printf("%s: published %d, %d boards\n", p.ID, p.Published, len(boards))
		printBoards(boards)
		return nil
	}
	// The format of mergeFile, written new.
	data := binary.LittleEndian.AppendUint32([]byte("RMK3"), p.Published)
	boards = marks.Trim(boards, store.MaxBytes)
	for _, b := range boards {
		data = b.Append(data)
	}
	f, err := os.OpenFile(*out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	fmt.Printf("%d boards of %s written into %s\n", len(boards), p.ID, *out)
	return nil
}
