// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package mdansi

import (
	"regexp"
	"strings"
	"testing"
)

var sgrRE = regexp.MustCompile("\x1b\\[[0-9;]*m")

func strip(s string) string { return sgrRE.ReplaceAllString(s, "") }

// lines is Render(src) without colors, as lines.
func lines(t *testing.T, src string, w int) []string {
	t.Helper()
	out := RenderWidth(src, w)
	if out != "" && !strings.HasSuffix(out, "\n") {
		t.Fatalf("no final newline: %q", out)
	}
	return strings.Split(strings.TrimSuffix(strip(out), "\n"), "\n")
}

func TestWidthLimit(t *testing.T) {
	src := strings.Repeat("中文字測試，", 30) + "\n\n" + strings.Repeat("word ", 60) +
		"\n\n> " + strings.Repeat("引用的文字 quote ", 20) + "\n\n- " + strings.Repeat("清單 item ", 20)
	for _, l := range lines(t, src, Width) {
		if w := width(l); w > Width {
			t.Errorf("line of %d columns: %q", w, l)
		}
	}
}

func TestWideCharsTwoColumns(t *testing.T) {
	got := lines(t, strings.Repeat("字", 10), 10)
	want := []string{"字字字字字", "字字字字字"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestNoLineStartsWithClosingPunct(t *testing.T) {
	// "。" would start the second line if breaking anywhere.
	got := lines(t, "一二三四。五六", 8)
	for _, l := range got[1:] {
		if strings.HasPrefix(l, "。") {
			t.Errorf("line starts with punctuation: %q", got)
		}
	}
}

func TestSoftBreaks(t *testing.T) {
	got := lines(t, "hello\nworld\n中文\n換行", 78)
	if len(got) != 1 || got[0] != "hello world 中文換行" {
		t.Errorf("got %q", got)
	}
	got = lines(t, "hard  \nbreak\\\nagain", 78)
	if strings.Join(got, "|") != "hard|break|again" {
		t.Errorf("hard breaks: %q", got)
	}
}

func TestEscapesControlCharacters(t *testing.T) {
	src := "evil \x1b[2J text\x07\n\n```\ncode \x1b[31m red\n```\n\n`x\x1by`"
	out := Render(src)
	for _, s := range []string{"\x1b[2J", "\x1b[31m", "\x07", "x\x1by"} {
		if strings.Contains(out, s) {
			t.Errorf("control characters reached the output: %q", out)
		}
	}
	if !strings.Contains(out, "^[[2J") || !strings.Contains(out, "^G") {
		t.Errorf("no caret forms: %q", out)
	}
	// What is left of ESC are our own SGR sequences.
	if rest := sgrRE.ReplaceAllString(out, ""); strings.ContainsRune(rest, 0x1b) {
		t.Errorf("stray ESC: %q", out)
	}
}

func TestHeadings(t *testing.T) {
	out := Render("# Big\n\n## Mid\n\n### Small")
	if !strings.Contains(out, "\x1b[1;33mBig\x1b[m\n") || !strings.Contains(out, "\x1b[1;37mMid\x1b[m\n") ||
		!strings.Contains(out, "\x1b[1;32mSmall\x1b[m") {
		t.Errorf("headings: %q", out)
	}
	got := lines(t, "# Big\n\n## Mid", 78)
	if got[1] != "──" || got[4] != "──" {
		t.Errorf("rules under headings: %q", got)
	}
}

func TestEmphasisAndCode(t *testing.T) {
	out := Render("a **b** *c* `d` ~~e~~")
	// Spaces keep the style before them: they look the same.
	if want := "a \x1b[1mb \x1b[0;1;36mc \x1b[0;33md \x1b[0;1;30me\x1b[m\n"; out != want {
		t.Errorf("got %q, want %q", out, want)
	}
	if strip(out) != "a b c d e\n" {
		t.Errorf("text: %q", strip(out))
	}
}

func TestRuby(t *testing.T) {
	got := strip(Render("讀作 {漢字|かんじ} 與 `{not|ruby}`"))
	if want := "讀作 漢字(かんじ) 與 {not|ruby}\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestLemmySupSubSpoilerFootnote(t *testing.T) {
	src := "H~2~O x^2^ note^[detail]\n\n::: spoiler Plot\nHidden **text**\n:::"
	got := strip(Render(src))
	for _, want := range []string{"H_2O", "x^2", "note[1]", "[防雷: Plot]", ": Hidden text", "[1] detail"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
}

func TestStylesNest(t *testing.T) {
	out := Render("> a **b** c")
	if out != "\x1b[36m: a \x1b[0;1;36mb\x1b[0;36m c\x1b[m\n" {
		t.Errorf("got %q", out)
	}
}

func TestCodeBlockVerbatim(t *testing.T) {
	src := "```\n" + strings.Repeat("x", 100) + "\n\tindented  *not em*\n```"
	got := lines(t, src, 78)
	if len(got) != 2 || got[0] != strings.Repeat("x", 100) || got[1] != "    indented  *not em*" {
		t.Errorf("got %q", got)
	}
}

func TestQuotes(t *testing.T) {
	got := lines(t, "> one\n>\n> two\n> > deep", 78)
	want := []string{": one", ":", ": two", ":", ": : deep"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestLists(t *testing.T) {
	got := lines(t, "- a\n- b\n  - c\n    - d\n\n9. x\n10. y\n\n- [ ] todo\n- [x] done", 78)
	want := []string{"• a", "• b", "   ○ c", "      ■ d", "", " 9. x", "10. y", "", "• [ ] todo", "• [x] done"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q, want %q", got, want)
	}
	// Wrapped items keep their indent.
	got = lines(t, "- "+strings.Repeat("word ", 10), 20)
	for _, l := range got[1:] {
		if !strings.HasPrefix(l, "   ") {
			t.Errorf("not indented: %q", got)
		}
	}
	// Loose lists keep blank lines between items.
	got = lines(t, "- a\n\n- b", 78)
	if strings.Join(got, "|") != "• a||• b" {
		t.Errorf("loose: %q", got)
	}
}

func TestLinks(t *testing.T) {
	got := lines(t, "[PTT](https://www.ptt.cc/) and <https://a.b/c> and https://x.y/z and [https://s.t](https://s.t)", 200)
	want := "PTT <https://www.ptt.cc/> and https://a.b/c and https://x.y/z and https://s.t"
	if len(got) != 1 || got[0] != want {
		t.Errorf("got %q, want %q", got, want)
	}
	// A link is never broken, even if wider than a line.
	long := "https://example.com/" + strings.Repeat("a", 100)
	got = lines(t, "see "+long+" now", 40)
	found := false
	for _, l := range got {
		if strings.Contains(l, long) {
			found = true
		}
	}
	if !found {
		t.Errorf("link broken: %q", got)
	}
	// Its brackets stay with it.
	got = lines(t, "a [text](https://example.com/abcdefghij)", 30)
	if got[len(got)-1] != "<https://example.com/abcdefghij>" {
		t.Errorf("got %q", got)
	}
}

func TestImages(t *testing.T) {
	got := lines(t, "![a cat](https://i.imgur.com/c.jpg)\n\n![](https://i.imgur.com/d.png)", 78)
	if strings.Join(got, "|") != "a cat https://i.imgur.com/c.jpg||https://i.imgur.com/d.png" {
		t.Errorf("got %q", got)
	}
}

func TestRule(t *testing.T) {
	got := lines(t, "a\n\n---\n\nb", 78)
	if got[2] != strings.Repeat("─", 39) {
		t.Errorf("got %q", got)
	}
}

func TestTable(t *testing.T) {
	got := lines(t, "| A | 中文 | n |\n|---|:---:|--:|\n| xyz | 一 | 1 |\n| b | 二三 | 100 |", 78)
	want := []string{
		"A   | 中文 |   n",
		"----+------+----",
		"xyz |  一  |   1",
		"b   | 二三 | 100",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestEntitiesAndEscapes(t *testing.T) {
	got := lines(t, `\*not\* &amp; &lt;b&gt; &#x4E2D;`, 78)
	if got[0] != "*not* & <b> 中" {
		t.Errorf("got %q", got)
	}
}

func TestEmpty(t *testing.T) {
	if got := Render(""); got != "" {
		t.Errorf("got %q", got)
	}
	if got := Render("\n\n  \n"); got != "" {
		t.Errorf("got %q", got)
	}
}

func TestCRLF(t *testing.T) {
	if got := strip(Render("a\r\nb\r\n\r\nc")); got != "a b\n\nc\n" {
		t.Errorf("got %q", got)
	}
}
