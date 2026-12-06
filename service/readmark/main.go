// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// readmark.svc keeps the read marks of the BBS (bof/readmarks.c with
// CONFIG_READMARK) in $BBSHOME/db/readmark.db/.
package main

import (
	"cmp"
	"flag"
	"fmt"
	"log"
	"net/http"
	_ "net/http/pprof"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	rdebug "runtime/debug"
	"strings"
	"syscall"
	"time"

	"pttbbs/bbs"
	"pttbbs/readmark/daemon"
	"pttbbs/readmark/store"
	"pttbbs/svcconf"
)

// defaultBBSHome is set by the Makefile (BBSHOME of pttbbs.conf).
var defaultBBSHome = "/home/bbs"

// homeOf is the BBSHOME of -bbshome in args, else $BBSHOME, else as built.
func homeOf(args []string) string {
	for i, a := range args {
		if (a == "-bbshome" || a == "--bbshome") && i+1 < len(args) {
			return args[i+1]
		}
		if k, v, ok := strings.Cut(a, "="); ok && (k == "-bbshome" || k == "--bbshome") {
			return v
		}
	}
	if h := os.Getenv("BBSHOME"); h != "" {
		return h
	}
	return defaultBBSHome
}

func main() {
	// $BBSHOME/etc/readmark.svc.conf: flags, before those given here.
	conf, confErr := svcconf.Load(homeOf(os.Args[1:]), "readmark.svc", os.Args[1:], nil)
	flag.String("conf", conf.Path, "config file (default: $BBSHOME/etc/readmark.svc.conf; none: no file)")
	flag.String("c", conf.Path, "same as -conf")
	bbsHome := flag.String("bbshome", "", "BBSHOME (default: $BBSHOME, else as built)")
	logPath := flag.String("log", "", "log file (default: $BBSHOME/log/readmark.svc.log)")
	debug := flag.Bool("D", false, "debug: stay in the foreground, log to stdout")
	daemonize := flag.Bool("d", true, "daemonize")
	verbose := flag.Bool("v", false, "log each request")
	cacheMB := flag.Int("cache-mb", 512, "Pebble block cache, in MB")
	cacheUsers := flag.Int("cache-users", 100000, "persons whose boards are kept in memory")
	cachePersonsMB := flag.Int("cache-persons-mb", 1024, "memory of the boards kept, in MB")
	syncEvery := flag.Duration("sync-interval", time.Second, "how often saves are synced (below 0: each)")
	walDir := flag.String("wal-dir", "", "WAL directory, e.g. a tmpfs (default: $BBSHOME/tmp/svc/readmark; none: with the database)")
	flushEvery := flag.Duration("flush-interval", 5*time.Minute, "flush the memtable this often: what a machine crash may lose with the WAL on a tmpfs (0: when full)")
	gcPercent := flag.Int("gcpercent", 400, "GOGC: the merges allocate much")
	memLimitMB := flag.Int("memlimit-mb", 0, "Go memory limit in MB, as GOMEMLIMIT; cache-mb is outside it (0: none)")
	pprofAddr := flag.String("pprof-addr", "", "HTTP pprof address (e.g. 127.0.0.1:6061), off if empty")
	flag.CommandLine.Parse(append(conf.Args, os.Args[1:]...))

	if *bbsHome == "" {
		if *bbsHome = os.Getenv("BBSHOME"); *bbsHome == "" {
			*bbsHome = defaultBBSHome
		}
	}
	sock := daemon.SocketPath(*bbsHome)
	if *debug {
		*daemonize = false
	}
	if *daemonize {
		if daemon.IsSocketOccupied(sock) {
			fmt.Fprintf(os.Stderr, "[readmark.svc] %s is in use by another instance\n", sock)
			os.Exit(1)
		}
		if err := forkDaemon(); err != nil {
			fmt.Fprintf(os.Stderr, "[readmark.svc] daemonize: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}

	if !*debug {
		if *logPath == "" {
			*logPath = filepath.Join(*bbsHome, "log", "readmark.svc.log")
		}
		os.MkdirAll(filepath.Dir(*logPath), 0755)
		if f, err := os.OpenFile(*logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644); err == nil {
			log.SetOutput(f)
			defer f.Close()
		}
	}

	if *gcPercent > 0 {
		rdebug.SetGCPercent(*gcPercent)
	}
	if *memLimitMB > 0 {
		rdebug.SetMemoryLimit(int64(*memLimitMB) << 20)
		// Without room for garbage above the persons kept, GC runs nonstop.
		if *memLimitMB < *cachePersonsMB*3/2 {
			log.Printf("[readmark.svc] memlimit-mb %d is below 1.5x cache-persons-mb %d", *memLimitMB, *cachePersonsMB)
		}
	}

	tmpfs := filepath.Join(*bbsHome, bbs.SvcTmpPath("readmark"))
	wal := *walDir
	switch wal {
	case "":
		wal = tmpfs
	case "none":
		wal = ""
	}
	var srv *daemon.Server
	st, err := store.OpenWith(store.Dir(*bbsHome), store.Options{
		WALDir:         wal,
		OldWALDirs:     []string{tmpfs},
		FlushEvery:     *flushEvery,
		CacheMB:        *cacheMB,
		CacheUsers:     *cacheUsers,
		CachePersonsMB: *cachePersonsMB,
		SyncEvery:      *syncEvery,
		BRCFile:        brcFile(*bbsHome),
		OnBRCMerge: func(d time.Duration, boards, bytes int) {
			srv.Record("brc_merge", d, boards, bytes)
		},
	})
	if err != nil {
		log.Fatalf("[readmark.svc] open %s: %v", store.Dir(*bbsHome), err)
	}
	srv = daemon.NewServer(st)
	srv.Verbose = *verbose || *debug
	// The board list needs the last post of each board (UNREAD_BOARDS).
	if shm, err := bbs.AttachSHM(); err != nil {
		log.Printf("[readmark.svc] no SHM, UNREAD_BOARDS tells nothing: %v", err)
	} else {
		srv.LastPostTimes = shm.LastPostTimes
	}
	if err := srv.Listen(sock); err != nil {
		st.Close()
		log.Fatalf("[readmark.svc] %v", err)
	}
	if confErr != nil {
		log.Printf("[readmark.svc] config %s: %v", conf.Path, confErr)
	} else if conf.Loaded {
		log.Printf("[readmark.svc] config %s", conf.Path)
	}
	log.Printf("[readmark.svc] listening on %s, database %s, WAL %s", sock, store.Dir(*bbsHome), cmp.Or(wal, "with it"))

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sig
		log.Printf("[readmark.svc] shutting down")
		srv.Stop()
	}()
	if *pprofAddr != "" {
		go func() {
			log.Printf("[readmark.svc] pprof on %s: %v", *pprofAddr, http.ListenAndServe(*pprofAddr, nil))
		}()
	}
	go srv.LogStats(time.Minute)
	srv.Serve()
	st.Close()
}

// brcFile finds the .brc3 that brc.c reads: in BRCSTORE_DIR, else the home.
func brcFile(bbsHome string) func(string) string {
	return func(userid string) string {
		store, home := bbs.BRCPaths(userid)
		for _, p := range []string{store, home} {
			if !filepath.IsAbs(p) {
				p = filepath.Join(bbsHome, p)
			}
			if _, err := os.Stat(p); err == nil {
				return p
			}
		}
		return ""
	}
}

func forkDaemon() error {
	exe, err := os.Executable()
	if err != nil {
		exe = os.Args[0]
	}
	var args []string
	for _, a := range os.Args[1:] {
		if a == "-d" || strings.HasPrefix(a, "-d=") || a == "--d" || strings.HasPrefix(a, "--d=") {
			continue
		}
		args = append(args, a)
	}
	cmd := exec.Command(exe, append(args, "-d=false")...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}
