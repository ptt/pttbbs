// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"pttbbs/big5uao"
	"pttbbs/gem/config"
	"pttbbs/gem/storage"
)

// convertDB copies a backup, or the data directory of a gem.svc stopped,
// into a new data directory with every content converted; the operator
// then swaps the databases.
func convertDB(args []string) int {
	fset := flag.NewFlagSet("convert", flag.ContinueOnError)
	fset.Usage = func() {
		fmt.Fprintln(fset.Output(), "Usage: gem.ctl convert -sgr66 <backup_dir|data_dir> <new_data_dir>")
		fset.PrintDefaults()
	}
	sgr66 := fset.Bool("sgr66", false, "rewrite the Big5 characters split by colors as SGR 66")
	if err := fset.Parse(args); err != nil {
		return 2
	}
	if fset.NArg() != 2 || !*sgr66 {
		fset.Usage()
		return 2
	}
	if !storageBig5 {
		return fail(errors.New("convert -sgr66: the storage of this site is not Big5"))
	}
	from, to := fset.Arg(0), fset.Arg(1)
	if _, err := os.Stat(config.PebbleDir(to)); err == nil {
		return fail(fmt.Errorf("%s exists: convert into a new directory", config.PebbleDir(to)))
	}

	var src *storage.Store
	var err error
	if _, serr := os.Stat(config.PebbleDir(from)); serr == nil {
		// gem.svc must not write it meanwhile.
		if ping(cl.Socket) == nil {
			return fail(errors.New("gem.svc is running: stop it, or convert a backup"))
		}
		src, err = storage.Open(storage.Options{Dir: config.PebbleDir(from), ReadOnly: true})
	} else {
		src, err = storage.OpenBackup(from)
	}
	if err != nil {
		return fail(err)
	}
	defer src.Close()
	dst, err := storage.Open(storage.Options{Dir: config.PebbleDir(to), NoReaper: true})
	if err != nil {
		return fail(err)
	}
	defer dst.Close()

	start := time.Now()
	logf := func(msg string) {
		fmt.Fprintf(os.Stderr, "%s %s\n", time.Now().Format("15:04:05"), msg)
	}
	st, err := storage.Convert(src, dst, big5uao.MergeSGR66, logf)
	if err != nil {
		return fail(err)
	}
	fmt.Printf("%s converted into %s in %v: %s\n", from, to, time.Since(start).Round(time.Second), st)

	storage.VerifyProgress = logf
	defer func() { storage.VerifyProgress = nil }()
	rep, err := dst.Verify(false)
	if err != nil {
		return fail(err)
	}
	fmt.Printf("%s: listings=%d blobs=%d entries=%d stored_bytes=%d pending=%d\n",
		to, rep.Listings, rep.Blobs, rep.Entries, rep.StoredBytes, rep.Pending)
	for _, p := range rep.Problems {
		fmt.Println("  " + p)
	}
	if !rep.OK() {
		fmt.Println("PROBLEMS FOUND")
		return 1
	}
	fmt.Println("OK; to use it, stop gem.svc and swap gem.pebble and contents.pebble of the data directory")
	return 0
}
