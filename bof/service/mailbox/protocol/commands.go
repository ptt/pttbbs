// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package protocol is the commands of mailbox.svc, for it and those who ask it.
package protocol

// Commands of mailbox.svc. Clients in C have them as strings, which
// bof/check_commands.py checks against these.
const (
	CmdCreatePrivateMessage       = "CREATE_PRIVATE_MESSAGE"
	CmdEditPrivateMessage         = "EDIT_PRIVATE_MESSAGE"
	CmdMarkPrivateMessageAsRead   = "MARK_PRIVATE_MESSAGE_AS_READ"
	CmdBBSSetMailModes            = "BBS_SET_MAIL_MODES"
	CmdDeletePrivateMessage       = "DELETE_PRIVATE_MESSAGE"
	CmdBBSRestorePrivateMessage   = "BBS_RESTORE_PRIVATE_MESSAGE"
	CmdBBSPurgePrivateMessage     = "BBS_PURGE_PRIVATE_MESSAGE"
	CmdBBSPurgeOldPrivateMessages = "BBS_PURGE_OLD_PRIVATE_MESSAGES"
	CmdGetPrivateMessages         = "GET_PRIVATE_MESSAGES"
	CmdGetPrivateMessage          = "GET_PRIVATE_MESSAGE"
	CmdBBSGetCachedPrivateMessage = "BBS_GET_CACHED_PRIVATE_MESSAGE"
	CmdBBSSearchPrivateMessages   = "BBS_SEARCH_PRIVATE_MESSAGES"
	CmdBBSEnsureMailbox           = "BBS_ENSURE_MAILBOX"
	CmdBBSPruneFiles              = "BBS_PRUNE_FILES"
	CmdBBSStatMailbox             = "BBS_STAT_MAILBOX"
	CmdBBSRenderMailbox           = "BBS_RENDER_MAILBOX"
	CmdBBSImportMailbox           = "BBS_IMPORT_MAILBOX"
	CmdBBSSync                    = "BBS_SYNC"
	CmdBBSDropMailbox             = "BBS_DROP_MAILBOX"
	CmdBBSExportMailbox           = "BBS_EXPORT_MAILBOX"
	CmdBBSRenameMailbox           = "BBS_RENAME_MAILBOX"
	CmdBBSMailboxes               = "BBS_MAILBOXES"
	CmdVerify                     = "VERIFY"
	CmdBackup                     = "BACKUP"
	CmdBBSLockMailbox             = "BBS_LOCK_MAILBOX"
	CmdBBSUnlockMailbox           = "BBS_UNLOCK_MAILBOX"
	CmdBBSMailboxLocks            = "BBS_MAILBOX_LOCKS"
	CmdStats                      = "STATS"
)
