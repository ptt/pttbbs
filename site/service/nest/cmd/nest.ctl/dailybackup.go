// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"bof-site/cbbs"
	"bof/lib/svcctl"
	"bof/service/nest/config"
	"bof/service/nest/protocol"
	"bof/service/nest/storage"
)

// nest.ctl daily-backup (alias inc-backup): an incremental backup suitable for
// cron.
//
//  1. Ask nest.svc for a named online backup (BACKUP): every engine
//     writes a hard-linked checkpoint to <data dir>/backup/<name> on its own
//     disk, in seconds.
//  2. Optionally copy each checkpoint to another disk (-dest or -cross). The
//     copy is incremental: SST files are immutable, so an SST that the previous
//     copy already has (same name, size and mtime) is hard-linked to it instead
//     of copied. Every copy is a complete, directly restorable directory, but
//     only new SSTs plus the small MANIFEST/WAL files and communities.db take
//     space and I/O. `rsync -aH` of the copy root to a remote host keeps the
//     hard links.
//  3. Optionally verify the checkpoints read-only (-verify); the copies are
//     not read back, as that is slow on NFS.
//  4. Prune old backups: only names starting with "daily-" are pruned, so
//     backups made by hand under other names are kept.
//
// The flags default to [backup] of nest.svc.conf, so cron needs none.

type shardBackup struct {
	index      int
	checkpoint string // <data dir>/backup/<name>
	copyRoot   string // where the copies of this shard live, or ""
	copyDir    string
	linked     int64
	copied     int64
	pruned     int
	report     *storage.VerifyReport
	err        error
	elapsed    time.Duration
}

// backup asks nest.svc for a checkpoint (dest: its name, or a directory) and
// returns the dirs written, one per engine, and the time it took.
func backup(dest string) (dirs []string, took time.Duration, err error) {
	m, err := ask(protocol.CmdBackup, "name", dest)
	if err != nil {
		return nil, 0, err
	}
	if dirs = m.Texts("path"); len(dirs) == 0 {
		return nil, 0, errors.New("nest.svc reported no backup dirs")
	}
	return dirs, time.Duration(m.Int("ms")) * time.Millisecond, nil
}

func dailyBackup(args []string) (rc int) {
	bbshome := cbbs.BBSHome()
	cfg := config.DefaultConfig(bbshome)
	if path := config.FindConfigFile("", bbshome); path != "" {
		var err error
		if cfg, err = config.LoadConfigFile(path, bbshome); err != nil {
			fmt.Fprintf(os.Stderr, "daily-backup: %v\n", err)
			return 1
		}
	}
	b := cfg.Backup
	verifyDue, _ := svcctl.VerifyDue(b.Verify, time.Now())
	fset := flag.NewFlagSet("daily-backup", flag.ContinueOnError)
	fset.Usage = func() {
		fmt.Fprintln(fset.Output(), "Usage: nest.ctl daily-backup [flags] [name]   (alias: inc-backup)")
		fmt.Fprintln(fset.Output(), "  name defaults to daily-YYYYMMDD-HHMM; only daily-* backups are pruned.")
		fmt.Fprintln(fset.Output(), "  The defaults come from [backup] of nest.svc.conf.")
		fset.PrintDefaults()
	}
	dest := fset.String("dest", b.Dest, "copy to `dir`/<name> (one engine) or dir/shard-N/<name> (e.g. a dedicated backup disk)")
	cross := fset.Bool("cross", b.Cross, "copy shard N to the next shard's disk: <next data dir>/backup/shard-N/<name>")
	keepLocal := fset.Int("keep-local", b.KeepLocal, "hard-linked checkpoints to keep next to each engine (they pin deleted SSTs on disk)")
	keep := fset.Int("keep", b.Keep, "copies to keep per shard under -dest/-cross")
	verify := fset.Bool("verify", verifyDue, "verify the checkpoints read-only (after the copies, which are not read back)")
	logPath := fset.String("log", b.Log, "append the output to `file` (- for stdout)")
	if err := fset.Parse(args); err != nil {
		return 2
	}
	if *dest != "" && *cross {
		fmt.Fprintln(os.Stderr, "daily-backup: -dest and -cross are mutually exclusive")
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
	name := svcctl.DailyBackupPrefix + time.Now().Format("20060102-1504")
	if fset.NArg() > 0 {
		name = fset.Arg(0)
	}
	if !storage.IsValidBackupName(name) || name == svcctl.LatestLink {
		fmt.Fprintf(os.Stderr, "daily-backup: invalid name %q\n", name)
		return 2
	}

	if *logPath == "-" {
		*logPath = ""
	}
	end, err := svcctl.StartBackup(filepath.Join(bbshome, "run", "nest.backup.lock"), *logPath, "nest.ctl daily-backup "+name)
	if err != nil {
		fmt.Fprintf(os.Stderr, "daily-backup: %v\n", err)
		return 1
	}
	defer func() { end(rc) }()

	start := time.Now()
	checkpoints, _, err := backup(name)
	if err != nil {
		fmt.Fprintf(os.Stderr, "daily-backup: %v\n", err)
		return 1
	}
	if *cross && len(checkpoints) < 2 {
		fmt.Fprintln(os.Stderr, "daily-backup: -cross needs at least 2 engines; use -dest")
		return 1
	}
	fmt.Printf("Checkpoints %s taken in %v.\n", name, time.Since(start).Round(time.Millisecond))

	roots, err := copyRoots(*dest, *cross, checkpoints)
	if err != nil {
		fmt.Fprintf(os.Stderr, "daily-backup: %v\n", err)
		return 1
	}
	shards := make([]*shardBackup, len(checkpoints))
	for i, cp := range checkpoints {
		shards[i] = &shardBackup{index: i, checkpoint: cp, copyRoot: roots[i]}
	}

	// The shards live on different disks, so handle them in parallel: first
	// the copies, then (once the copy holding communities.db exists) the
	// verification and pruning.
	parallel := func(f func(s *shardBackup) error) {
		var wg sync.WaitGroup
		for _, s := range shards {
			if s.err != nil {
				continue
			}
			wg.Add(1)
			go func(s *shardBackup) {
				defer wg.Done()
				t := time.Now()
				s.err = f(s)
				s.elapsed += time.Since(t)
			}(s)
		}
		wg.Wait()
	}
	parallel(func(s *shardBackup) error { return s.copy(name) })
	var communities string
	if *verify {
		// On stderr, apart from the report; the checkpoints are verified at once.
		storage.VerifyProgress = func(dir, msg string) {
			fmt.Fprintf(os.Stderr, "%s %s: %s\n", time.Now().Format("15:04:05"), dir, msg)
		}
		var dirs []string
		for _, s := range shards {
			dirs = append(dirs, s.checkpoint)
		}
		communities = storage.FindCommunitiesDB(dirs)
	}
	parallel(func(s *shardBackup) error { return s.finish(*keep, *keepLocal, *verify, communities) })

	for _, s := range shards {
		fmt.Printf("shard-%d: %s", s.index, s.checkpoint)
		if s.copyDir != "" {
			fmt.Printf(" -> %s (copied %s, hard-linked %s)", s.copyDir, svcctl.HumanBytes(s.copied), svcctl.HumanBytes(s.linked))
		}
		fmt.Printf(" in %v", s.elapsed.Round(time.Second))
		if s.pruned > 0 {
			fmt.Printf(", pruned %d old", s.pruned)
		}
		fmt.Println()
		if s.report != nil {
			s.report.Print(os.Stdout)
			if !s.report.OK() {
				rc = 1
			}
		}
		if s.err != nil {
			fmt.Printf("  ERROR: %v\n", s.err)
			rc = 1
		}
	}
	// All good: point latest at it in each root, so the shards' links agree.
	if rc == 0 {
		for _, s := range shards {
			for _, root := range []string{filepath.Dir(s.checkpoint), s.copyRoot} {
				if root == "" {
					continue
				}
				if err := svcctl.UpdateLatest(root, name); err != nil {
					fmt.Printf("shard-%d: ERROR: %v\n", s.index, err)
					rc = 1
				}
			}
		}
	}
	if *dest == "" && !*cross {
		fmt.Println("Note: without -dest or -cross the backups are on the same disks as the data.")
	}
	return rc
}

// copyRoots gives where the copies of each checkpoint go ("" for none): a
// single engine under -dest copies to dest itself, as gem.ctl and the others
// do; several to dest/shard-N, or with -cross to the next engine's disk.
func copyRoots(dest string, cross bool, checkpoints []string) ([]string, error) {
	roots := make([]string, len(checkpoints))
	switch {
	case dest != "" && len(checkpoints) == 1:
		// Copies of the old layout would be copied in full and never pruned.
		if old := filepath.Join(dest, "shard-0"); isDir(old) {
			return nil, fmt.Errorf("%s: a single engine copies to %s now; move its backups up first (mv %s/* %s/ && rmdir %s)",
				old, dest, old, dest, old)
		}
		roots[0] = dest
	case dest != "":
		for i := range checkpoints {
			roots[i] = filepath.Join(dest, fmt.Sprintf("shard-%d", i))
		}
	case cross:
		for i := range checkpoints {
			// <data dir>/backup/<name> -> <data dir>
			next := filepath.Dir(filepath.Dir(checkpoints[(i+1)%len(checkpoints)]))
			roots[i] = filepath.Join(next, storage.BackupSubdir, fmt.Sprintf("shard-%d", i))
		}
	}
	return roots, nil
}

func isDir(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

// copy copies the checkpoint (if -dest or -cross).
func (s *shardBackup) copy(name string) error {
	if s.copyRoot == "" {
		return nil
	}
	if err := os.MkdirAll(s.copyRoot, 0755); err != nil {
		return err
	}
	svcctl.RemoveStaleTmpDirs(s.copyRoot)
	prev := svcctl.LatestBackupDir(s.copyRoot)
	dst := filepath.Join(s.copyRoot, name)
	var err error
	if s.linked, s.copied, err = svcctl.CopyIncremental(s.checkpoint, dst, prev); err != nil {
		return fmt.Errorf("copy: %w", err)
	}
	s.copyDir = dst
	return nil
}

// finish verifies the checkpoint (if asked) and prunes old backups.
func (s *shardBackup) finish(keep, keepLocal int, verify bool, communities string) error {
	if verify {
		s.report = storage.VerifyDataDir(s.checkpoint, communities)
		if !s.report.OK() {
			// Keep everything for inspection; do not prune good old backups.
			return nil
		}
	}
	var errs []error
	if s.copyRoot != "" {
		n, err := svcctl.PruneBackups(s.copyRoot, keep)
		s.pruned += n
		errs = append(errs, err)
	}
	n, err := svcctl.PruneBackups(filepath.Dir(s.checkpoint), keepLocal)
	s.pruned += n
	errs = append(errs, err)
	return errors.Join(errs...)
}
