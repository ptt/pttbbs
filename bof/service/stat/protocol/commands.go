// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package protocol is the commands of stat.svc, for it and those who ask it.
package protocol

// Commands of stat.svc. Clients in C have them as strings, which
// bof/check_commands.py checks against these.
const (
	CmdGet     = "GET"
	CmdInc     = "INC"
	CmdAdd     = "ADD"
	CmdIncPost = "INC_POST"
	CmdAddMail = "ADD_MAIL"
	CmdIncSong = "INC_SONG"
	CmdSet     = "SET"
	CmdSave    = "SAVE"
	CmdPrune   = "PRUNE"
)
