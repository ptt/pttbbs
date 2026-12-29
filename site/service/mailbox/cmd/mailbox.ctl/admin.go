// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"bof/lib/svcctl"
	"bof/service/mailbox/config"
	"bof/service/mailbox/store"
)

// lockAll locks every mailbox for reason while a long command runs, so no
// mail comes in between (e.g. into a mailbox not imported yet). A lock the
// operator took already is left as it is. Interrupting unlocks too.
func lockAll(reason string) (func(), error) {
	locks, err := cl.Locks()
	if err != nil {
		return nil, err
	}
	for _, l := range locks {
		if l.Mailbox == store.AllMailboxes {
			fmt.Fprintf(os.Stderr, "All mailboxes are locked already (%s); leaving the lock.\n", textToTerm(l.Reason))
			return func() {}, nil
		}
	}
	if err := cl.Lock(store.AllMailboxes, reason); err != nil {
		return nil, err
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	var once sync.Once
	unlock := func() {
		once.Do(func() {
			signal.Stop(sig)
			if _, err := cl.Unlock(store.AllMailboxes); err != nil {
				fmt.Fprintf(os.Stderr, "mailbox.ctl: unlock: %v; run mailbox.ctl unlock -all\n", err)
			}
		})
	}
	go func() {
		if _, ok := <-sig; ok {
			unlock()
			os.Exit(130)
		}
	}()
	return unlock, nil
}

func printLocks() int {
	locks, err := cl.Locks()
	if err != nil {
		return fail(err)
	}
	for _, l := range locks {
		fmt.Printf("%-12s %s  %s\n", l.Mailbox, time.Unix(l.Since, 0).Format("2006-01-02 15:04"), textToTerm(l.Reason))
	}
	return 0
}

// renderAll writes .DIR of every mailbox again (after a database is put
// back).
func renderAll(jobs int) int {
	boxes, err := cl.Mailboxes()
	if err != nil {
		return fail(err)
	}
	var mails, restored, failed, done atomic.Int64
	ch := make(chan string)
	var wg sync.WaitGroup
	start := time.Now()
	for i := 0; i < max(jobs, 1); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for box := range ch {
				n, r, err := cl.Render(box)
				if err != nil {
					failed.Add(1)
					fmt.Fprintf(os.Stderr, "mailbox.ctl: %s: %v\n", box, err)
				}
				mails.Add(int64(n))
				restored.Add(int64(r))
				if d := done.Add(1); d%1000 == 0 {
					fmt.Fprintf(os.Stderr, "%d/%d mailboxes (%s)\n", d, len(boxes), time.Since(start).Round(time.Second))
				}
			}
		}()
	}
	for _, b := range boxes {
		ch <- b
	}
	close(ch)
	wg.Wait()
	fmt.Printf("%d mailboxes rendered (%d mails, %d files restored), %d failed in %s\n",
		len(boxes)-int(failed.Load()), mails.Load(), restored.Load(), failed.Load(),
		time.Since(start).Round(time.Second))
	if failed.Load() > 0 {
		return 1
	}
	return 0
}

// verifyBackup opens a backup read only (without mailbox.svc) and checks it.
func verifyBackup(dir string) (bool, error) {
	st, err := store.OpenBackup(dir)
	if err != nil {
		return false, err
	}
	defer st.Close()
	rep, err := st.VerifyProgress(false, func(format string, args ...any) {
		fmt.Printf("%s %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, args...))
	})
	if err != nil {
		return false, err
	}
	fmt.Printf("%s: %d records, %d contents, %d problems\n", dir, rep.Records, rep.Blobs, len(rep.Problems))
	for _, p := range rep.Problems {
		fmt.Println("  " + p)
	}
	return rep.OK, nil
}

// dailyBackup is "mailbox.ctl daily-backup", for cron (as gem.ctl's): a
// checkpoint by BACKUP <name>, a copy to another disk (-dest) with the
// tables of the last copy hard-linked, -verify, then pruning of the daily-*
// backups only. The flags default to [backup] of mailbox.svc.conf.
//
// To put one back: stop mailbox.svc, copy it as <datadir>/mailbox.pebble.
func dailyBackup(bbsHome string, args []string) (rc int) {
	cfg, err := config.Load(config.Path(bbsHome), bbsHome)
	if err != nil {
		fmt.Fprintf(os.Stderr, "daily-backup: %v\n", err)
		return 1
	}
	b := cfg.Backup
	verifyDue, _ := svcctl.VerifyDue(b.Verify, time.Now())
	fset := flag.NewFlagSet("daily-backup", flag.ContinueOnError)
	fset.Usage = func() {
		fmt.Fprintln(fset.Output(), "Usage: mailbox.ctl daily-backup [flags] [name]")
		fmt.Fprintln(fset.Output(), "  name defaults to daily-YYYYMMDD-HHMM; only daily-* backups are pruned.")
		fmt.Fprintln(fset.Output(), "  The defaults come from [backup] of mailbox.svc.conf.")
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
	end, err := svcctl.StartBackup(filepath.Join(bbsHome, "run", "mailbox.backup.lock"), *logPath, "mailbox.ctl daily-backup "+name)
	if err != nil {
		fmt.Fprintf(os.Stderr, "daily-backup: %v\n", err)
		return 1
	}
	defer func() { end(rc) }()

	start := time.Now()
	checkpoint, err := cl.Backup(name)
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

// pruneFiles removes the mail files of boxes (keeping .DIR).
func pruneFiles(boxes []string, jobs int) int {
	var removed, failed, done atomic.Int64
	ch := make(chan string)
	var wg sync.WaitGroup
	start := time.Now()
	for i := 0; i < max(jobs, 1); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for box := range ch {
				n, err := cl.PruneFiles(box)
				if err != nil {
					failed.Add(1)
					fmt.Fprintf(os.Stderr, "mailbox.ctl: %s: %v\n", box, err)
				}
				removed.Add(int64(n))
				if d := done.Add(1); d%1000 == 0 {
					fmt.Fprintf(os.Stderr, "%d/%d mailboxes (%s)\n", d, len(boxes), time.Since(start).Round(time.Second))
				}
			}
		}()
	}
	for _, b := range boxes {
		ch <- b
	}
	close(ch)
	wg.Wait()
	fmt.Printf("%d mailboxes pruned (%d files removed), %d failed in %s\n",
		len(boxes)-int(failed.Load()), removed.Load(), failed.Load(),
		time.Since(start).Round(time.Second))
	if failed.Load() > 0 {
		return 1
	}
	return 0
}
