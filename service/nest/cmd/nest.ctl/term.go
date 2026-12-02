// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package main

import (
	"strings"
	"unicode/utf8"

	"pttbbs/big5uao"
	"pttbbs/svcctl"
)

// termBig5 tells whether the terminal takes Big5 (svcctl.TermIsBig5).
// nest.svc keeps text in UTF-8, shown as it is on any other terminal, so
// the zero value converts nothing.
var termBig5 bool

// setTermEncoding sets termBig5 from -encoding.
func setTermEncoding(enc string) (err error) {
	termBig5, err = svcctl.TermIsBig5(enc, false)
	return err
}

// toTerm converts text of nest.svc (UTF-8) for the terminal. Text that is
// not UTF-8 (Big5 kept from before) is taken as Big5: converted for UTF-8
// terminals and shown as it is on Big5 ones. Each line and each field
// (between tabs) is looked at alone, as a listing may have both; Big5 has
// no tab or newline in its double bytes.
func toTerm(s string) string {
	if !termBig5 && utf8.ValidString(s) {
		return s
	}
	var b strings.Builder
	for {
		i := strings.IndexAny(s, "\t\n")
		if i < 0 {
			b.WriteString(termField(s))
			return b.String()
		}
		b.WriteString(termField(s[:i]))
		b.WriteByte(s[i])
		s = s[i+1:]
	}
}

func termField(s string) string {
	valid := utf8.ValidString(s)
	switch {
	case termBig5 && valid:
		return big5uao.EncodeString(s)
	case !termBig5 && !valid:
		return big5uao.DecodeString(s)
	}
	return s
}

// toTermBytes converts a rendered article (UTF-8, or Big5 for mbbsd) for
// the terminal; on UTF-8 terminals Big5 keeps the dual-color characters (a
// DBCS split by SGR) as SGR 66.
func toTermBytes(b []byte) []byte {
	valid := utf8.Valid(b)
	switch {
	case termBig5 && valid:
		return big5uao.Encode(string(b))
	case !termBig5 && !valid:
		return []byte(big5uao.DecodeSGR66(b))
	}
	return b
}

// fromTerm converts what was typed into text of nest.svc (UTF-8). Only text
// that is not UTF-8 is taken as Big5, as nest.svc does with reasons, so a
// locale that does not say UTF-8 cannot garble what was typed in UTF-8.
func fromTerm(s string) string {
	if termBig5 && !utf8.ValidString(s) {
		return big5uao.DecodeString(s)
	}
	return s
}
