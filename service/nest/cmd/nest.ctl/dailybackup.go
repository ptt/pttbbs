// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"pttbbs/bbs"
	"pttbbs/nest/config"
	"pttbbs/nest/storage"
	"pttbbs/svcctl"
)

// nest.ctl daily-backup (alias inc-backup): an incremental backup suitable for
// cron.
//
//  1. Ask nest.svc for a named online backup (BACKUP <name>): every engine
//     writes a hard-linked checkpoint to <data dir>/backup/<name> on its own
//     disk, in seconds.
//  2. Optionally copy each checkpoint to another disk (-dest or -cross). The
//     copy is incremental: SST files are immutable, so an SST that the previous
//     copy already has (same name, size and mtime) is hard-linked to it instead
//     of copied. Every copy is a complete, directly restorable directory, but
//     only new SSTs plus the small MANIFEST/WAL files and communities.db take
//     space and I/O. `rsync -aH` of the copy root to a remote host keeps the
//     hard links.
//  3. Optionally verify the result read-only (-verify).
//  4. Prune old backups: only names starting with "daily-" are pruned, so
//     backups made by hand under other names are kept.
//
// The flags default to [backup] of nest.svc.conf, so cron needs none.

const dailyBackupPrefix = "daily-"

var tmpDirRE = regexp.MustCompile(`\.tmp-[0-9]+$`)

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

func dailyBackup(args []string) (rc int) {
	bbshome := bbs.BBSHome()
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
	dest := fset.String("dest", b.Dest, "copy shard N to `dir`/shard-N/<name> (e.g. a dedicated backup disk)")
	cross := fset.Bool("cross", b.Cross, "copy shard N to the next shard's disk: <next data dir>/backup/shard-N/<name>")
	keepLocal := fset.Int("keep-local", b.KeepLocal, "hard-linked checkpoints to keep next to each engine (they pin deleted SSTs on disk)")
	keep := fset.Int("keep", b.Keep, "copies to keep per shard under -dest/-cross")
	verify := fset.Bool("verify", verifyDue, "verify the copies (or the checkpoints without -dest/-cross) read-only")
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
	name := dailyBackupPrefix + time.Now().Format("20060102-1504")
	if fset.NArg() > 0 {
		name = fset.Arg(0)
	}
	if !storage.IsValidBackupName(name) {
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
	resp, payload, err := sendCmd("BACKUP "+name+"\n", nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "daily-backup: %v\n", err)
		return 1
	}
	if !strings.HasPrefix(resp, "OK") {
		fmt.Fprintf(os.Stderr, "daily-backup: %s\n", resp)
		return 1
	}
	var checkpoints []string
	for _, l := range strings.Split(strings.TrimRight(string(payload), "\n"), "\n") {
		if l != "" {
			checkpoints = append(checkpoints, l)
		}
	}
	if len(checkpoints) == 0 {
		fmt.Fprintln(os.Stderr, "daily-backup: nest.svc reported no backup dirs")
		return 1
	}
	if *cross && len(checkpoints) < 2 {
		fmt.Fprintln(os.Stderr, "daily-backup: -cross needs at least 2 engines; use -dest")
		return 1
	}
	fmt.Printf("Checkpoints %s taken in %v.\n", name, time.Since(start).Round(time.Millisecond))

	// <data dir>/backup/<name> -> <data dir>
	dataDir := func(checkpoint string) string { return filepath.Dir(filepath.Dir(checkpoint)) }
	shards := make([]*shardBackup, len(checkpoints))
	for i, cp := range checkpoints {
		s := &shardBackup{index: i, checkpoint: cp}
		switch {
		case *dest != "":
			s.copyRoot = filepath.Join(*dest, fmt.Sprintf("shard-%d", i))
		case *cross:
			next := dataDir(checkpoints[(i+1)%len(checkpoints)])
			s.copyRoot = filepath.Join(next, storage.BackupSubdir, fmt.Sprintf("shard-%d", i))
		}
		shards[i] = s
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
		// On stderr, apart from the report; the copies are verified at once.
		storage.VerifyProgress = func(dir, msg string) {
			fmt.Fprintf(os.Stderr, "%s %s: %s\n", time.Now().Format("15:04:05"), dir, msg)
		}
		var dirs []string
		for _, s := range shards {
			dirs = append(dirs, s.result())
		}
		communities = storage.FindCommunitiesDB(dirs)
	}
	parallel(func(s *shardBackup) error { return s.finish(*keep, *keepLocal, *verify, communities) })

	for _, s := range shards {
		fmt.Printf("shard-%d: %s", s.index, s.checkpoint)
		if s.copyDir != "" {
			fmt.Printf(" -> %s (copied %s, hard-linked %s)", s.copyDir, humanBytes(s.copied), humanBytes(s.linked))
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
	if *dest == "" && !*cross {
		fmt.Println("Note: without -dest or -cross the backups are on the same disks as the data.")
	}
	return rc
}

// result is the backup of the shard that is kept: the copy, or the checkpoint.
func (s *shardBackup) result() string {
	if s.copyDir != "" {
		return s.copyDir
	}
	return s.checkpoint
}

// copy copies the checkpoint (if -dest or -cross).
func (s *shardBackup) copy(name string) error {
	if s.copyRoot == "" {
		return nil
	}
	if err := os.MkdirAll(s.copyRoot, 0755); err != nil {
		return err
	}
	removeStaleTmpDirs(s.copyRoot)
	prev := latestBackupDir(s.copyRoot)
	dst := filepath.Join(s.copyRoot, name)
	var err error
	if s.linked, s.copied, err = copyIncremental(s.checkpoint, dst, prev); err != nil {
		return fmt.Errorf("copy: %w", err)
	}
	s.copyDir = dst
	return nil
}

// finish verifies the result (if asked) and prunes old backups.
func (s *shardBackup) finish(keep, keepLocal int, verify bool, communities string) error {
	if verify {
		s.report = storage.VerifyDataDir(s.result(), communities)
		if !s.report.OK() {
			// Keep everything for inspection; do not prune good old backups.
			return nil
		}
	}
	var errs []error
	if s.copyRoot != "" {
		n, err := pruneBackups(s.copyRoot, keep)
		s.pruned += n
		errs = append(errs, err)
	}
	n, err := pruneBackups(filepath.Dir(s.checkpoint), keepLocal)
	s.pruned += n
	errs = append(errs, err)
	return errors.Join(errs...)
}

// backupDirs lists the completed daily-* backups in root, oldest first.
func backupDirs(root string) []os.DirEntry {
	entries, _ := os.ReadDir(root)
	var out []os.DirEntry
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), dailyBackupPrefix) && !tmpDirRE.MatchString(e.Name()) {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name() < out[j].Name() })
	return out
}

// latestBackupDir returns the newest completed backup in root (any name), or "".
func latestBackupDir(root string) string {
	entries, _ := os.ReadDir(root)
	var best string
	var bestTime time.Time
	for _, e := range entries {
		if !e.IsDir() || tmpDirRE.MatchString(e.Name()) {
			continue
		}
		if info, err := e.Info(); err == nil && info.ModTime().After(bestTime) {
			best, bestTime = filepath.Join(root, e.Name()), info.ModTime()
		}
	}
	return best
}

func pruneBackups(root string, keep int) (int, error) {
	dirs := backupDirs(root)
	pruned := 0
	var errs []error
	for len(dirs)-pruned > keep {
		if err := os.RemoveAll(filepath.Join(root, dirs[pruned].Name())); err != nil {
			errs = append(errs, err)
		}
		pruned++
	}
	return pruned, errors.Join(errs...)
}

// removeStaleTmpDirs removes half-written copies left by interrupted runs.
func removeStaleTmpDirs(root string) {
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		if e.IsDir() && tmpDirRE.MatchString(e.Name()) && !strings.HasSuffix(e.Name(), ".tmp-"+strconv.Itoa(os.Getpid())) {
			os.RemoveAll(filepath.Join(root, e.Name()))
		}
	}
}

// copyIncremental copies the backup dir src to dst (which must not exist).
// SST files that prev (the previous copy, may be "") already has with the
// same size and mtime are hard-linked instead of copied; everything else is
// copied with its mtime preserved, so tomorrow's run can link to it.
func copyIncremental(src, dst, prev string) (linked, copied int64, err error) {
	if _, err := os.Lstat(dst); err == nil {
		return 0, 0, fmt.Errorf("%s already exists", dst)
	}
	tmp := fmt.Sprintf("%s.tmp-%d", dst, os.Getpid())
	if err := os.RemoveAll(tmp); err != nil {
		return 0, 0, err
	}
	linkWarned := false
	err = filepath.WalkDir(src, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(tmp, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		if prev != "" && strings.HasSuffix(d.Name(), ".sst") {
			old := filepath.Join(prev, rel)
			// Whole seconds: NFS and other servers may keep mtimes coarser
			// than the local file system.
			if oi, err := os.Stat(old); err == nil && oi.Size() == info.Size() && oi.ModTime().Unix() == info.ModTime().Unix() {
				err := os.Link(old, target)
				if err == nil {
					linked += info.Size()
					return nil
				}
				if !linkWarned {
					linkWarned = true
					fmt.Fprintf(os.Stderr, "warning: cannot hard-link in %s (%v); copying in full instead\n", filepath.Dir(dst), err)
				}
			}
		}
		if err := copyFile(path, target, info); err != nil {
			return err
		}
		copied += info.Size()
		return nil
	})
	if err == nil {
		err = os.Rename(tmp, dst)
	}
	if err != nil {
		os.RemoveAll(tmp)
		return 0, 0, err
	}
	return linked, copied, nil
}

func copyFile(src, dst string, info os.FileInfo) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chtimes(dst, info.ModTime(), info.ModTime())
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
