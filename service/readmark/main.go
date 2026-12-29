// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// readmark.svc keeps the read marks of the BBS (bof/readmarks.c) in
// $BBSHOME/db/readmark.db/.
package main

import (
	"log"
	"path/filepath"

	"bof-site/cbbs"
	"bof-site/siteconst"
	"bof/service/readmark/app"
)

// defaultBBSHome is set by the Makefile (BBSHOME of pttbbs.conf).
var defaultBBSHome = "/home/bbs"

func main() {
	app.Main(defaultBBSHome, app.Hooks{
		Limits: siteconst.Limits(),
		DefaultWALDir: func(bbsHome string) string {
			return filepath.Join(bbsHome, cbbs.SvcTmpPath("readmark"))
		},
		LastPostTimes: func(string) func() []uint32 {
			shm, err := cbbs.AttachSHM()
			if err != nil {
				log.Printf("[readmark.svc] no SHM, which boards are unread is not known: %v", err)
				return nil
			}
			return shm.LastPostTimes
		},
	})
}
