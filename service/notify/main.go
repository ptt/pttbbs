// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"cmp"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"pttbbs/notify/config"
	"pttbbs/notify/daemon"
	"pttbbs/notify/store"
)

var defaultBBSHome = "/home/bbs"

func main() {
	bbsHome := flag.String("bbshome", cmp.Or(os.Getenv("BBSHOME"), defaultBBSHome), "BBSHOME directory")
	dataDir := flag.String("datadir", "", "data directory (default: $BBSHOME/db/notify.db)")
	socket := flag.String("socket", "", "unix socket path (default: $BBSHOME/run/notify.svc.sock)")
	maxPerUser := flag.Int("max-per-user", config.DefaultMaxPerUser, "max notifications kept per user")
	maxAgeDays := flag.Int("max-age-days", config.DefaultMaxAgeDays, "max age of notifications in days")
	flag.Parse()

	dir := cmp.Or(*dataDir, config.Dir(*bbsHome))
	sock := cmp.Or(*socket, config.SocketPath(*bbsHome))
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

	srv := daemon.New(sock, st)
	if err := srv.Start(); err != nil {
		log.Fatalf("start notify.svc: %v", err)
	}
	log.Printf("notify.svc listening on %s (db=%s, max=%d, age=%dd)", sock, dir, *maxPerUser, *maxAgeDays)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	srv.Stop()
}
