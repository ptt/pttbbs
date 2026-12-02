// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package model

// The text of a comment is kept as typed: lines ended by Enter, of any
// length (Lemmy's comment.content has no rows either). PTT shows comments
// in rows of CommentWidth columns, so they are wrapped when shown, the way
// mbbsd's comment box (vtextarea, mbs_wrap_row) wraps them while typing: a
// comment takes the rows its author saw. Both must meet the cases in
// common/sys/testdata/wrap_rows.txt.

import (
	"strings"
	"unicode/utf8"
)

// CommentWidth is the columns of a row of a comment (mbbsd's
// COMMENT_LINE_LEN).
const CommentWidth = 64

// CommentRow is a row of a comment; Cont if it goes on from the row before
// (a soft wrap) instead of starting a line.
type CommentRow struct {
	Text string
	Cont bool
}

// NormalizeComment returns content as it is kept: lines ended by LF,
// without blanks at their ends, runs of blank lines as one and none at
// either end.
func NormalizeComment(content string) string {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	content = strings.ReplaceAll(content, "\r", "\n")
	var lines []string
	blank := false
	for _, l := range strings.Split(content, "\n") {
		l = strings.TrimRight(l, " \t")
		if l == "" {
			blank = len(lines) > 0
			continue
		}
		if blank {
			lines = append(lines, "")
			blank = false
		}
		lines = append(lines, l)
	}
	return strings.Join(lines, "\n")
}

// cleanComment returns content as shown: plain text without escapes, a tab
// as two spaces and no other control characters.
func cleanComment(content string) string {
	content = strings.ReplaceAll(StripANSI(content), "\t", "  ")
	return strings.Map(func(r rune) rune {
		if (r < 0x20 && r != '\n' && r != '\r') || r == 0x7f {
			return -1
		}
		return r
	}, content)
}

// commentRuneWidth is the columns of r: mbbsd runs in Big5, which has only
// ASCII and double width characters.
func commentRuneWidth(r rune) int {
	if r < 0x80 {
		return 1
	}
	return 2
}

// wrapRow returns the bytes of the first row of line s in width columns,
// as mbs_wrap_row: at least a character, and an English word goes whole to
// the next row if the row has a space to break at.
func wrapRow(s string, width int) int {
	i, w, sp, lastASCII := 0, 0, -1, false
	for i < len(s) {
		r, cb := utf8.DecodeRuneInString(s[i:])
		cw := commentRuneWidth(r)
		if w+cw > width {
			if i == 0 {
				return cb
			}
			break
		}
		if r == ' ' {
			sp = i
		}
		w += cw
		i += cb
		lastASCII = r < 0x80
	}
	if i < len(s) && sp > 0 && lastASCII && s[i-1] != ' ' &&
		s[i] < 0x80 && s[i] != ' ' {
		return sp + 1
	}
	return i
}

// WrapComment returns the rows of content as shown (cleanComment) in width
// columns. A row before a soft wrap keeps the blank it broke at, so the
// rows of a line joined as they are give the line back.
func WrapComment(content string, width int) []CommentRow {
	content = NormalizeComment(cleanComment(content))
	if content == "" {
		return nil
	}
	var rows []CommentRow
	for _, l := range strings.Split(content, "\n") {
		cont := false
		for {
			n := wrapRow(l, width)
			rows = append(rows, CommentRow{Text: l[:n], Cont: cont})
			cont = true
			if l = l[n:]; l == "" {
				break
			}
		}
	}
	return rows
}

// CountCommentLines returns the rows content takes (WrapComment).
func CountCommentLines(content string) int {
	return len(WrapComment(content, CommentWidth))
}

// TruncateCommentLines returns content normalized and, if longer, cut to
// its first maxLines rows (as shown) when maxLines is positive.
func TruncateCommentLines(content string, maxLines int) string {
	content = NormalizeComment(content)
	rows := WrapComment(content, CommentWidth)
	if maxLines <= 0 || len(rows) <= maxLines {
		return content
	}
	var b strings.Builder
	for i, r := range rows[:maxLines] {
		if i > 0 && !r.Cont {
			b.WriteByte('\n')
		}
		b.WriteString(r.Text)
	}
	return NormalizeComment(b.String())
}
