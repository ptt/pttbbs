// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// stash.svc keeps flat (root, name) -> value entries for person:<id>,
// community:<id>, and site roots in $BBSHOME/db/stash.db/.
package main

import (
	"log"
	"os"

	"bof/lib/svcmain"
	"bof/service/stash/daemon"
	"bof/service/stash/store"
)

var defaultBBSHome = "/home/bbs"

func main() {
	app := svcmain.New("stash.svc", svcmain.Options{
		HomeFlag:    "bbshome",
		HomeEnv:     "BBSHOME",
		DefaultHome: defaultBBSHome,
		HomeLabel:   "$BBSHOME",
	})
	app.Parse(nil)

	sock := daemon.SocketPath(app.Home)
	app.DaemonizeIfNeeded(sock, svcmain.ForkOptions{}, 1)
	if f := app.SetupLog(); f != nil {
		defer f.Close()
	}

	st, err := store.Open(store.Path(app.Home), store.Options{})
	if err != nil {
		log.Fatalf("[stash.svc] open %s: %v", store.Path(app.Home), err)
	}
	srv := daemon.NewServer(st)
	srv.Verbose = app.Verbose
	if err := srv.Listen(sock); err != nil {
		_ = st.Close()
		log.Fatalf("[stash.svc] %v", err)
	}
	app.LogConfig()
	log.Printf("[stash.svc] listening on %s, database %s", sock, store.Path(app.Home))

	svcmain.OnSignal(func(os.Signal) {
		log.Printf("[stash.svc] shutting down")
		srv.Stop()
	})
	srv.Serve()
	_ = st.Close()
}
