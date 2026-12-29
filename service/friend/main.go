// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"log"
	"os"
	"path/filepath"

	"bof-site/cbbs"
	"bof-site/siteconst"
	"bof/service/friend/app"
	"bof/service/friend/daemon"
)

type site struct {
	*cbbs.SHMClient
	*cbbs.UserResolver
}

func (site) PersonSHMReady() bool { return cbbs.PersonSHMReady() }

// attachSite gives nil if there is no BBS running at bbsHome.
func attachSite(bbsHome string) daemon.Site {
	if _, err := os.Stat(filepath.Join(bbsHome, ".BRD")); bbsHome == "" || err != nil {
		return nil
	}
	c, err := cbbs.AttachSHM()
	if err != nil {
		log.Printf("[friend.svc] Warning: failed to attach SHM: %v", err)
		return nil
	}
	return site{c, cbbs.NewUserResolver(c)}
}

func main() {
	app.Main(cbbs.BBSHome(), app.Hooks{
		Limits:     siteconst.Limits(),
		AttachSite: attachSite,
		Lists:      func(bbsHome string) daemon.Lists { return lists{bbsHome} },
	})
}
