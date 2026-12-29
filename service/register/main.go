// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// register.svc sends and checks the codes of registering and getting an
// account back (see daemon), for every client of the BBS.
package main

import (
	"bof-site/cbbs"
	"bof/service/register/app"
)

func main() {
	app.Main(cbbs.BBSHome(), app.Hooks{
		SiteName: cbbs.BBSEName(),
		MailText: mailText,
	})
}
