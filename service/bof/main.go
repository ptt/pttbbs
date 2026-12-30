// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// bof.svc is the logic of the BBS as a service. See README.md.
package main

import (
	"log"
	"os"
	"path/filepath"

	"bof-site/content"
	"bof-site/fhdr"
	"bof-site/policy"
	"bof-site/read"
	"bof-site/siteconst"
	"bof/lib/svcmain"
	"bof/service/bof/flow"
	"bof/service/bof/rpc"
	personclient "bof/service/person/client"
	"bof/service/poll/client"
	"bof/siteapi"
	"pttbbs/bof/bbs"
	"pttbbs/bof/rules"
)

// defaultBBSHome is set by the Makefile. libbof has the same built in, so
// unlike other services there is no -bbshome.
var defaultBBSHome = "/home/bbs"

func main() {
	siteapi.SiteLimits, siteapi.Legacy = siteconst.Limits(), fhdr.NewLegacy()
	app := svcmain.New("bof.svc", svcmain.Options{
		DefaultHome: defaultBBSHome,
		HomeLabel:   "$BBSHOME",
	})
	app.Parse(nil)

	sock := rpc.SocketPath(app.Home)
	app.DaemonizeIfNeeded(sock, svcmain.ForkOptions{}, 1)
	if f := app.SetupLog(); f != nil {
		defer f.Close()
	}
	if app.ConfErr != nil {
		log.Fatalf("[bof.svc] config %s: %v", app.Conf.Path, app.ConfErr)
	}

	if _, err := bbs.Open(); err != nil { // enters BBSHOME
		log.Fatalf("[bof.svc] %v", err)
	}
	reader, err := read.Open(app.Home)
	if err != nil {
		log.Fatalf("[bof.svc] %v", err)
	}
	var filter flow.Filter
	if siteconst.CONFIG_CONTENT_SVC {
		filter = bbs.Filter(content.SocketPath(app.Home))
	}
	srv := rpc.New(&flow.Flows{
		BBS:      bbs.BBS{Rules: reader},
		Rules:    rules.Rules{BBS: reader},
		Polls:    &client.Client{SockPath: filepath.Join(app.Home, "run", "poll.svc.sock")},
		RegForms: personclient.New(personclient.SocketPath(app.Home)),
		Filter:   filter,

		PasswordAllowed:    policy.PasswordAllowed,
		MaxGroupRecipients: siteconst.MAX_MULTILIST,
	})
	srv.Verbose = app.Verbose
	if err := srv.Listen(sock); err != nil {
		log.Fatalf("[bof.svc] %v", err)
	}
	log.Printf("[bof.svc] listening on %s", sock)

	svcmain.OnSignal(func(os.Signal) { srv.Stop() })
	srv.Serve()
	log.Printf("[bof.svc] stopped")
}
