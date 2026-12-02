// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package main

import (
	"testing"

	"pttbbs/big5uao"
)

func TestTermConversion(t *testing.T) {
	defer func() { termUTF8 = false }()
	const u = "暫停收信"
	b := string(big5uao.Encode(u))

	termUTF8 = true
	if got := textToTerm(u); got != u {
		t.Errorf("UTF-8 terminal: textToTerm(UTF-8) = %q; want as kept", got)
	}
	// A reason typed in Big5 before is shown in UTF-8.
	if got := textToTerm(b); got != u {
		t.Errorf("UTF-8 terminal: textToTerm(Big5) = %q; want %q", got, u)
	}
	if got := fromTerm(u); got != u {
		t.Errorf("UTF-8 terminal: fromTerm = %q; want as typed", got)
	}

	termUTF8 = false
	if got := textToTerm(u); got != b {
		t.Errorf("Big5 terminal: textToTerm(UTF-8) = %q; want %q", got, b)
	}
	if got := textToTerm(b); got != b {
		t.Errorf("Big5 terminal: textToTerm(Big5) = %q; want as kept", got)
	}
	if got := fromTerm(b); got != u {
		t.Errorf("Big5 terminal: fromTerm(Big5) = %q; want %q", got, u)
	}
	// What is already UTF-8 (e.g. a wrong locale) is not garbled.
	if got := fromTerm(u); got != u {
		t.Errorf("Big5 terminal: fromTerm(UTF-8) = %q; want as typed", got)
	}
}
