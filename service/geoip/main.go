// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// geoip.svc tells where an address is (see daemon).
package main

import (
	"flag"
	"log"
	"os"
	"time"

	"bof/lib/svcmain"
	"pttbbs/geoip/daemon"
)

var defaultBBSHome = "/home/bbs"

func main() {
	app := svcmain.New("geoip.svc", svcmain.Options{
		HomeFlag:    "bbshome",
		HomeEnv:     "BBSHOME",
		DefaultHome: defaultBBSHome,
		HomeLabel:   "$BBSHOME",
	})
	places := flag.String("places", "", "names of networks (default: $BBSHOME/etc/domain_name_query.cidr)")
	country := flag.String("country", "", "MaxMind DB of countries (default: $BBSHOME/db/geoip.db/country.mmdb)")
	// Here for the configuration file, which both read.
	flag.String("country-url", daemon.DefaultURL, "where geoip.ctl update gets it")
	flag.String("country-sha256-url", daemon.DefaultSum, "its checksum (none: not checked)")
	app.Parse(nil)

	if *places == "" {
		*places = daemon.PlacesPath(app.Home)
	}
	if *country == "" {
		*country = daemon.CountryPath(app.Home)
	}
	sock := daemon.SocketPath(app.Home)
	app.DaemonizeIfNeeded(sock, svcmain.ForkOptions{WaitSocket: sock, WaitTimeout: 10 * time.Second}, 2)
	if f := app.SetupLog(); f != nil {
		defer f.Close()
	}
	app.LogConfig()
	srv := daemon.NewServer(*places, *country)
	srv.Verbose = app.Verbose
	if err := srv.Listen(sock); err != nil {
		log.Fatalf("[geoip.svc] %v", err)
	}
	log.Printf("[geoip.svc] listening on %s", sock)
	svcmain.OnSignal(func(os.Signal) {
		log.Printf("[geoip.svc] shutting down")
		srv.Stop()
	})
	srv.Serve()
}
