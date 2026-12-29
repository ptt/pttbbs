// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"bof-site/cbbs"
	"bof-site/service/gem/legacy"
	"bof/lib/svcctl"
	"bof/service/gem/config"
	"bof/service/gem/protocol"
	"bof/service/gem/storage"
)

// gem.ctl daily-backup, for cron (as nest.ctl daily-backup): an online
// Pebble checkpoint via BACKUP <name>, an optional incremental copy to
// another disk (-dest; immutable tables are hard-linked to the previous
// copy, so `rsync -aH` keeps the links), optional -verify, then pruning of
// "daily-" backups only (hand-made ones are kept). The flags default to
// [backup] of gem.svc.conf, so cron needs none.
//
// To restore: stop gem.svc, replace <data dir>/gem.pebble and
// contents.pebble by the backup's index and contents, start gem.svc.

func dailyBackup(bbsHome string, args []string) (rc int) {
	cfg, err := config.Load(config.Path("", bbsHome), bbsHome)
	if err != nil {
		fmt.Fprintf(os.Stderr, "daily-backup: %v\n", err)
		return 1
	}
	b := cfg.Backup
	verifyDue, _ := svcctl.VerifyDue(b.Verify, time.Now())
	fset := flag.NewFlagSet("daily-backup", flag.ContinueOnError)
	fset.Usage = func() {
		fmt.Fprintln(fset.Output(), "Usage: gem.ctl daily-backup [flags] [name]")
		fmt.Fprintln(fset.Output(), "  name defaults to daily-YYYYMMDD-HHMM; only daily-* backups are pruned.")
		fmt.Fprintln(fset.Output(), "  The defaults come from [backup] of gem.svc.conf.")
		fset.PrintDefaults()
	}
	dest := fset.String("dest", b.Dest, "copy the backup to `dir`/<name> (e.g. a backup disk)")
	keepLocal := fset.Int("keep-local", b.KeepLocal, "hard-linked checkpoints to keep next to the data (they pin deleted tables on disk)")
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
		abs, err := filepath.Abs(*dest)
		if err != nil {
			fmt.Fprintf(os.Stderr, "daily-backup: %v\n", err)
			return 2
		}
		*dest = abs
	}
	if fset.NArg() > 1 {
		badArgs("daily-backup", fset.NArg(), 0, 1)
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
	end, err := svcctl.StartBackup(filepath.Join(bbsHome, "run", "gem.backup.lock"), *logPath, "gem.ctl daily-backup "+name)
	if err != nil {
		fmt.Fprintf(os.Stderr, "daily-backup: %v\n", err)
		return 1
	}
	defer func() { end(rc) }()

	start := time.Now()
	m, err := cl.Call(protocol.CmdBackup, "name", name)
	if err != nil {
		fmt.Fprintf(os.Stderr, "daily-backup: %v\n", err)
		return 1
	}
	checkpoint := m.Text("path")
	fmt.Printf("Checkpoint %s taken in %v.\n", checkpoint, time.Since(start).Round(time.Millisecond))

	if *dest != "" {
		t := time.Now()
		if err := os.MkdirAll(*dest, 0755); err != nil {
			fmt.Fprintf(os.Stderr, "daily-backup: %v\n", err)
			return 1
		}
		svcctl.RemoveStaleTmpDirs(*dest)
		prev := svcctl.LatestBackupDir(*dest)
		dst := filepath.Join(*dest, name)
		linked, copied, err := svcctl.CopyIncremental(checkpoint, dst, prev)
		if err != nil {
			fmt.Fprintf(os.Stderr, "daily-backup: copy: %v\n", err)
			return 1
		}
		fmt.Printf("Copied to %s in %v (copied %s, hard-linked %s).\n", dst,
			time.Since(t).Round(time.Second), svcctl.HumanBytes(copied), svcctl.HumanBytes(linked))
	}
	// The local checkpoint: reading the copy back from dest (NFS) is slow.
	if *verify {
		ok, err := verifyBackup(checkpoint)
		if err != nil || !ok {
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

// verifyBackup opens a backup read only and checks its reference counts and
// totals, printing what it found.
func verifyBackup(dir string) (bool, error) {
	// On stderr, apart from the report.
	storage.VerifyProgress = func(msg string) {
		fmt.Fprintf(os.Stderr, "%s %s: %s\n", time.Now().Format("15:04:05"), dir, msg)
	}
	defer func() { storage.VerifyProgress = nil }()
	st, err := storage.OpenBackup(dir)
	if err != nil {
		return false, err
	}
	defer st.Close()
	rep, err := st.Verify(false)
	if err != nil {
		return false, err
	}
	fmt.Printf("%s: listings=%d blobs=%d entries=%d stored_bytes=%d pending=%d\n",
		dir, rep.Listings, rep.Blobs, rep.Entries, rep.StoredBytes, rep.Pending)
	for _, p := range rep.Problems {
		fmt.Println("  " + p)
	}
	return rep.OK(), nil
}

// sharing prints what the gem areas of the backup dir share (read only,
// without gem.svc).
func sharing(dir string, sameDirs bool) error {
	st, err := storage.OpenBackup(dir)
	if err != nil {
		return err
	}
	defer st.Close()
	r, err := st.Sharing(sameDirs)
	if err != nil {
		return err
	}
	pct := func(a, b uint64) float64 {
		if b == 0 {
			return 0
		}
		return 100 * float64(a) / float64(b)
	}
	fmt.Printf("areas:     %d\n", r.Areas)
	fmt.Printf("as seen:   %d dirs, %d files, %d bytes\n", r.Dirs, r.Files, r.Bytes)
	fmt.Printf("stored:    %d listings, %d contents, %d bytes (%.1f%% of what is seen)\n",
		r.Listings, r.Blobs, r.StoredBytes, pct(r.StoredBytes, r.Bytes))
	fmt.Printf("dirs:      %d listings shared by %d more places (copies)\n", r.SharedListings, r.SharedListingRefs)
	fmt.Printf("files:     %d contents shared by %d more files, saving %d bytes (%.1f%%)\n",
		r.SharedBlobs, r.SharedBlobRefs, r.SavedBytes, pct(r.SavedBytes, r.Bytes))
	if sameDirs {
		fmt.Printf("same dirs: %d listings (%d entries in them) are copies of another kept apart; %d empty\n",
			r.SameDirs, r.SameDirEntries, r.EmptyDirs)
	}
	return nil
}

// extractBackup writes a gem area of a backup as files, as export does,
// or lists the areas: read only, without gem.svc.
func extractBackup(args []string) int {
	fset := flag.NewFlagSet("extract-backup", flag.ContinueOnError)
	fset.Usage = func() {
		fmt.Fprintln(fset.Output(), "Usage: gem.ctl extract-backup [-o DIR] [-trash] <root> <backup_dir>")
		fmt.Fprintln(fset.Output(), "       gem.ctl extract-backup -list <backup_dir>")
		fset.PrintDefaults()
	}
	out := fset.String("o", "", "output `dir`, new or empty (default ./<name of the area>)")
	trash := fset.Bool("trash", false, "the trash of the area instead")
	list := fset.Bool("list", false, "list the gem areas of the backup instead")
	if err := fset.Parse(args); err != nil {
		return 2
	}
	if *list {
		if fset.NArg() != 1 {
			fset.Usage()
			return 2
		}
		st, err := storage.OpenBackup(fset.Arg(0))
		if err != nil {
			return fail(err)
		}
		defer st.Close()
		roots, err := st.Roots()
		if err != nil {
			return fail(err)
		}
		sort.Strings(roots)
		for _, r := range roots {
			fmt.Println(r)
		}
		return 0
	}
	if fset.NArg() != 2 {
		fset.Usage()
		return 2
	}
	root := storage.NormalizeRoot(fset.Arg(0))
	if !storage.ValidRoot(root) {
		return fail(fmt.Errorf("bad root %q", fset.Arg(0)))
	}
	if *out == "" {
		_, name, _ := storage.SplitRoot(root)
		if name == "" {
			name = root
		}
		*out = name
	}
	if *trash {
		root = storage.TrashRoot(root)
	}
	st, err := storage.OpenBackup(fset.Arg(1))
	if err != nil {
		return fail(err)
	}
	defer st.Close()
	start := time.Now()
	stats, err := legacy.ExportRoot(st, root, *out, cbbs.BBSHome(), siteCodec)
	if err != nil {
		return fail(err)
	}
	fmt.Printf("%s of %s written into %s in %v: %s\n", root, fset.Arg(1), *out, time.Since(start).Round(time.Second), stats)
	return 0
}
