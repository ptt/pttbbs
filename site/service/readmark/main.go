// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// readmark.svc keeps the read marks of the BBS (bof/readmarks.c) in
// $BBSHOME/db/readmark.db/.
package main

import (
	"cmp"
	"flag"
	"log"
	"net/http"
	_ "net/http/pprof"
	"os"
	"path/filepath"
	rdebug "runtime/debug"
	"time"

	"bof-site/cbbs"
	"bof-site/siteconst"
	"bof/lib/svcmain"
	"bof/service/readmark/daemon"
	"bof/service/readmark/store"
	"bof/siteapi"
)

// defaultBBSHome is set by the Makefile (BBSHOME of pttbbs.conf).
var defaultBBSHome = "/home/bbs"

func main() {
	siteapi.SiteLimits = siteconst.Limits()
	app := svcmain.New("readmark.svc", svcmain.Options{
		HomeFlag:    "bbshome",
		HomeEnv:     "BBSHOME",
		DefaultHome: defaultBBSHome,
		HomeLabel:   "$BBSHOME",
	})
	cacheMB := flag.Int("cache-mb", 512, "Pebble block cache, in MB")
	cacheUsers := flag.Int("cache-users", 100000, "persons whose boards are kept in memory")
	cachePersonsMB := flag.Int("cache-persons-mb", 1024, "memory of the boards kept, in MB")
	syncEvery := flag.Duration("sync-interval", time.Second, "how often saves are synced (below 0: each)")
	walDir := flag.String("wal-dir", "", "WAL directory, e.g. a tmpfs (default: $BBSHOME/tmp/svc/readmark; none: with the database)")
	flushEvery := flag.Duration("flush-interval", 5*time.Minute, "flush the memtable this often: what a machine crash may lose with the WAL on a tmpfs (0: when full)")
	gcPercent := flag.Int("gcpercent", 400, "GOGC: the merges allocate much")
	memLimitMB := flag.Int("memlimit-mb", 0, "Go memory limit in MB, as GOMEMLIMIT; cache-mb is outside it (0: none)")
	pprofAddr := flag.String("pprof-addr", "", "HTTP pprof address (e.g. 127.0.0.1:6061), off if empty")
	app.Parse(nil)

	bbsHome := app.Home
	sock := daemon.SocketPath(bbsHome)
	app.DaemonizeIfNeeded(sock, svcmain.ForkOptions{}, 1)
	if f := app.SetupLog(); f != nil {
		defer f.Close()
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

	tmpfs := filepath.Join(bbsHome, cbbs.SvcTmpPath("readmark"))
	wal := *walDir
	switch wal {
	case "":
		wal = tmpfs
	case "none":
		wal = ""
	}
	var srv *daemon.Server
	st, err := store.OpenWith(store.Dir(bbsHome), store.Options{
		WALDir:         wal,
		OldWALDirs:     []string{tmpfs},
		FlushEvery:     *flushEvery,
		CacheMB:        *cacheMB,
		CacheUsers:     *cacheUsers,
		CachePersonsMB: *cachePersonsMB,
		SyncEvery:      *syncEvery,
	})
	if err != nil {
		log.Fatalf("[readmark.svc] open %s: %v", store.Dir(bbsHome), err)
	}
	srv = daemon.NewServer(st)
	srv.Verbose = app.Verbose
	// The board list needs the last post of each board (BBS_GET_UNREAD_BOARDS).
	if shm, err := cbbs.AttachSHM(); err != nil {
		log.Printf("[readmark.svc] no SHM, which boards are unread is not known: %v", err)
	} else {
		srv.LastPostTimes = shm.LastPostTimes
	}
	if err := srv.Listen(sock); err != nil {
		st.Close()
		log.Fatalf("[readmark.svc] %v", err)
	}
	app.LogConfig()
	log.Printf("[readmark.svc] listening on %s, database %s, WAL %s", sock, store.Dir(bbsHome), cmp.Or(wal, "with it"))

	svcmain.OnSignal(func(os.Signal) {
		log.Printf("[readmark.svc] shutting down")
		srv.Stop()
	})
	if *pprofAddr != "" {
		go func() {
			log.Printf("[readmark.svc] pprof on %s: %v", *pprofAddr, http.ListenAndServe(*pprofAddr, nil))
		}()
	}
	go srv.LogStats(time.Minute)
	srv.Serve()
	st.Close()
}
