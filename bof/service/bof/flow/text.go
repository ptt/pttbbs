// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import (
	"fmt"
	"strings"
)

// The limits of texts are in columns, as the BBS shows and keeps them: what
// is not ASCII takes 2, also what Unicode calls ambiguous. That is also its
// size in Big5-UAO, so what is within a limit is never cut when stored. A
// text that is too long is refused, not cut.

func width(s string) (n int) {
	for _, r := range s {
		n++
		if r >= 0x80 {
			n++
		}
	}
	return n
}

// noControls is oneLine for titles, which may be laid out with spaces.
func noControls(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return ' '
		}
		return r
	}, s))
}

func fits(field, s string, limit int) error {
	if n := width(s); n > limit {
		return &Error{ErrInvalid.Name, fmt.Sprintf("%s: %d columns, at most %d", field, n, limit)}
	}
	return nil
}

func needText(field, s string, limit int) error {
	if s == "" {
		return &Error{ErrInvalid.Name, field + " is required"}
	}
	return fits(field, s, limit)
}

// cut is for texts made here, where what does not fit is not worth an error.
func cut(s string, limit int) string {
	for i, r := range s {
		if limit--; r >= 0x80 {
			limit--
		}
		if limit < 0 {
			return s[:i]
		}
	}
	return s
}
