// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package protocol is the commands of notify.svc, for it and those who ask it.
package protocol

// Commands of notify.svc. Clients in C have them as strings, which
// bof/check_commands.py checks against these.
const (
	CmdAdd               = "ADD"
	CmdList              = "LIST"
	CmdUnreadCount       = "UNREAD_COUNT"
	CmdMarkRead          = "MARK_READ"
	CmdMarkTargetDeleted = "MARK_TARGET_DELETED"
	CmdMarkAllRead       = "MARK_ALL_READ"
	CmdClear             = "CLEAR"
	CmdPurgePerson       = "PURGE_PERSON"
)
