// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// mailer.ctl talks to mailer.svc: restart, stop, ping, and mails sent or
// delivered by hand (to test the relay, the MTA side, or to send a note).
package main

import (
	"bof-site/big5uao"
	"bof-site/cbbs"
	"bof-site/term"
	"bof/service/mailer/ctl"
)

func recode(b []byte, fromBig5, toBig5 bool) []byte {
	switch {
	case fromBig5 == toBig5:
		return b
	case fromBig5:
		return []byte(big5uao.DecodeSGR66(b))
	default:
		return big5uao.Encode(string(b))
	}
}

func main() {
	mbBig5, storageBig5 := cbbs.MBIsBig5(), cbbs.StorageIsBig5()
	outHook := term.OutputHook(mbBig5, "")
	outHook.UsageFlags = " [-encoding auto|utf-8|big5|raw]"
	ctl.Main(cbbs.BBSHome(), ctl.Hooks{
		Output: outHook,
		RecodeContent: func(enc string, raw []byte) []byte {
			textBig5, _ := term.TermIsBig5(enc, storageBig5)
			return recode(raw, textBig5, storageBig5)
		},
	})
}
