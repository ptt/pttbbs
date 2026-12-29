// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"cmp"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"bof/lib/svcmain"
	"bof/lib/svcrpc"
	"bof/service/notify/config"
	"bof/service/notify/daemon"
	"bof/service/notify/store"
)

var defaultBBSHome = "/home/bbs"

func main() {
	bbsHome := flag.String("bbshome", cmp.Or(os.Getenv("BBSHOME"), defaultBBSHome), "BBSHOME directory")
	dataDir := flag.String("datadir", "", "data directory (default: $BBSHOME/db/notify.db)")
	socket := flag.String("socket", "", "unix socket path (default: $BBSHOME/run/notify.svc.sock)")
	maxPerUser := flag.Int("max-per-user", config.DefaultMaxPerUser, "max notifications kept per user")
	maxAgeDays := flag.Int("max-age-days", config.DefaultMaxAgeDays, "max age of notifications in days")
	logPath := flag.String("log", "", "log file (default: $BBSHOME/log/notify.svc.log)")
	debug := flag.Bool("D", false, "debug: stay in the foreground, log to stderr")
	daemonize := flag.Bool("d", true, "daemonize")
	flag.Parse()

	dir := cmp.Or(*dataDir, config.Dir(*bbsHome))
	sock := cmp.Or(*socket, config.SocketPath(*bbsHome))
	// Checked before the store is opened, which the other instance uses.
	if svcrpc.IsSocketOccupied(sock) {
		fmt.Fprintf(os.Stderr, "[notify.svc] %s is in use by another instance\n", sock)
		os.Exit(1)
	}
	if *daemonize && !*debug {
		if err := svcmain.ForkDaemon(svcmain.ForkOptions{}); err != nil {
			fmt.Fprintf(os.Stderr, "[notify.svc] daemonize: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if !*debug {
		path := cmp.Or(*logPath, filepath.Join(*bbsHome, "log", "notify.svc.log"))
		if f, err := svcmain.OpenLog(path); err == nil {
			defer f.Close()
		}
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		log.Fatalf("mkdir %s: %v", dir, err)
	}
	st, err := store.Open(dir, store.Options{
		MaxPerUser: *maxPerUser,
		MaxAgeDays: *maxAgeDays,
	})
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	defer st.Close()

	srv := daemon.New(st)
	if err := srv.Listen(sock); err != nil {
		log.Fatalf("start notify.svc: %v", err)
	}
	log.Printf("notify.svc listening on %s (db=%s, max=%d, age=%dd)", sock, dir, *maxPerUser, *maxAgeDays)

	svcmain.OnSignal(func(os.Signal) { srv.Stop() })
	srv.Serve()
}
