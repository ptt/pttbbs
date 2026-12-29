// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"bof/lib/svctext"
	"bof/service/mailbox/app"
	"bof/siteapi"
)

var defaultBBSHome = "/home/bbs"

func main() {
	app.Main(defaultBBSHome, app.Hooks{
		Limits: siteapi.DefaultLimits,
		Codec:  svctext.UTF8{},
	})
}
