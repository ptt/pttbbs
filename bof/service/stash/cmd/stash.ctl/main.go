// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import "bof/service/stash/ctl"

var defaultBBSHome = "/home/bbs"

func main() {
	ctl.Main(defaultBBSHome, ctl.Hooks{})
}
