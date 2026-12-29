// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

// BBS articles have ANSI sequences for colors. Mails sent out have them
// as plain text (without the sequences) and as HTML (with the colors).

import (
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/width"
)

// The colors of BBS terminals: 0-7 normal, 8-15 bright (bold).
var ansiPalette = [16]string{
	"#000000", "#800000", "#008000", "#808000",
	"#000080", "#800080", "#008080", "#c0c0c0",
	"#808080", "#ff0000", "#00ff00", "#ffff00",
	"#0000ff", "#ff00ff", "#00ffff", "#ffffff",
}

const (
	defaultFG = 7
	defaultBG = 0
)

// ansiState is the attributes set by SGR (ESC [ ... m).
type ansiState struct {
	fg, bg    int // 0-7
	bold      bool
	underline bool
	reverse   bool
}

func defaultANSI() ansiState { return ansiState{fg: defaultFG, bg: defaultBG} }

func (a *ansiState) apply(params string) {
	if params == "" {
		*a = defaultANSI()
		return
	}
	for _, p := range strings.Split(params, ";") {
		n, err := strconv.Atoi(p)
		if p == "" {
			n, err = 0, nil
		}
		if err != nil {
			continue
		}
		switch {
		case n == 0:
			*a = defaultANSI()
		case n == 1:
			a.bold = true
		case n == 4:
			a.underline = true
		case n == 7:
			a.reverse = true
		case n == 22:
			a.bold = false
		case n == 24:
			a.underline = false
		case n == 27:
			a.reverse = false
		case n >= 30 && n <= 37:
			a.fg = n - 30
		case n == 39:
			a.fg = defaultFG
		case n >= 40 && n <= 47:
			a.bg = n - 40
		case n == 49:
			a.bg = defaultBG
		}
	}
}

// style gives the CSS of the state, or "" for the default.
func (a ansiState) style() string {
	fg, bg := a.fg, a.bg
	if a.bold {
		fg += 8
	}
	if a.reverse {
		fg, bg = bg, fg
	}
	var css []string
	if fg != defaultFG {
		css = append(css, "color:"+ansiPalette[fg])
	}
	if bg != defaultBG {
		css = append(css, "background-color:"+ansiPalette[bg])
	}
	if a.underline {
		css = append(css, "text-decoration:underline")
	}
	return strings.Join(css, ";")
}

// scanANSI splits s into text and SGR parameters. Other escape sequences
// (cursor moves, PTT's "ESC *x" ...) are dropped, and so are control
// characters but tabs and line breaks. The text is always valid UTF-8.
func scanANSI(s string, text func(string), sgr func(string)) {
	s = strings.ToValidUTF8(strings.ReplaceAll(s, "\r\n", "\n"), "?")
	start := 0
	flush := func(end int) {
		if end > start {
			text(s[start:end])
		}
	}
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == 0x1b:
			flush(i)
			i++
			if i < len(s) && s[i] == '[' {
				j := i + 1
				for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
					j++
				}
				if j < len(s) && s[j] == 'm' {
					sgr(s[i+1 : j])
				}
				i = j + 1
			} else if i < len(s) && isPrintASCII(s[i]) {
				// ESC x, including PTT's ESC * x; a lone ESC before
				// a non-ASCII character must not take a part of it.
				i++
				if s[i-1] == '*' && i < len(s) && isPrintASCII(s[i]) {
					i++
				}
			}
			start = i
		case c < ' ' && c != '\n' && c != '\t', c == 0x7f:
			flush(i)
			i++
			start = i
		default:
			i++
		}
	}
	flush(len(s))
}

func isPrintASCII(c byte) bool { return c >= ' ' && c < 0x7f }

// plainText makes a BBS article readable in a mail: no ANSI sequences or
// other control characters but tabs and line breaks.
func plainText(s string) string {
	var sb strings.Builder
	scanANSI(s, func(t string) { sb.WriteString(t) }, func(string) {})
	return sb.String()
}

const wideSpan = `<span style="display:inline-block;width:2ch">`

const commentLineMark = 0x1e

type nestComment struct {
	user      string
	floor     string
	date      string // "MM/DD HH:MM"
	isOP      bool
	isDeleted bool
	isEdited  bool
	lines     []nestCommentLine
}

type nestCommentLine struct {
	text string
	cont bool // '\' soft wrap continuation
}

func parseNestHeader(line string) (nestComment, bool) {
	var c nestComment
	if line == "" || line[0] != commentLineMark {
		return c, false
	}
	p := line[1:]
	if strings.HasPrefix(p, "*") {
		c.isOP = true
		p = p[1:]
	}
	if strings.HasPrefix(p, "-") || strings.HasPrefix(p, "!") {
		c.isDeleted = true
		p = p[1:]
	}
	user, rest, ok := strings.Cut(p, "|")
	if !ok || user == "" || user[0] == ' ' {
		return c, false
	}
	c.user = user

	floorPart, rest, ok := strings.Cut(rest, "|")
	if !ok || floorPart == "" {
		return c, false
	}
	if strings.HasPrefix(floorPart, "~") {
		c.isEdited = true
		floorPart = floorPart[1:]
	}
	if floorPart == "" {
		return c, false
	}
	for i := 0; i < len(floorPart); i++ {
		if floorPart[i] < '0' || floorPart[i] > '9' {
			return c, false
		}
	}
	c.floor = floorPart

	datePart, rest, ok := strings.Cut(rest, "|")
	if !ok || len(datePart) != 16 { // "MM/DD/YYYY HH:MM"
		return c, false
	}
	c.date = datePart[:5] + " " + datePart[11:16]

	_, text, ok := strings.Cut(rest, "|")
	if !ok {
		return c, false
	}
	c.lines = []nestCommentLine{{text: text}}
	return c, true
}

func parseNestMore(line string) (user string, isOP, cont bool, text string, ok bool) {
	if line == "" || line[0] != commentLineMark {
		return "", false, false, "", false
	}
	p := line[1:]
	if strings.HasPrefix(p, "*") {
		isOP = true
		p = p[1:]
	}
	if strings.HasPrefix(p, "+") {
		p = p[1:]
	} else if strings.HasPrefix(p, `\`) {
		cont = true
		p = p[1:]
	} else {
		return "", false, false, "", false
	}
	user, text, ok = strings.Cut(p, "|")
	if !ok || user == "" {
		return "", false, false, "", false
	}
	return user, isOP, cont, text, true
}

func writeNestCommentsHTML(sb *strings.Builder, lines []string, wideTag string) {
	var comments []nestComment
	for _, l := range lines {
		if c, ok := parseNestHeader(l); ok {
			comments = append(comments, c)
			continue
		}
		if user, isOP, cont, text, ok := parseNestMore(l); ok {
			if len(comments) > 0 && comments[len(comments)-1].user == user {
				comments[len(comments)-1].lines = append(comments[len(comments)-1].lines, nestCommentLine{text: text, cont: cont})
				continue
			}
			comments = append(comments, nestComment{
				user:  user,
				isOP:  isOP,
				lines: []nestCommentLine{{text: text}},
			})
			continue
		}
		// Fallback for unexpected RS lines
		writeANSIHTML(sb, l+"\n", wideTag)
	}
	if len(comments) == 0 {
		return
	}
	sb.WriteString(`<div class="nest-comments">`)
	for _, c := range comments {
		cls := "c-row"
		if c.isOP {
			cls += " c-op"
		}
		if c.isDeleted {
			cls += " c-del"
		}
		sb.WriteString(`<div class="` + cls + `"><span class="c-user">` + html.EscapeString(c.user) + `</span><span class="c-body">`)
		for i, cl := range c.lines {
			if i > 0 && !cl.cont {
				sb.WriteString("<br>")
			}
			writeANSIHTML(sb, cl.text, wideTag)
		}
		sb.WriteString(`</span>`)
		if c.floor != "" {
			sb.WriteString(`<span class="c-meta">`)
			if c.date != "" {
				sb.WriteString(html.EscapeString(c.date) + " ")
			}
			sb.WriteString("#")
			if c.isEdited {
				sb.WriteString(`<span class="c-edit">~</span>`)
			}
			sb.WriteString(html.EscapeString(c.floor) + `</span>`)
		}
		sb.WriteString("</div>\n")
	}
	sb.WriteString("</div>\n")
}

var (
	pmoreReAuthor = regexp.MustCompile(`^(作者|寄信者|發信人)\s*:\s*(.*)$`)
	pmoreReBoard  = regexp.MustCompile(`^(.*?)\s+(?:看板|站內)\s*:\s*(\S+)\s*$`)
	pmoreReTitle  = regexp.MustCompile(`^標題\s*:\s*(.*)$`)
	pmoreReTime   = regexp.MustCompile(`^時間\s*:\s*(.*)$`)
	pmoreReSep    = regexp.MustCompile(`^[─━=\-\s]{10,}$`)
)

func writePmoreRow(sb *strings.Builder, label, val, board string) {
	sb.WriteString(`<div class="pmore-row"><span class="pmore-lbl"> `)
	sb.WriteString(html.EscapeString(label))
	sb.WriteString(` </span><span class="pmore-val">`)
	sb.WriteString(html.EscapeString(val))
	sb.WriteString(`</span>`)
	if board != "" {
		sb.WriteString(`<span class="pmore-lbl">看板</span><span class="pmore-board-val">`)
		sb.WriteString(html.EscapeString(board))
		sb.WriteString(`</span>`)
	}
	sb.WriteString("</div>\n")
}

// extractPmoreHeader strips plain BBS header lines from the top of s and
// returns the rendered pmore header HTML and the remaining body.
func extractPmoreHeader(s string) (hdrHTML, rest string) {
	lines := strings.SplitN(s, "\n", 5)
	if len(lines) < 3 {
		return "", s
	}
	m1 := pmoreReAuthor.FindStringSubmatch(plainText(lines[0]))
	m2 := pmoreReTitle.FindStringSubmatch(plainText(lines[1]))
	m3 := pmoreReTime.FindStringSubmatch(plainText(lines[2]))
	if m1 == nil || m2 == nil || m3 == nil {
		return "", s
	}

	authorVal := strings.TrimRight(m1[2], " \t")
	boardVal := ""
	if bm := pmoreReBoard.FindStringSubmatch(authorVal); bm != nil {
		authorVal = strings.TrimRight(bm[1], " \t")
		boardVal = bm[2]
	}

	drop := 3
	if len(lines) > 3 && pmoreReSep.MatchString(plainText(lines[3])) {
		drop = 4
	}
	cut := 0
	for i := 0; i < drop; i++ {
		cut += len(lines[i]) + 1
	}
	if cut >= len(s) {
		rest = ""
	} else {
		rest = s[cut:]
	}

	var sb strings.Builder
	sb.WriteString(`<div class="pmore-hdr">`)
	writePmoreRow(&sb, m1[1], authorVal, boardVal)
	writePmoreRow(&sb, "標題", strings.TrimRight(m2[1], " \t"), "")
	writePmoreRow(&sb, "時間", strings.TrimRight(m3[1], " \t"), "")
	sb.WriteString("</div>\n")
	return sb.String(), rest
}

// mailHTML renders a BBS mail as a standalone UTF-8 HTML file styled by
// mail.css, for mailbox zip exports.
func mailHTML(title, s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	const wideTag = `<span class="w">`
	var sb strings.Builder

	hdr, body := extractPmoreHeader(s)
	sb.WriteString(hdr)

	if !strings.ContainsRune(body, commentLineMark) {
		sb.WriteString(`<pre class="ansi">`)
		writeANSIHTML(&sb, body, wideTag)
		sb.WriteString("</pre>")
	} else {
		lines := strings.Split(body, "\n")
		var textBuf strings.Builder
		flushText := func() {
			if textBuf.Len() == 0 {
				return
			}
			sb.WriteString(`<pre class="ansi">`)
			writeANSIHTML(&sb, textBuf.String(), wideTag)
			sb.WriteString("</pre>\n")
			textBuf.Reset()
		}
		for i := 0; i < len(lines); {
			if len(lines[i]) > 0 && lines[i][0] == commentLineMark {
				flushText()
				j := i + 1
				for j < len(lines) && len(lines[j]) > 0 && lines[j][0] == commentLineMark {
					j++
				}
				writeNestCommentsHTML(&sb, lines[i:j], wideTag)
				i = j
				continue
			}
			if textBuf.Len() > 0 {
				textBuf.WriteByte('\n')
			}
			textBuf.WriteString(lines[i])
			i++
		}
		flushText()
	}

	return `<!DOCTYPE html>
<html><head><meta charset="UTF-8"><title>` + html.EscapeString(title) + `</title><link rel="stylesheet" href="mail.css"></head>
<body class="mail-view">` + sb.String() + `</body></html>
`
}

func writeANSIHTML(sb *strings.Builder, s, wideTag string) {
	state := defaultANSI()
	open := "" // the style of the open span
	scanANSI(s, func(t string) {
		if st := state.style(); st != open {
			if open != "" {
				sb.WriteString("</span>")
			}
			if st != "" {
				fmt.Fprintf(sb, `<span style="%s">`, st)
			}
			open = st
		}
		writeColumns(sb, t, wideTag)
	}, func(p string) { state.apply(p) })
	if open != "" {
		sb.WriteString("</span>")
	}
}

// htmlText renders a BBS article as HTML, with the colors on a black
// background like a BBS terminal.
func htmlText(s string) string {
	var sb strings.Builder
	writeANSIHTML(&sb, s, wideSpan)

	// Mail programs drop <style> and some ignore the background of <div>,
	// so it is an inline styled table with bgcolor.
	return `<!DOCTYPE html>
<html><head><meta http-equiv="Content-Type" content="text/html; charset=UTF-8"></head>
<body style="margin:0;padding:0">
<table width="100%" cellpadding="12" cellspacing="0" border="0" bgcolor="#000000" style="background-color:#000000"><tr><td>
<pre style="margin:0;color:#c0c0c0;background-color:#000000;font-family:MingLiU,'細明體','Noto Sans Mono CJK TC','Sarasa Mono TC','WenQuanYi Zen Hei Mono',monospace;font-size:15px;line-height:1;white-space:pre-wrap;word-break:break-all">` +
		sb.String() + "</pre>\n</td></tr></table>\n</body></html>\n"
}

// isNarrowWide tells if r is in two columns in BBS terminals, but may be
// in one with the fonts of mail programs.
func isNarrowWide(r rune) bool {
	if r < 0x80 {
		return false
	}
	switch width.LookupRune(r).Kind() {
	case width.EastAsianWide, width.EastAsianFullwidth:
		return false
	}
	return true
}

// writeColumns writes text as HTML, with the characters that should be
// in two columns kept so.
func writeColumns(sb *strings.Builder, t, wideTag string) {
	start := 0
	for i := 0; i < len(t); {
		r, size := utf8.DecodeRuneInString(t[i:])
		if !isNarrowWide(r) {
			i += size
			continue
		}
		sb.WriteString(html.EscapeString(t[start:i]))
		sb.WriteString(wideTag)
		sb.WriteString(html.EscapeString(t[i : i+size]))
		sb.WriteString("</span>")
		i += size
		start = i
	}
	sb.WriteString(html.EscapeString(t[start:]))
}

// joinSplitBig5 moves the escape sequences in the middle of Big5
// characters (for two colors in one character) to after them, so the
// characters can be decoded; such a character takes the first color.
func joinSplitBig5(b []byte) []byte {
	if !strings.Contains(string(b), "\x1b") {
		return b
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); {
		c := b[i]
		if c < 0x81 || c == 0xff {
			out = append(out, c)
			i++
			continue
		}
		// a lead byte: skip the escape sequences after it
		j := i + 1
		for j < len(b) && b[j] == 0x1b {
			k := j + 1
			if k < len(b) && b[k] == '[' {
				k++
				for k < len(b) && (b[k] < 0x40 || b[k] > 0x7e) {
					k++
				}
			}
			j = k + 1
		}
		if j > i+1 && j < len(b) && (b[j] >= 0x40 && b[j] != 0x7f) {
			out = append(out, c, b[j])
			out = append(out, b[i+1:j]...)
			i = j + 1
			continue
		}
		if i+1 < len(b) {
			out = append(out, c, b[i+1])
			i += 2
			continue
		}
		out = append(out, c)
		i++
	}
	return out
}
