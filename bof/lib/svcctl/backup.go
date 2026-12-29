// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package svcctl

// The [backup] section of a <service>.svc.conf and what "<service>.ctl
// daily-backup" needs to run from cron with no flags and no wrapper script:
// a lock against overlapping runs and an appended log.
//
//	[backup]
//	dest       = ~/backup/gem   # relative paths are under BBSHOME
//	keep       = 14
//	keep_local = 2
//	verify     = 1,15           # never, always, weekdays and/or days of month
//	log        = ~/log/gem.backup.log

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Backup holds the defaults of daily-backup from the [backup] section.
type Backup struct {
	Dest             string `json:"dest,omitempty"`
	Cross            bool   `json:"cross,omitempty"` // nest.ctl only
	Keep             int    `json:"keep"`
	KeepLocal        int    `json:"keep_local"`
	KeepHistory      int    `json:"keep_history,omitempty"`       // person.ctl only; 0 uses Keep
	KeepHistoryLocal int    `json:"keep_history_local,omitempty"` // person.ctl only; 0 uses KeepLocal
	Verify           string `json:"verify"`
	Log              string `json:"log,omitempty"`
}

// DefaultBackup is the [backup] section when there is none.
func DefaultBackup() Backup { return Backup{Keep: 14, KeepLocal: 2, Verify: "1,15"} }

// LoadBackup reads the [backup] section of path, for the services whose
// config is otherwise flags (svcconf); other sections are skipped. A
// missing file is the defaults.
func LoadBackup(path, bbsHome string) (Backup, error) {
	b := DefaultBackup()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return b, nil
	}
	if err != nil {
		return b, err
	}
	section := ""
	for n, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' || line[0] == ';' || strings.HasPrefix(line, "//") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			continue
		}
		if section != "backup" {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			return b, fmt.Errorf("%s:%d: want key = value", path, n+1)
		}
		key = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(key)), "-", "_")
		known, err := b.Set(key, strings.Trim(strings.TrimSpace(val), `"'`), bbsHome)
		if err != nil {
			return b, fmt.Errorf("%s:%d: %v", path, n+1, err)
		}
		if !known {
			return b, fmt.Errorf("%s:%d: unknown key %q in [backup]", path, n+1, key)
		}
	}
	return b, nil
}

// Set sets key of the [backup] section; known is false for an unknown key.
func (b *Backup) Set(key, val, bbsHome string) (known bool, err error) {
	switch key {
	case "dest":
		b.Dest = BackupPath(val, bbsHome)
	case "log":
		b.Log = BackupPath(val, bbsHome)
	case "keep", "keep_local", "keep_history", "keep_history_local":
		n, err := strconv.Atoi(val)
		if err != nil || n < 1 {
			return true, fmt.Errorf("%s: want a number of at least 1, not %q", key, val)
		}
		switch key {
		case "keep":
			b.Keep = n
		case "keep_local":
			b.KeepLocal = n
		case "keep_history":
			b.KeepHistory = n
		case "keep_history_local":
			b.KeepHistoryLocal = n
		}
	case "cross":
		switch strings.ToLower(val) {
		case "yes", "true", "on", "1":
			b.Cross = true
		case "no", "false", "off", "0":
			b.Cross = false
		default:
			return true, fmt.Errorf("cross: want yes or no, not %q", val)
		}
	case "verify":
		if _, err := VerifyDue(val, time.Now()); err != nil {
			return true, err
		}
		b.Verify = val
	default:
		return false, nil
	}
	return true, nil
}

// BackupPath expands "~/" and "$BBSHOME/"; other relative paths are under
// BBSHOME too, as cron may run anywhere.
func BackupPath(p, bbsHome string) string {
	switch {
	case p == "":
		return ""
	case p == "~":
		return bbsHome
	case strings.HasPrefix(p, "~/"):
		p = p[2:]
	case strings.HasPrefix(p, "$BBSHOME/"):
		p = p[len("$BBSHOME/"):]
	}
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(bbsHome, p)
}

var weekdays = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

// VerifyDue tells whether spec (e.g. "sun", "mon,thu", "1" for the first
// of each month, "never", "always") asks to verify the backup made at now.
func VerifyDue(spec string, now time.Time) (bool, error) {
	due := false
	for _, w := range strings.FieldsFunc(strings.ToLower(spec), func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
		if n, err := strconv.Atoi(w); err == nil {
			if n < 1 || n > 31 {
				return false, fmt.Errorf("verify: bad day of month %q", w)
			}
			due = due || now.Day() == n
			continue
		}
		switch w {
		case "never", "no":
			continue
		case "always", "daily", "yes":
			due = true
			continue
		}
		found := false
		for d, name := range weekdays {
			if len(w) >= 3 && strings.HasPrefix(w, name) {
				found = true
				due = due || now.Weekday() == time.Weekday(d)
			}
		}
		if !found {
			return false, fmt.Errorf("verify: want never, always, weekdays or days of month, not %q", w)
		}
	}
	return due, nil
}

// StartBackup takes lockPath (without waiting: a backup still running is
// an error) and, if logPath is set, appends the output (os.Stdout,
// os.Stderr, log) there. Call end with the exit code when done; a failure
// is also told on the real stderr, so cron mails only then.
func StartBackup(lockPath, logPath, what string) (end func(rc int), err error) {
	if err := os.MkdirAll(filepath.Dir(lockPath), 0755); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(lockPath, os.O_RDWR|os.O_CREATE, 0644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("another backup is running (%s is locked)", lockPath)
		}
		return nil, fmt.Errorf("lock %s: %w", lockPath, err)
	}
	if logPath == "" {
		return func(int) { lock.Close() }, nil
	}
	if err := os.MkdirAll(filepath.Dir(logPath), 0755); err != nil {
		lock.Close()
		return nil, err
	}
	f, err := os.OpenFile(logPath, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0644)
	if err != nil {
		lock.Close()
		return nil, err
	}
	stdout, stderr, logw := os.Stdout, os.Stderr, log.Writer()
	start := time.Now()
	fmt.Fprintf(f, "==== %s %s\n", start.Format("2006-01-02 15:04:05"), what)
	os.Stdout, os.Stderr = f, f
	log.SetOutput(f)
	return func(rc int) {
		os.Stdout, os.Stderr = stdout, stderr
		log.SetOutput(logw)
		status := "done"
		if rc != 0 {
			status = fmt.Sprintf("FAILED (exit %d)", rc)
		}
		fmt.Fprintf(f, "==== %s %s in %v\n", time.Now().Format("2006-01-02 15:04:05"), status, time.Since(start).Round(time.Second))
		f.Close()
		lock.Close()
		if rc != 0 {
			fmt.Fprintf(stderr, "%s failed (exit %d); see %s\n", what, rc, logPath)
		}
	}, nil
}
