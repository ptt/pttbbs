// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"bof-site/service/gem/legacy"
	"bof/service/gem/config"
	"bof/service/gem/storage"
)

// upgrade: gem.ctl upgrade [-strip-nul] [-max-entries N] [-workers N]
// [-to <new data_dir>] [<data_dir>]: storage.Upgrade on a database gem.svc
// does not have open, or storage.UpgradeTo into a new one.
func upgrade(args []string, bbsHome string) int {
	fs := flag.NewFlagSet("upgrade", flag.ContinueOnError)
	stripNUL := fs.Bool("strip-nul", false, "drop the NUL bytes of text contents (old disk damage)")
	maxN := fs.Int("max-entries", 20000, "entries of a unit at most (big ones are split by directory)")
	workers := fs.Int("workers", 0, "units worked out at once (default 8; -to: contents converted at once, default the CPUs)")
	to := fs.String("to", "", "write a new database in this data directory, the old one left as it is")
	if err := fs.Parse(args); err != nil || fs.NArg() > 1 {
		fmt.Fprintln(os.Stderr, "Usage: gem.ctl upgrade [-strip-nul] [-max-entries N] [-workers N] [-to <new data_dir>] [<data_dir>|<backup copy>]")
		fmt.Fprintln(os.Stderr, "  the database to layout 4 (UTF-8, fields of fileheader_t), gem.svc stopped;")
		fmt.Fprintln(os.Stderr, "  with -to, written anew into <new data_dir> (much faster; needs room for both)")
		return 2
	}
	dataDir := fs.Arg(0)
	if dataDir == "" {
		if ping(cl.Socket) == nil {
			return fail(errors.New("gem.svc is running: stop it first (gem.ctl stop)"))
		}
		dataDir = config.DataDir(bbsHome)
	}
	// A data directory, or a copy of a backup (index/, contents/), e.g. to
	// try it while gem.svc runs (Pebble refuses a database in use).
	opts := storage.Options{Dir: config.PebbleDir(dataDir), NoReaper: true, Upgrade: true}
	if isDir(filepath.Join(dataDir, "index")) && isDir(filepath.Join(dataDir, "contents")) {
		opts.Dir, opts.ContentsDir = filepath.Join(dataDir, "index"), filepath.Join(dataDir, "contents")
	}
	start := time.Now()
	uo := storage.UpgradeOptions{StripNUL: *stripNUL, Records: legacy.Records{},
		ByRoot: storage.ByRootOptions{MaxNodes: *maxN, Workers: *workers, Progress: progressLog}}
	if *to != "" {
		return upgradeTo(opts, *to, uo, start)
	}
	st, err := storage.Open(opts)
	if err != nil {
		return fail(err)
	}
	defer st.Close()
	stats, err := storage.Upgrade(st, uo)
	if err != nil {
		return fail(fmt.Errorf("%w (run gem.ctl upgrade again to go on)", err))
	}
	fmt.Printf("%s upgraded in %v: %s\n", dataDir, time.Since(start).Round(time.Second), stats)
	return verifyUpgraded(st)
}

// upgradeTo writes the database of opts anew into the data directory to,
// which must not have one.
func upgradeTo(opts storage.Options, to string, uo storage.UpgradeOptions, start time.Time) int {
	if _, err := os.Stat(config.PebbleDir(to)); err == nil {
		return fail(fmt.Errorf("%s has a database already", config.PebbleDir(to)))
	}
	opts.ReadOnly, opts.CacheMB = true, 1024
	src, err := storage.Open(opts)
	if err != nil {
		return fail(err)
	}
	defer src.Close()
	dst, err := storage.Open(storage.Options{Dir: config.PebbleDir(to), NoReaper: true, CacheMB: 1024})
	if err != nil {
		return fail(err)
	}
	stats, err := storage.UpgradeTo(src, dst, uo)
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fail(fmt.Errorf("%w (remove %s and run it again)", err, to))
	}
	fmt.Printf("%s written in %v: %s\n", to, time.Since(start).Round(time.Second), stats)
	dst, err = storage.Open(storage.Options{Dir: config.PebbleDir(to), NoReaper: true})
	if err != nil {
		return fail(err)
	}
	defer dst.Close()
	return verifyUpgraded(dst)
}

func verifyUpgraded(st *storage.Store) int {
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
