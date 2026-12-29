// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// gem.svc keeps the gem areas (精華區, man/) of the boards in a Pebble
// database, as copy-on-write trees (see package storage), and serves them on
// a UNIX socket (see package protocol).
package main

import (
	"bof-site/cbbs"
	"bof-site/fhdr"
	"bof-site/siteconst"
	"bof/service/gem/app"
	"bof/service/gem/daemon"
	"bof/siteapi"
	"pttbbs/gem/legacy"
)

func main() {
	app.Main(cbbs.BBSHome(), app.Hooks{
		Limits:    siteconst.Limits(),
		Legacy:    fhdr.NewLegacy(),
		Codec:     fhdr.Codec{StorageUTF8: !cbbs.StorageIsBig5(), MBUTF8: !cbbs.MBIsBig5()},
		CheckHost: cbbs.CheckFileheader,
		LegacyFS: func(bbsHome string, c siteapi.Codec) daemon.LegacyFiles {
			return legacy.NewFiles(bbsHome, c)
		},
	})
}
