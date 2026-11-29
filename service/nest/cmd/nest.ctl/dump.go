// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"pttbbs/bbs"
	"pttbbs/nest/config"
	"pttbbs/nest/storage"
)

// nest.ctl dump: the posts (and optionally comments and votes) as JSON
// Lines on stdout, for jq or scripts (see storage.Dump). Without -dir it
// dumps a checkpoint that the running nest.svc writes (Pebble locks the live
// dirs) and removes it afterwards; without nest.svc, the data dirs.
func dump(args []string) int {
	return runDump(args, os.Stdout)
}

func runDump(args []string, stdout io.Writer) int {
	fset := flag.NewFlagSet("dump", flag.ContinueOnError)
	fset.Usage = func() {
		fmt.Fprintln(fset.Output(), "Usage: nest.ctl dump [flags] [community|#id ...]   (all communities if none)")
		fmt.Fprintln(fset.Output(), "  JSON Lines on stdout: \"post\" lines, each followed by its \"comment\" and \"vote\" lines.")
		fmt.Fprintln(fset.Output(), "  Without -dir: a checkpoint of the running nest.svc (removed afterwards), else its data dirs.")
		fset.PrintDefaults()
	}
	dirFlag := fset.String("dir", "", "comma-separated engine data `dirs` or backup dirs (with posts.pebble or shard-N/; globs allowed)")
	comments := fset.Bool("comments", false, "also dump the comments")
	votes := fset.Bool("votes", false, "also dump the votes")
	body := fset.Bool("body", false, "include the post bodies")
	ip := fset.Bool("ip", false, "include the IPs of comments and votes")
	if err := fset.Parse(args); err != nil {
		return 2
	}

	// Stop cleanly on ^C or a closed pipe (| head): a killed dump leaves
	// LOCK files, or a whole checkpoint, behind.
	var stop atomic.Bool
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM, syscall.SIGPIPE)
	defer signal.Stop(sigs)
	go func() {
		if _, ok := <-sigs; ok {
			stop.Store(true)
		}
	}()

	var raw []string
	live := false
	switch {
	case *dirFlag != "":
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
	case ping(getSocketPath()) == nil:
		cps, err := takeCheckpoint(fmt.Sprintf("dump-%d-%d", os.Getpid(), time.Now().Unix()))
		defer removeCheckpoint(cps)
		if err != nil {
			fmt.Fprintf(os.Stderr, "dump: checkpoint: %v\n", err)
			return 1
		}
		raw = cps
	default:
		live = true
		raw = engineDataDirs()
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

	out := bufio.NewWriterSize(stdout, 1<<20)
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
			fmt.Fprintln(os.Stderr, "dump: the data dirs are in use (nest.svc not answering?); use -dir with a backup")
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

// takeCheckpoint asks nest.svc for the named backup (as nest.ctl backup
// does) and returns the dirs written, one per engine.
func takeCheckpoint(name string) ([]string, error) {
	resp, payload, err := sendCmd("BACKUP "+name+"\n", nil)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(resp, "OK") {
		return nil, fmt.Errorf("%s", resp)
	}
	var dirs []string
	for _, l := range strings.Split(string(payload), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			dirs = append(dirs, l)
		}
	}
	if len(dirs) == 0 {
		return nil, fmt.Errorf("nest.svc reported no backup dirs")
	}
	return dirs, nil
}

// removeCheckpoint removes what takeCheckpoint made, and nothing else.
func removeCheckpoint(dirs []string) {
	for _, d := range dirs {
		if !strings.HasPrefix(filepath.Base(d), "dump-") {
			continue
		}
		if err := os.RemoveAll(d); err != nil {
			fmt.Fprintf(os.Stderr, "dump: remove %s: %v\n", d, err)
		}
	}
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
