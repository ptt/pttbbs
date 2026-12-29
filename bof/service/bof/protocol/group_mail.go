// Copyright (c) 2026 Hung-Te Lin (piaip) <chungte@gmail.com>
// SPDX-License-Identifier: MIT

package protocol

import (
	"fmt"
	"strings"
)

// The recipients of a mail to many are kept in its text alone, as multi_send()
// of mbbsd writes them, and reads them to reply to all: a line with the tag,
// then the names, each line with the mark.
const (
	GroupMailTag  = "[通告]"
	groupMailMark = "※"
)

func GroupMailList(names []string) string {
	const columns = 75
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s 共 %d 人收件", groupMailMark, GroupMailTag, len(names))
	used := columns
	for _, name := range names {
		if used += len(name) + 1; used > columns {
			used = len(name) + 1
			b.WriteString("\n" + groupMailMark)
		}
		b.WriteString(" " + name)
	}
	return b.String() + "\n" + strings.Repeat("-", columns) + "\n\n"
}

// GroupMailRecipients reads them from the text of a mail, at most limit; none
// if its sender took the list out. The sender may also have changed it.
func GroupMailRecipients(text string, limit int) (names []string) {
	listing := false
	seen := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		line, marked := strings.CutPrefix(line, groupMailMark+" ")
		switch {
		case !listing:
			listing = marked && strings.HasPrefix(line, GroupMailTag)
			continue
		case !marked:
			return names
		}
		for _, name := range strings.Fields(line) {
			key := strings.ToLower(name)
			if len(names) == limit {
				return names
			}
			if !seen[key] {
				seen[key] = true
				names = append(names, name)
			}
		}
	}
	return names
}
