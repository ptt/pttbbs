// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"

	"pttbbs/bbs"
	"pttbbs/nest/config"
	"pttbbs/nest/storage"
)

// nest.ctl dump: the posts (and optionally comments and votes) of the
// engine data dirs or a backup as JSON Lines on stdout, for jq or scripts;
// read only and without nest.svc (see storage.Dump).
func dump(args []string) int {
	fset := flag.NewFlagSet("dump", flag.ContinueOnError)
	fset.Usage = func() {
		fmt.Fprintln(fset.Output(), "Usage: nest.ctl dump [flags] [community|#id ...]   (all communities if none)")
		fmt.Fprintln(fset.Output(), "  JSON Lines on stdout: \"post\" lines, each followed by its \"comment\" and \"vote\" lines.")
		fmt.Fprintln(fset.Output(), "  Pebble cannot be opened while nest.svc runs: dump a backup (nest.ctl backup NAME).")
		fset.PrintDefaults()
	}
	dirFlag := fset.String("dir", "", "comma-separated engine data `dirs` or backup dirs (with posts.pebble or shard-N/; globs allowed)\n(default: the data dirs of the engines in nest.svc.conf)")
	comments := fset.Bool("comments", false, "also dump the comments")
	votes := fset.Bool("votes", false, "also dump the votes")
	body := fset.Bool("body", false, "include the post bodies")
	ip := fset.Bool("ip", false, "include the IPs of comments and votes")
	if err := fset.Parse(args); err != nil {
		return 2
	}

	var raw []string
	live := *dirFlag == ""
	if live {
		raw = engineDataDirs()
	} else {
		for _, d := range strings.Split(*dirFlag, ",") {
			if d = strings.TrimSpace(d); d == "" {
				continue
			}
			if m, _ := filepath.Glob(d); len(m) > 0 {
				raw = append(raw, m...)
			} else {
				raw = append(raw, d)
			}
		}
	}
	dirs, err := storage.ExpandVerifyDirs(raw)
	if err != nil {
		fmt.Fprintf(os.Stderr, "dump: %v\n", err)
		return 2
	}
	communities := storage.FindCommunitiesDB(dirs)
	if communities == "" {
		fmt.Fprintln(os.Stderr, "dump: warning: no communities.db; every community name is \"\"")
	}

	// Stop cleanly on ^C or a closed pipe (| head): a killed dump leaves
	// LOCK files in the backup.
	var stop atomic.Bool
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM, syscall.SIGPIPE)
	go func() {
		<-sigs
		stop.Store(true)
	}()

	out := bufio.NewWriterSize(os.Stdout, 1<<20)
	st, err := storage.Dump(out, storage.DumpOptions{
		Dirs:          dirs,
		CommunitiesDB: communities,
		Communities:   fset.Args(),
		Comments:      *comments,
		Votes:         *votes,
		Body:          *body,
		IP:            *ip,
		Stop:          stop.Load,
	})
	if ferr := out.Flush(); err == nil {
		err = ferr
	}
	if errors.Is(err, storage.ErrDumpStopped) || errors.Is(err, syscall.EPIPE) {
		return 1 // interrupted, or the reader went away
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "dump: %v\n", err)
		if live && errors.Is(err, syscall.EAGAIN) {
			fmt.Fprintln(os.Stderr, "dump: nest.svc holds the data dirs; take a backup (nest.ctl backup NAME) and use -dir <data dir>/backup/NAME")
		}
		return 1
	}
	fmt.Fprintf(os.Stderr, "dump: %d posts, %d comments, %d votes from %d dir(s)", st.Posts, st.Comments, st.Votes, len(dirs))
	if st.UnknownCommunity > 0 {
		fmt.Fprintf(os.Stderr, "; %d posts of communities not in communities.db", st.UnknownCommunity)
	}
	fmt.Fprintln(os.Stderr)
	return 0
}

// engineDataDirs returns the data dirs of the engines as nest.svc finds them.
func engineDataDirs() []string {
	bbshome := bbs.BBSHome()
	if bbshome == "" {
		bbshome = "/home/bbs"
	}
	cfg := config.DefaultConfig(bbshome)
	if path := config.FindConfigFile("", bbshome); path != "" {
		if loaded, err := config.LoadConfigFile(path, bbshome); err == nil {
			cfg = loaded
		} else {
			fmt.Fprintf(os.Stderr, "dump: warning: %s: %v; using the defaults\n", path, err)
		}
	}
	var dirs []string
	for _, e := range cfg.Engines {
		d := e.DataDir
		if d == "" {
			d = config.DataDir(bbshome)
		}
		dirs = append(dirs, d)
	}
	if len(dirs) == 0 {
		dirs = append(dirs, config.DataDir(bbshome))
	}
	return dirs
}
