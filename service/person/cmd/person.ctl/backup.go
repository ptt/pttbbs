// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"bof-site/legacyslots"
	"bof/lib/svcctl"
	"bof/service/person/client"
	"bof/service/person/protocol"
	"bof/service/person/store"
)

// backup takes a checkpoint of core/ (and history/ if open) by BACKUP and
// adds the table of legacy slots (frozen, outside core/) to it.
func (c ctlClient) backup(bbsHome, name string) (dir, histDir string, err error) {
	pc := client.Client{Socket: c.sock, Timeout: 10 * time.Minute}
	m, err := pc.Call(protocol.CmdBackup, client.Fields("name", name))
	if err != nil {
		return "", "", err
	}
	dir = m.Text("path")
	histDir = m.Text("history_path")
	src, dst := legacyslots.Path(bbsHome), filepath.Join(dir, store.LegacySlotsFile)
	if err := copyLegacySlots(src, dst); err != nil {
		return dir, histDir, err
	}
	return dir, histDir, copyLegacySlots(src+legacyslots.HistorySuffix, dst+legacyslots.HistorySuffix)
}

func copyLegacySlots(src, dst string) error {
	in, err := os.Open(src)
	if errors.Is(err, os.ErrNotExist) {
		return nil // a site made after the slots
	}
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	tmp := dst + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chtimes(tmp, info.ModTime(), info.ModTime())
	}
	if err == nil {
		err = os.Rename(tmp, dst)
	}
	if err != nil {
		os.Remove(tmp)
		return fmt.Errorf("legacy slots: %w", err)
	}
	return nil
}

func readSlots(path string) (store.SlotTable, error) {
	t, err := legacyslots.LoadIfAny(path)
	if t == nil {
		return nil, err
	}
	return t, err
}

// verifyBackup checks a backup read only, without person.svc.
func verifyBackup(dir string) (bool, error) {
	rep, err := store.VerifyBackup(dir, readSlots)
	if err != nil {
		return false, err
	}
	slots := "no legacy slots"
	if rep.Slots >= 0 {
		slots = fmt.Sprintf("%d legacy slots", rep.Slots)
	}
	fmt.Printf("%s: %d persons (%d accounts, %d anonymous, %d legacy, %d deleted), %d records, next ID %d, %s, %s, %d problems\n",
		dir, rep.Persons, rep.Accounts, rep.Anonymous, rep.Legacy, rep.Deleted, rep.Records, rep.NextID,
		slots, svcctl.HumanBytes(rep.Bytes), rep.NProblems)
	for _, p := range rep.Problems {
		fmt.Println("  " + p)
	}
	return rep.OK(), nil
}

// verifyHistoryBackup checks a history/ backup read only.
func verifyHistoryBackup(dir string) (bool, error) {
	rep, err := store.VerifyHistoryBackup(dir)
	if err != nil {
		return false, err
	}
	fmt.Printf("%s: %d regform, %d email, %d reg events, %s, %d problems\n",
		dir, rep.RegForms, rep.Emails, rep.Registrations, svcctl.HumanBytes(rep.Bytes), rep.NProblems)
	for _, p := range rep.Problems {
		fmt.Println("  " + p)
	}
	return rep.OK(), nil
}

// dailyBackup is "person.ctl daily-backup", for cron (as readmark.ctl's):
// a checkpoint of core/ and history/ by BACKUP <name>, a copy to another
// disk (-dest) with the tables of the last copy hard-linked, -verify, then
// pruning of the daily-* backups only. The flags default to [backup] of
// person.svc.conf.
func dailyBackup(c ctlClient, bbsHome string, args []string) (rc int) {
	b, err := svcctl.LoadBackup(filepath.Join(bbsHome, "etc", "person.svc.conf"), bbsHome)
	if err != nil {
		fmt.Fprintf(os.Stderr, "daily-backup: %v\n", err)
		return 1
	}
	verifyDue, _ := svcctl.VerifyDue(b.Verify, time.Now())
	fset := flag.NewFlagSet("daily-backup", flag.ContinueOnError)
	fset.Usage = func() {
		fmt.Fprintln(fset.Output(), "Usage: person.ctl daily-backup [flags] [name]")
		fmt.Fprintln(fset.Output(), "  name defaults to daily-YYYYMMDD-HHMM; only daily-* backups are pruned.")
		fmt.Fprintln(fset.Output(), "  The defaults come from [backup] of person.svc.conf.")
		fset.PrintDefaults()
	}
	dest := fset.String("dest", b.Dest, "copy the backup to `dir`/<name> (e.g. a backup disk)")
	keepLocal := fset.Int("keep-local", b.KeepLocal, "core checkpoints to keep next to the data")
	keep := fset.Int("keep", b.Keep, "core copies to keep under -dest")
	keepHistLocal := fset.Int("keep-history-local", b.KeepHistoryLocal, "history checkpoints to keep next to the data (0: same as -keep-local)")
	keepHist := fset.Int("keep-history", b.KeepHistory, "history copies to keep under -dest/history (0: same as -keep)")
	verify := fset.Bool("verify", verifyDue, "verify the checkpoint read only (after the copy, which is not read back)")
	logPath := fset.String("log", b.Log, "append the output to `file` (- for stdout)")
	if err := fset.Parse(args); err != nil {
		return 2
	}
	if *keepLocal < 1 || *keep < 1 {
		fmt.Fprintln(os.Stderr, "daily-backup: -keep-local and -keep must be at least 1")
		return 2
	}
	if *keepHistLocal <= 0 {
		*keepHistLocal = *keepLocal
	}
	if *keepHist <= 0 {
		*keepHist = *keep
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
	end, err := svcctl.StartBackup(filepath.Join(bbsHome, "run", "person.backup.lock"), *logPath, "person.ctl daily-backup "+name)
	if err != nil {
		fmt.Fprintf(os.Stderr, "daily-backup: %v\n", err)
		return 1
	}
	defer func() { end(rc) }()

	start := time.Now()
	checkpoint, histCheckpoint, err := c.backup(bbsHome, name)
	if err != nil {
		fmt.Fprintf(os.Stderr, "daily-backup: %v\n", err)
		return 1
	}
	fmt.Printf("Checkpoint %s taken in %v.\n", checkpoint, time.Since(start).Round(time.Millisecond))

	histDest := ""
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
		if histCheckpoint != "" {
			histDest = filepath.Join(*dest, "history")
			if err := os.MkdirAll(histDest, 0755); err != nil {
				fmt.Fprintf(os.Stderr, "daily-backup: %v\n", err)
				return 1
			}
			svcctl.RemoveStaleTmpDirs(histDest)
			hdst := filepath.Join(histDest, name)
			hlinked, hcopied, err := svcctl.CopyIncremental(histCheckpoint, hdst, svcctl.LatestBackupDir(histDest))
			if err != nil {
				fmt.Fprintf(os.Stderr, "daily-backup: copy history: %v\n", err)
				return 1
			}
			fmt.Printf("Copied history to %s (copied %s, hard-linked %s).\n", hdst,
				svcctl.HumanBytes(hcopied), svcctl.HumanBytes(hlinked))
		}
	}
	// The local checkpoint: reading the copy back from dest (NFS) is slow.
	if *verify {
		if ok, err := verifyBackup(checkpoint); err != nil || !ok {
			// Keep everything for inspection; do not prune good old backups.
			fmt.Fprintf(os.Stderr, "daily-backup: %s does not verify (%v): nothing pruned\n", checkpoint, err)
			return 1
		}
		if histCheckpoint != "" {
			if ok, err := verifyHistoryBackup(histCheckpoint); err != nil || !ok {
				fmt.Fprintf(os.Stderr, "daily-backup: %s does not verify (%v): nothing pruned\n", histCheckpoint, err)
				return 1
			}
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
	if histCheckpoint != "" {
		for _, root := range []string{filepath.Dir(histCheckpoint), histDest} {
			if root == "" {
				continue
			}
			if err := svcctl.UpdateLatest(root, name); err != nil {
				fmt.Fprintf(os.Stderr, "daily-backup: %v\n", err)
				rc = 1
			}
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
	if histCheckpoint != "" {
		if histDest != "" {
			hn, err := svcctl.PruneBackups(histDest, *keepHist)
			errs = append(errs, err)
			if hn > 0 {
				fmt.Printf("Pruned %d old history copies.\n", hn)
			}
		}
		hn, err := svcctl.PruneBackups(filepath.Dir(histCheckpoint), *keepHistLocal)
		errs = append(errs, err)
		if hn > 0 {
			fmt.Printf("Pruned %d old history checkpoints.\n", hn)
		}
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
