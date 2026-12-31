// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package protocol is the commands of register.svc, for it and those who ask it.
package protocol

// Commands of register.svc. Clients in C have them as strings, which
// bof/check_commands.py checks against these.
const (
	CmdMethods     = "METHODS"
	CmdEmailSend   = "EMAIL_SEND"
	CmdSMSStatus   = "SMS_STATUS"
	CmdSMSSend     = "SMS_SEND"
	CmdSMSCheck    = "SMS_CHECK"
	CmdEmailResend = "EMAIL_RESEND"
	CmdEmailCheck  = "EMAIL_CHECK"
	CmdEmailPolicy = "EMAIL_POLICY"
	CmdRecoverSend = "RECOVER_SEND"
	CmdForgotID    = "FORGOT_ID"
)
