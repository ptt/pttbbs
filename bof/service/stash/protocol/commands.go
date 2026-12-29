// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package protocol is the commands of stash.svc, for it and those who ask it.
package protocol

// Commands of stash.svc. Clients in C have them as strings, which
// bof/check_commands.py checks against these.
const (
	CmdGet       = "GET"
	CmdPut       = "PUT"
	CmdDelete    = "DELETE"
	CmdList      = "LIST"
	CmdListRoots = "LIST_ROOTS"
	CmdPurge     = "PURGE"
)
