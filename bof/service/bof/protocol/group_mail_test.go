// Copyright (c) 2026 Hung-Te Lin (piaip) <chungte@gmail.com>
// SPDX-License-Identifier: MIT

package protocol

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestGroupMailList(t *testing.T) {
	var names []string
	for i := range 12 {
		names = append(names, fmt.Sprintf("abcdefghij%02d", i))
	}
	text := GroupMailList(names)
	lines := strings.Split(text, "\n")
	if len(lines) != 7 || strings.Count(lines[1], "abc") != 5 || strings.Count(lines[3], "abc") != 2 {
		t.Errorf("%q", lines)
	}
	for _, l := range lines[:4] {
		if !strings.HasPrefix(l, "※ ") {
			t.Errorf("%q", l)
		}
	}
	mail := "作者: abc\n標題: [通告] x\n\n" + text + "body\n※ notone\n"
	if got := GroupMailRecipients(mail, 100); !slices.Equal(got, names) {
		t.Errorf("read back %q", got)
	}
	if got := GroupMailRecipients(mail, 7); !slices.Equal(got, names[:7]) {
		t.Errorf("at most 7: %q", got)
	}
}

func TestGroupMailRecipients(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{"no list\n", "[]"},
		{"※ 引述\n※ abc\n", "[]"},
		{"> ※ [通告] 共 1 人收件\n> ※ abc\n", "[]"},
		{"※ [通告] 共 2 人收件\n※ abc ABC def\n", "[abc def]"},
		{"※ [通告] 共 2 人收件\n\n※ abc\n", "[]"},
	} {
		if got := fmt.Sprint(GroupMailRecipients(c.text, 9)); got != c.want {
			t.Errorf("%q: %s", c.text, got)
		}
	}
}
