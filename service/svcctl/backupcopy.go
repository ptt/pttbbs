// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package svcctl

// The copies of "<service>.ctl daily-backup": a Pebble checkpoint copied to
// another disk with the tables of the previous copy hard-linked, and the
// pruning of the daily-* backups (hand-made ones are kept). gem.ctl and
// nest.ctl still have their own copies of these.

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// DailyBackupPrefix names the backups that daily-backup prunes.
const DailyBackupPrefix = "daily-"

var tmpDirRE = regexp.MustCompile(`\.tmp-[0-9]+$`)

// BackupDirs lists the completed daily-* backups in root, oldest first.
func BackupDirs(root string) []os.DirEntry {
	entries, _ := os.ReadDir(root)
	var out []os.DirEntry
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), DailyBackupPrefix) && !tmpDirRE.MatchString(e.Name()) {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name() < out[j].Name() })
	return out
}

// LatestBackupDir returns the newest completed backup in root (any name), or "".
func LatestBackupDir(root string) string {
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

// PruneBackups removes the oldest daily-* backups in root but keep.
func PruneBackups(root string, keep int) (int, error) {
	dirs := BackupDirs(root)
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

// RemoveStaleTmpDirs removes half-written copies left by interrupted runs.
func RemoveStaleTmpDirs(root string) {
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		if e.IsDir() && tmpDirRE.MatchString(e.Name()) && !strings.HasSuffix(e.Name(), ".tmp-"+strconv.Itoa(os.Getpid())) {
			os.RemoveAll(filepath.Join(root, e.Name()))
		}
	}
}

// CopyIncremental copies the backup dir src to a new dst, hard-linking
// tables that prev (may be "") has with the same size and time. Times are
// kept so the next run can link to the copies.
func CopyIncremental(src, dst, prev string) (linked, copied int64, err error) {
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

// HumanBytes is n in KiB, MiB, ...
func HumanBytes(n int64) string {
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

// LatestLink is the symlink in a backup root to the newest good backup,
// for archiving scripts; daily-backup refuses it as a name.
const LatestLink = "latest"

// UpdateLatest points root/latest at name (relative, so copies of the
// root keep it) by an atomic rename.
func UpdateLatest(root, name string) error {
	tmp := filepath.Join(root, fmt.Sprintf(".%s.tmp-%d", LatestLink, os.Getpid()))
	os.Remove(tmp)
	if err := os.Symlink(name, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(root, LatestLink)); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}
