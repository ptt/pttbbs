// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package main

import (
	"testing"

	"pttbbs/big5uao"
)

func TestTermConversion(t *testing.T) {
	defer func() { termBig5 = false }()
	const u = "測試標題"
	b := string(big5uao.Encode(u))

	termBig5 = false
	if got := toTerm(u); got != u {
		t.Errorf("UTF-8 terminal: toTerm(UTF-8) = %q; want as kept", got)
	}
	// A line kept in Big5 among UTF-8 ones is converted alone.
	if got, want := toTerm("1\t"+u+"\n2\t"+b+"\n"), "1\t"+u+"\n2\t"+u+"\n"; got != want {
		t.Errorf("UTF-8 terminal: toTerm(mixed) = %q; want %q", got, want)
	}
	if got := fromTerm(u); got != u {
		t.Errorf("UTF-8 terminal: fromTerm = %q; want as typed", got)
	}

	termBig5 = true
	if got, want := toTerm("1\t"+u+"\n2\t"+b+"\n"), "1\t"+b+"\n2\t"+b+"\n"; got != want {
		t.Errorf("Big5 terminal: toTerm(mixed) = %q; want %q", got, want)
	}
	if got := fromTerm(b); got != u {
		t.Errorf("Big5 terminal: fromTerm(Big5) = %q; want %q", got, u)
	}
	// What is already UTF-8 (e.g. a wrong locale) is not garbled.
	if got := fromTerm(u); got != u {
		t.Errorf("Big5 terminal: fromTerm(UTF-8) = %q; want as typed", got)
	}
	if got := string(toTermBytes([]byte(u))); got != b {
		t.Errorf("Big5 terminal: toTermBytes(UTF-8) = %q; want %q", got, b)
	}
	if got := string(toTermBytes([]byte(b))); got != b {
		t.Errorf("Big5 terminal: toTermBytes(Big5) = %q; want as rendered", got)
	}
}
