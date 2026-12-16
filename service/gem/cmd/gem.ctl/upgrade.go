// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"pttbbs/gem/config"
	"pttbbs/gem/storage"
)

// upgrade: gem.ctl upgrade [-strip-nul] [-max-entries N] [-workers N]
// [<data_dir>]: storage.Upgrade on a database gem.svc does not have open.
func upgrade(args []string, bbsHome string) int {
	fs := flag.NewFlagSet("upgrade", flag.ContinueOnError)
	stripNUL := fs.Bool("strip-nul", false, "drop the NUL bytes of text contents (old disk damage)")
	maxN := fs.Int("max-entries", 20000, "entries of a unit at most (big ones are split by directory)")
	workers := fs.Int("workers", 8, "units worked out at once")
	if err := fs.Parse(args); err != nil || fs.NArg() > 1 {
		fmt.Fprintln(os.Stderr, "Usage: gem.ctl upgrade [-strip-nul] [-max-entries N] [-workers N] [<data_dir>]")
		fmt.Fprintln(os.Stderr, "  the database to layout 4 (UTF-8, fields of fileheader_t), gem.svc stopped")
		return 2
	}
	if ping(cl.Socket) == nil {
		return fail(errors.New("gem.svc is running: stop it first (gem.ctl stop)"))
	}
	dataDir := fs.Arg(0)
	if dataDir == "" {
		dataDir = config.DataDir(bbsHome)
	}
	start := time.Now()
	st, err := storage.Open(storage.Options{Dir: config.PebbleDir(dataDir), NoReaper: true, Upgrade: true})
	if err != nil {
		return fail(err)
	}
	defer st.Close()
	stats, err := storage.Upgrade(st, storage.UpgradeOptions{StripNUL: *stripNUL,
		ByRoot: storage.ByRootOptions{MaxNodes: *maxN, Workers: *workers, Progress: progressLog}})
	if err != nil {
		return fail(fmt.Errorf("%w (run gem.ctl upgrade again to go on)", err))
	}
	fmt.Printf("%s upgraded in %v: %s\n", dataDir, time.Since(start).Round(time.Second), stats)
	storage.VerifyProgress = progressLog
	defer func() { storage.VerifyProgress = nil }()
	rep, err := st.Verify(false)
	if err != nil {
		return fail(err)
	}
	fmt.Printf("verify: listings=%d blobs=%d entries=%d stored_bytes=%d\n", rep.Listings, rep.Blobs, rep.Entries, rep.StoredBytes)
	for _, p := range rep.Problems {
		fmt.Println("  " + p)
	}
	if !rep.OK() {
		fmt.Println("PROBLEMS FOUND: restore the backup taken before")
		return 1
	}
	fmt.Println("OK")
	return 0
}
