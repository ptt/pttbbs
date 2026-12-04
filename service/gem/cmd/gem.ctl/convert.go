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

// convertDB copies a backup, or the data directory of a gem.svc stopped,
// into a new data directory with every content converted; the operator
// then swaps the databases.
func convertDB(args []string) int {
	fset := flag.NewFlagSet("convert", flag.ContinueOnError)
	fset.Usage = func() {
		fmt.Fprintln(fset.Output(), "Usage: gem.ctl convert [-sgr66|-to utf8|big5] [-strip-nul] <backup_dir|data_dir> <new_data_dir>")
		fset.PrintDefaults()
	}
	sgr66 := fset.Bool("sgr66", false, "keep Big5, rewrite the characters split by colors as SGR 66")
	toEnc := fset.String("to", "", "convert the text to `utf8` (split characters as SGR 66) or big5 ('?' for what Big5-UAO lacks)")
	stripNUL := fset.Bool("strip-nul", false, "drop the NUL bytes of text contents (blocks zeroed by old disk damage)")
	if err := fset.Parse(args); err != nil {
		return 2
	}
	if fset.NArg() != 2 || (*sgr66 && *toEnc != "") || (!*sgr66 && *toEnc == "" && !*stripNUL) {
		fset.Usage()
		return 2
	}
	var conv storage.Converter
	var ec *storage.EncodingConverter
	// Empty: as the source is, kept.
	fromEnc, dstEnc := "", ""
	switch {
	case *toEnc == "" && !*sgr66:
	case *sgr66:
		fromEnc, dstEnc = storage.EncodingBig5, storage.EncodingBig5
		conv = storage.MergeSGR66()
	case *toEnc == storage.EncodingUTF8 || *toEnc == storage.EncodingBig5:
		ec = &storage.EncodingConverter{To: *toEnc}
		conv, _ = ec.Converter()
		fromEnc, dstEnc = storage.EncodingBig5, *toEnc
		if dstEnc == storage.EncodingBig5 {
			fromEnc = storage.EncodingUTF8
		}
	default:
		return fail(fmt.Errorf("convert -to %q: utf8 or big5", *toEnc))
	}
	var ns *storage.NULStripper
	if *stripNUL {
		ns = &storage.NULStripper{}
		conv = ns.Wrap(conv)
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
	if fromEnc == "" {
		fromEnc, dstEnc = src.Encoding(), src.Encoding()
	}
	if src.Encoding() != fromEnc {
		return fail(fmt.Errorf("%s is in %s, not %s", from, src.Encoding(), fromEnc))
	}
	dst, err := storage.Open(storage.Options{Dir: config.PebbleDir(to), NoReaper: true, Encoding: dstEnc})
	if err != nil {
		return fail(err)
	}
	defer dst.Close()

	start := time.Now()
	logf := func(msg string) {
		fmt.Fprintf(os.Stderr, "%s %s\n", time.Now().Format("15:04:05"), msg)
	}
	st, err := storage.Convert(src, dst, conv, logf)
	if err != nil {
		return fail(err)
	}
	fmt.Printf("%s converted into %s in %v: %s\n", from, to, time.Since(start).Round(time.Second), st)
	if ns != nil {
		fmt.Printf("strip-nul: %s\n", ns)
	}
	if ec != nil {
		fmt.Printf("encoding: %s\n", ec)
	}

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
	if site := map[bool]string{true: storage.EncodingBig5, false: storage.EncodingUTF8}[storageBig5]; site != dstEnc {
		fmt.Printf("Note: this build stores %s; gem.svc refuses a database in %s until rebuilt for it\n", site, dstEnc)
	}
	return 0
}
