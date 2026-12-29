// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package protocol is the commands of friend.svc, for it and those who ask it.
package protocol

// Commands of friend.svc. Clients in C have them as strings, which
// bof/check_commands.py checks against these.
const (
	CmdLogin      = "LOGIN"
	CmdFriendSync = "FRIEND_SYNC"
	CmdLogout     = "LOGOUT"
	CmdReload     = "RELOAD"
	CmdHBFLUser   = "HBFL_USER"
	CmdHBFLCheck  = "HBFL_CHECK"
	CmdHBFLReload = "HBFL_RELOAD"
	CmdHBFLBoard  = "HBFL_BOARD"
	CmdQuery      = "QUERY"
)
