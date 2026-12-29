// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package protocol is the commands of poll.svc, for it and those who ask it.
package protocol

// Commands of poll.svc. Clients in C have them as strings, which
// bof/check_commands.py checks against these.
const (
	CmdCreatePoll           = "CREATE_POLL"
	CmdSetPollPost          = "SET_POLL_POST"
	CmdGetPolls             = "GET_POLLS"
	CmdHasUnvoted           = "HAS_UNVOTED"
	CmdGetPoll              = "GET_POLL"
	CmdGetPollByPost        = "GET_POLL_BY_POST"
	CmdCreatePollVote       = "CREATE_POLL_VOTE"
	CmdSkipPoll             = "SKIP_POLL"
	CmdClosePoll            = "CLOSE_POLL"
	CmdRemovePoll           = "REMOVE_POLL"
	CmdRemoveCommunityPolls = "REMOVE_COMMUNITY_POLLS"
	CmdGetPollResults       = "GET_POLL_RESULTS"
	CmdListDueReports       = "LIST_DUE_REPORTS"
	CmdListPolls            = "LIST_POLLS"
	CmdAckPollReport        = "ACK_POLL_REPORT"
	CmdBackup               = "BACKUP"
)
