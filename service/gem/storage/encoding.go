// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"unicode/utf8"

	"pttbbs/big5uao"
)

// isText tells whether b is text: valid UTF-8 or Big5-UAO.
func isText(b []byte) bool {
	return utf8.Valid(b) || big5uao.IsBig5UAO(b)
}
