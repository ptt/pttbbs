// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package posthead

import "testing"

func TestHeader(t *testing.T) {
	const head = "作者: a (b) 看板: Test\n標題: 甲\n時間: x\n\n"
	for _, c := range []struct{ content, header string }{
		{head + "文\n", head},
		{head + head + "引\n", head},
		{"發信人: a\n標  題: t\n\n文", "發信人: a\n標  題: t\n\n"},
		{"作者: only one line", ""},
		{"作者: 1\n2\n3\n4\n5\n6\n7\n8\n\n文", ""},
		{"\n作者: a\n\n", ""},
		{"", ""},
	} {
		if got := Of(c.content); got != c.header {
			t.Errorf("Of(%q): %q", c.content, got)
		}
		if got := Strip(c.content); c.header+got != c.content {
			t.Errorf("Strip(%q): %q", c.content, got)
		}
	}
	if got := Retitle(head, "乙"); got != "作者: a (b) 看板: Test\n標題: 乙\n時間: x\n\n" {
		t.Errorf("Retitle: %q", got)
	}
	for _, h := range []string{"", "作者: a\n\n"} {
		if got := Retitle(h, "乙"); got != h {
			t.Errorf("Retitle(%q): %q", h, got)
		}
	}
}
