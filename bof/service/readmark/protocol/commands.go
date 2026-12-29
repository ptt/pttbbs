// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package protocol is the commands of readmark.svc, for it and those who ask it.
package protocol

// Commands of readmark.svc. Clients in C have them as strings, which
// bof/check_commands.py checks against these.
const (
	CmdBBSGetReadMarks      = "BBS_GET_READ_MARKS"
	CmdBBSGetBoardReadMarks = "BBS_GET_BOARD_READ_MARKS"
	CmdBBSGetUnreadBoards   = "BBS_GET_UNREAD_BOARDS"
	CmdBBSSaveReadMarks     = "BBS_SAVE_READ_MARKS"
	CmdBBSSync              = "BBS_SYNC"
	CmdBBSDeleteReadMarks   = "BBS_DELETE_READ_MARKS"
	CmdBBSRenameReadMarks   = "BBS_RENAME_READ_MARKS"
	CmdBackup               = "BACKUP"
)
