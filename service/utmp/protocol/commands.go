// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package protocol is the commands of utmp.svc, for it and those who ask it.
package protocol

// Commands of utmp.svc. Clients in C have them as strings, which
// bof/check_commands.py checks against these.
const (
	CmdNum     = "NUM"
	CmdUpdate  = "UPDATE"
	CmdReset   = "RESET"
	CmdRebuild = "REBUILD"
	CmdWatch   = "WATCH"
	CmdFix     = "FIX"
	CmdKick    = "KICK"
)
