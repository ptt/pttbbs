// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// poll.svc keeps the board polls (mbbsd/poll.c) in
// $BBSHOME/db/poll.db/, closes each when its time is up, and runs
// bin/pollreport to post the reports.
package main

import (
	"flag"
	"log"
	"os"
	"path/filepath"

	"bof/lib/svcmain"
	"bof/service/poll/daemon"
	"bof/service/poll/store"
)

// defaultBBSHome is set by the Makefile (BBSHOME of pttbbs.conf).
var defaultBBSHome = "/home/bbs"

func main() {
	app := svcmain.New("poll.svc", svcmain.Options{
		HomeFlag:    "bbshome",
		HomeEnv:     "BBSHOME",
		DefaultHome: defaultBBSHome,
		HomeLabel:   "$BBSHOME",
	})
	reportCmd := flag.String("report-cmd", "", "posts the reports of closed polls (default: $BBSHOME/bin/pollreport; none: no reports)")
	app.Parse(nil)

	sock := daemon.SocketPath(app.Home)
	app.DaemonizeIfNeeded(sock, svcmain.ForkOptions{}, 1)
	if f := app.SetupLog(); f != nil {
		defer f.Close()
	}

	st, err := store.Open(store.Path(app.Home))
	if err != nil {
		log.Fatalf("[poll.svc] open %s: %v", store.Path(app.Home), err)
	}
	srv := daemon.NewServer(st)
	srv.Verbose = app.Verbose
	switch *reportCmd {
	case "":
		srv.ReportCmd = filepath.Join(app.Home, "bin", "pollreport")
	case "none":
	default:
		srv.ReportCmd = *reportCmd
	}
	srv.ReportDir = app.Home
	srv.BackupDir = filepath.Join(store.Dir(app.Home), "backup")
	if err := srv.Listen(sock); err != nil {
		st.Close()
		log.Fatalf("[poll.svc] %v", err)
	}
	app.LogConfig()
	log.Printf("[poll.svc] listening on %s, database %s", sock, store.Path(app.Home))

	svcmain.OnSignal(func(os.Signal) {
		log.Printf("[poll.svc] shutting down")
		srv.Stop()
	})
	go srv.CloseDue()
	go srv.Report()
	srv.Serve()
	st.Close()
}
