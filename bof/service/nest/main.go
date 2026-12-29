// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"cmp"
	"os"

	"bof/lib/svctext"
	"bof/service/nest/app"
	"bof/siteapi"
)

var defaultBBSHome = "/home/bbs"

func main() {
	host, _ := os.Hostname()
	app.Main(defaultBBSHome, app.Hooks{
		Limits:   siteapi.DefaultLimits,
		Legacy:   svctext.UTF8{},
		SiteName: "BoF",
		Hostname: cmp.Or(host, "localhost"),
		Codec:    svctext.UTF8{},
	})
}
