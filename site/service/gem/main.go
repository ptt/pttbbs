// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// gem.svc keeps the gem areas (精華區, man/) of the boards in a Pebble
// database, as copy-on-write trees (see package storage), and serves them on
// a UNIX socket (see package protocol).
package main

import (
	"cmp"
	"flag"
	"fmt"
	"log"
	"net/http"
	_ "net/http/pprof"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"runtime/pprof"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"bof-site/cbbs"
	"bof-site/fhdr"
	"bof-site/service/gem/legacy"
	"bof-site/siteconst"
	"bof/lib/filecache"
	"bof/lib/svcmain"
	"bof/lib/svcrpc"
	"bof/service/gem/config"
	"bof/service/gem/daemon"
	"bof/service/gem/storage"
	"bof/siteapi"
)

var (
	flagConfig  = flag.String("config", "", "Path to gem.svc.conf (default: $BBSHOME/etc/gem.svc.conf)")
	flagBBSHome = flag.String("bbshome", "", "Path to BBSHOME (default: as built)")
	flagDataDir = flag.String("datadir", "", "Where the database is kept (default: $BBSHOME/db/gem.db)")
	flagSocket  = flag.String("socket", "", "UNIX socket (default: $BBSHOME/run/gem.svc.sock)")
	flagLog     = flag.String("log", "", "Log file (default: $BBSHOME/log/gem.svc.log)")
	flagDebug   = flag.Bool("D", false, "Debug: stay in the foreground and log to stdout")
	flagDaemon  = flag.Bool("d", true, "Fork into the background once started")
	flagCacheMB = flag.Int("cache-mb", 0, "Pebble block cache in MB (default: config or 128)")
	flagWorkers = flag.Int("workers", 0, "Files read in parallel by an import (default: config or 8)")
	flagPprof   = flag.String("pprof", "", "Serve Go's pprof on this address (e.g. localhost:6060), to profile")
	flagGC      = flag.Int("gcpercent", 400, "GOGC: garbage collected when the heap grows by this percent (imports read much)")
)

func init() {
	flag.BoolVar(flagDebug, "debug", false, "Alias for -D")
	flag.StringVar(flagConfig, "c", "", "Alias for -config")
}

// goroutines are the stacks of all goroutines.
func goroutines() string {
	var b strings.Builder
	pprof.Lookup("goroutine").WriteTo(&b, 2)
	return b.String()
}

// raiseFDLimit raises RLIMIT_NOFILE (up to 65536): the two Pebble
// databases keep a quarter of it open each.
func raiseFDLimit() {
	var rlim unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NOFILE, &rlim); err != nil {
		return
	}
	target := uint64(65536)
	if rlim.Max < target {
		target = rlim.Max
	}
	if rlim.Cur < target {
		rlim.Cur = target
		_ = unix.Setrlimit(unix.RLIMIT_NOFILE, &rlim)
	}
}

func main() {
	siteapi.SiteLimits, siteapi.Legacy = siteconst.Limits(), fhdr.NewLegacy()
	flag.Parse()
	if err := cbbs.CheckFileheader(); err != nil {
		fmt.Fprintf(os.Stderr, "[gem.svc] %v\n", err)
		os.Exit(1)
	}
	raiseFDLimit()
	bbsHome := *flagBBSHome
	if bbsHome == "" {
		bbsHome = cbbs.BBSHome()
	}
	cfg, err := config.Load(config.Path(*flagConfig, bbsHome), bbsHome)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[gem.svc] %v\n", err)
		os.Exit(1)
	}
	if *flagDataDir != "" {
		cfg.DataDir = *flagDataDir
	}
	if *flagSocket != "" {
		cfg.UnixSocket = *flagSocket
	}
	if *flagLog != "" {
		cfg.LogPath = *flagLog
	}
	if *flagCacheMB > 0 {
		cfg.CacheMB = *flagCacheMB
	}
	if *flagWorkers > 0 {
		cfg.Workers = *flagWorkers
	}
	if *flagDebug {
		*flagDaemon = false
	}

	if *flagDaemon {
		if svcrpc.IsSocketOccupied(cfg.UnixSocket) {
			fmt.Fprintf(os.Stderr, "[gem.svc] %s is already served by another instance\n", cfg.UnixSocket)
			os.Exit(1)
		}
		if err := svcmain.ForkDaemon(svcmain.ForkOptions{LogPath: cfg.LogPath}); err != nil {
			fmt.Fprintf(os.Stderr, "[gem.svc] cannot fork: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("[gem.svc] Starting PTT BBS Gem Service in background...")
		os.Exit(0)
	}

	if *flagDebug {
		log.SetOutput(os.Stdout)
	} else if cfg.LogPath != "" {
		_, _ = svcmain.OpenLog(cfg.LogPath)
	}
	log.Printf("[gem.svc] BBSHOME %s, data %s, quota %v (%d boards with their own)", bbsHome, cfg.DataDir, cfg.Quota, len(cfg.Boards))

	if err := os.MkdirAll(cfg.DataDir, 0755); err != nil {
		log.Fatalf("[gem.svc] %v", err)
	}
	st, err := storage.Open(storage.Options{
		Dir:     config.PebbleDir(cfg.DataDir),
		CacheMB: cfg.CacheMB,
		Limits:  cfg.LimitsFor,
	})
	if err != nil {
		log.Fatalf("[gem.svc] cannot open %s: %v", cfg.DataDir, err)
	}
	// gem.ctl verify runs here: its progress goes to the log.
	storage.VerifyProgress = func(msg string) { log.Printf("[gem.svc] verify: %s", msg) }
	if *flagGC > 0 {
		debug.SetGCPercent(*flagGC)
	}
	if *flagPprof != "" {
		go func() {
			log.Printf("[gem.svc] pprof on http://%s/debug/pprof/", *flagPprof)
			if err := http.ListenAndServe(*flagPprof, nil); err != nil {
				log.Printf("[gem.svc] pprof: %v", err)
			}
		}()
	}
	var files *filecache.Cache
	if cfg.FileCacheSize > 0 {
		if files, err = filecache.Open(cfg.FileCacheDir, cfg.FileCacheSize); err != nil {
			log.Printf("[gem.svc] no file cache: %v", err)
		} else {
			n, total := files.Stats()
			log.Printf("[gem.svc] file cache %s: %d files, %d of %d bytes", files.Dir, n, total, files.Max)
		}
	}
	codec := fhdr.Codec{StorageUTF8: !cbbs.StorageIsBig5(), MBUTF8: !cbbs.MBIsBig5()}
	srv := daemon.New(daemon.Config{
		BBSHome:    bbsHome,
		UnixSocket: cfg.UnixSocket,
		DataDir:    cfg.DataDir,
		Workers:    cfg.Workers,
		Limits:     cfg.LimitsFor,
		LinkFile:   cfg.LinkFile,
		Files:      files,
		Codec:      codec,
		Legacy:     legacy.NewFiles(bbsHome, codec),
		// Archived by rotatelog (sample/etc/rotatelog.conf).
		StatsLog: filepath.Join(bbsHome, "log", "gem.stats.jsonl"),
	}, st)
	if err := srv.Start(); err != nil {
		st.Close()
		log.Fatalf("[gem.svc] %v", err)
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	s := <-sig
	log.Printf("[gem.svc] %v: stopping (again: log the goroutines; a third time: exit)", s)
	go func() {
		<-sig
		log.Printf("[gem.svc] still stopping: %s; the goroutines:\n%s", cmp.Or(srv.Running(), "no command running"), goroutines())
		<-sig
		// Pebble recovers what was written from its WAL.
		log.Printf("[gem.svc] exiting without closing the database")
		os.Exit(1)
	}()
	start := time.Now()
	srv.Stop()
	served := time.Since(start)
	if err := st.Close(); err != nil {
		log.Printf("[gem.svc] closing the database: %v", err)
	}
	os.Remove(cfg.UnixSocket)
	log.Printf("[gem.svc] stopped in %v (commands %v, database %v)", time.Since(start).Round(time.Millisecond),
		served.Round(time.Millisecond), (time.Since(start) - served).Round(time.Millisecond))
}
