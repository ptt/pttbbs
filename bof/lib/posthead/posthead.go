// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package posthead is the header lines of BBS posts (UTF-8), which are a part
// of their text: who wrote it on which board, its title and time, and a blank
// line.
package posthead

import "strings"

// Strip is content without the header lines of a BBS post at
// its start (作者:/發信人: up to the first blank line), which Markdown
// bodies never keep: they are made from the fields of the post.
func Strip(content string) string {
	if !strings.HasPrefix(content, "作者:") && !strings.HasPrefix(content, "發信人:") {
		return content
	}
	rest := content
	for i := 0; i < 8; i++ {
		line, after, ok := strings.Cut(rest, "\n")
		if !ok {
			return content
		}
		if strings.TrimRight(line, "\r") == "" {
			return after
		}
		rest = after
	}
	return content
}

// Of is the header lines of content that Strip takes, with
// the blank line after them; "" if it has none.
func Of(content string) string {
	return content[:len(content)-len(Strip(content))]
}

// Retitle is header with title in its title line, if it has one.
func Retitle(header, title string) string {
	lines := strings.SplitAfter(header, "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, "標題:") {
			lines[i] = "標題: " + title + "\n"
			break
		}
	}
	return strings.Join(lines, "")
}
