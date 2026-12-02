// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package model

import (
	"bufio"
	"os"
	"strconv"
	"strings"
	"testing"
)

// The cases mbbsd's mbs_wrap_row() meets too (mbbsd/test_wrap.c).
const wrapRowsFile = "../../../common/sys/testdata/wrap_rows.txt"

func TestWrapRowsShared(t *testing.T) {
	f, err := os.Open(wrapRowsFile)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	type wrapCase struct {
		line, width int
		text        string
		rows        []string
	}
	var cases []*wrapCase
	field := func(s string) string {
		return strings.TrimSuffix(strings.TrimPrefix(s[1:], "|"), "|")
	}
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		l := sc.Text()
		switch {
		case strings.HasPrefix(l, "W"):
			w, _ := strconv.Atoi(l[1:])
			cases = append(cases, &wrapCase{line: n, width: w})
		case strings.HasPrefix(l, "T") && len(cases) > 0:
			cases[len(cases)-1].text = field(l)
		case strings.HasPrefix(l, "R") && len(cases) > 0:
			c := cases[len(cases)-1]
			c.rows = append(c.rows, field(l))
		}
	}
	if len(cases) == 0 {
		t.Fatal("no cases")
	}

	for _, c := range cases {
		var got []string
		s := c.text
		for {
			n := wrapRow(s, c.width)
			got = append(got, s[:n])
			if s = s[n:]; s == "" {
				break
			}
		}
		if strings.Join(got, "\n") != strings.Join(c.rows, "\n") {
			t.Errorf("case at line %d (width %d): got %q, want %q",
				c.line, c.width, got, c.rows)
		}
	}
}

func TestNormalizeComment(t *testing.T) {
	for in, want := range map[string]string{
		"":                       "",
		"\n\n":                   "",
		"a  \r\nb\t":             "a\nb",
		"\n\na\n\n\n\nb\n\n":     "a\n\nb",
		"  art\n   art":          "  art\n   art",
		"a\tb \x1b[1mc\x1b[m":    "a\tb \x1b[1mc\x1b[m",
		"one\n \n  \ntwo":        "one\n\ntwo",
		"line one\rline two\r\n": "line one\nline two",
	} {
		if got := NormalizeComment(in); got != want {
			t.Errorf("NormalizeComment(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWrapComment(t *testing.T) {
	long := strings.Repeat("中", 40) // 80 columns
	rows := WrapComment("\x1b[1;31mhi\x1b[m\tthere\n\n\n"+long+"\n", 64)
	want := []CommentRow{
		{"hi  there", false},
		{"", false},
		{strings.Repeat("中", 32), false},
		{strings.Repeat("中", 8), true},
	}
	if len(rows) != len(want) {
		t.Fatalf("rows = %+v, want %+v", rows, want)
	}
	for i := range rows {
		if rows[i] != want[i] {
			t.Errorf("row %d = %+v, want %+v", i, rows[i], want[i])
		}
	}
	if rows := WrapComment(" \n\x1b[m\n", 64); rows != nil {
		t.Errorf("blank content: rows = %+v", rows)
	}
}

func TestCountAndTruncateCommentLines(t *testing.T) {
	para := strings.Repeat("ab ", 50) // 150 columns: 3 rows of 64
	if n := CountCommentLines(para); n != 3 {
		t.Errorf("CountCommentLines(para) = %d, want 3", n)
	}
	if n := CountCommentLines("a\n\nb"); n != 3 {
		t.Errorf("CountCommentLines with a blank line = %d, want 3", n)
	}
	if n := CountCommentLines(""); n != 0 {
		t.Errorf("CountCommentLines(\"\") = %d, want 0", n)
	}

	content := "first\n" + para + "\nlast"
	if got := TruncateCommentLines(content, 15); got != NormalizeComment(content) {
		t.Errorf("fits: got %q", got)
	}
	got := TruncateCommentLines(content, 3)
	rows := WrapComment(content, CommentWidth)
	want := "first\n" + rows[1].Text + strings.TrimRight(rows[2].Text, " ")
	if got != want {
		t.Errorf("TruncateCommentLines(.., 3) = %q, want %q", got, want)
	}
	if n := CountCommentLines(got); n != 3 {
		t.Errorf("truncated rows = %d, want 3", n)
	}
}

func TestWrapCommentRejoins(t *testing.T) {
	line := "今天天氣很好，我們一起去公園散步吧。Today is a fine day, let us walk " +
		"in the park, and see https://example.com/a/very/long/path/that/goes/on"
	var b strings.Builder
	for _, r := range WrapComment(line, CommentWidth) {
		if r.Cont {
			b.WriteString(r.Text)
		} else {
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(r.Text)
		}
	}
	if b.String() != line {
		t.Errorf("rejoined = %q, want %q", b.String(), line)
	}
}
