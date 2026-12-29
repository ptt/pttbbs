// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"cmp"
	"os"

	"bof/service/mailer/app"
	"bof/service/mailer/daemon"
	"bof/siteapi"
)

var defaultBBSHome = "/home/bbs"

func main() {
	host, _ := os.Hostname()
	app.Main(defaultBBSHome, app.Hooks{
		Limits:         siteapi.DefaultLimits,
		Hostname:       cmp.Or(host, "localhost"),
		MailboxEnabled: true,
		Text:           daemon.UTF8Text{},
	})
}
