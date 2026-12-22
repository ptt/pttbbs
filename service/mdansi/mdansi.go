// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package mdansi renders Markdown (CommonMark with the GitHub extensions:
// tables, strikethrough, task lists, bare links) as ANSI text for the
// 80-column terminal of the BBS, so that a post written in Markdown reads
// as any other post there.
//
// Lines are wrapped at Width columns. Every character that is not ASCII
// takes two columns, as it does in Big5 (where all of them are double-byte),
// and a line never breaks inside a link, so that the terminal can still
// make it clickable. Control characters of the source (ESC above all) are
// shown in caret notation (^[) and never reach the terminal.
//
// Colors (SGR) are those a BBS terminal knows: bright (1), underline (4)
// and the eight colors; quotes take the ": " prefix of BBS replies.
package mdansi

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// Width is the width of the text Render makes: the 80 columns of the
// terminal, less the two the BBS editor keeps as its margin.
const Width = 78

var md = goldmark.New(goldmark.WithExtensions(extension.GFM))

// Render renders the Markdown src as lines of ANSI text, each ending in
// "\n", at most Width columns wide (but code, tables and links that are
// wider).
func Render(src string) string {
	return RenderWidth(src, Width)
}

// RenderWidth is Render for lines of width columns.
func RenderWidth(src string, width int) string {
	norm, footnotes := preprocessLemmy(strings.ReplaceAll(src, "\r\n", "\n"))
	b := []byte(norm)
	r := &renderer{src: b}
	r.blocks(md.Parser().Parse(text.NewReader(b)), ctx{width: width}, false)
	if len(footnotes) > 0 {
		r.line(nil, nil)
		r.line(nil, []piece{{strings.Repeat("─", width/2), styleRule}})
		for i, note := range footnotes {
			r.wrap([]span{{text: fmt.Sprintf("[%d] %s", i+1, note), st: styleQuote}}, ctx{width: width})
		}
	}
	for len(r.lines) > 0 && strings.TrimSpace(r.lines[len(r.lines)-1]) == "" {
		r.lines = r.lines[:len(r.lines)-1]
	}
	if len(r.lines) == 0 {
		return ""
	}
	return strings.Join(r.lines, "\n") + "\n"
}

func preprocessLemmy(src string) (string, []string) {
	if !strings.ContainsAny(src, ":{^~") {
		return src, nil
	}
	lines := strings.Split(src, "\n")
	out := make([]string, 0, len(lines))
	var footnotes []string
	inFence := false
	inSpoiler := false
	for _, line := range lines {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "```") || strings.HasPrefix(trim, "~~~") {
			inFence = !inFence
		}
		if !inFence {
			if !inSpoiler && strings.HasPrefix(trim, ":::") {
				rest := strings.TrimSpace(strings.TrimPrefix(trim, ":::"))
				if strings.HasPrefix(rest, "spoiler") {
					title := strings.TrimSpace(strings.TrimPrefix(rest, "spoiler"))
					if title == "" {
						title = "Spoiler"
					}
					inSpoiler = true
					out = append(out, fmt.Sprintf("> **[防雷: %s]**", expandLemmyInline(title, &footnotes)), ">")
					continue
				}
			} else if inSpoiler && trim == ":::" {
				inSpoiler = false
				out = append(out, "")
				continue
			}
			line = expandLemmyInlineOutsideCode(line, &footnotes)
		}
		if inSpoiler {
			out = append(out, "> "+line)
		} else {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n"), footnotes
}

func expandLemmyInlineOutsideCode(line string, footnotes *[]string) string {
	if !strings.ContainsAny(line, "{^~") {
		return line
	}
	if !strings.ContainsRune(line, '`') {
		return expandLemmyInline(line, footnotes)
	}
	var b strings.Builder
	for i := 0; i < len(line); {
		if line[i] == '`' {
			end := strings.IndexByte(line[i+1:], '`')
			if end >= 0 {
				b.WriteString(line[i : i+end+2])
				i += end + 2
				continue
			}
		}
		next := strings.IndexByte(line[i:], '`')
		if next < 0 {
			b.WriteString(expandLemmyInline(line[i:], footnotes))
			break
		}
		b.WriteString(expandLemmyInline(line[i:i+next], footnotes))
		i += next
	}
	return b.String()
}

// -----------------------------------------------------------------------------
// Styles

type style struct {
	bold, underline bool
	fg, bg          int // 30-37, 40-47; 0 for the default
}

var (
	styleH1     = style{bold: true, fg: 33}
	styleH2     = style{bold: true, fg: 37}
	styleH3     = style{bold: true, fg: 32}
	styleH4     = style{bold: true, fg: 36}
	styleRule1  = style{fg: 33}
	styleRule   = style{bold: true, fg: 30}
	styleStrong = style{bold: true}
	styleEm     = style{bold: true, fg: 36}
	styleStrike = style{bold: true, fg: 30}
	styleCode   = style{fg: 33}
	styleBlock  = style{fg: 32}
	styleQuote  = style{fg: 36}
	styleURL    = style{bold: true, fg: 34, underline: true}
)

// with is s with what o sets on top.
func (s style) with(o style) style {
	s.bold = s.bold || o.bold
	s.underline = s.underline || o.underline
	if o.fg != 0 {
		s.fg = o.fg
	}
	if o.bg != 0 {
		s.bg = o.bg
	}
	return s
}

func (s style) codes() string {
	var c []string
	if s.bold {
		c = append(c, "1")
	}
	if s.underline {
		c = append(c, "4")
	}
	if s.fg != 0 {
		c = append(c, strconv.Itoa(s.fg))
	}
	if s.bg != 0 {
		c = append(c, strconv.Itoa(s.bg))
	}
	return strings.Join(c, ";")
}

// sgr is the escape that changes the style from s to t.
func (s style) sgr(t style) string {
	switch {
	case s == t:
		return ""
	case t == style{}:
		return "\x1b[m"
	case s == style{}:
		return "\x1b[" + t.codes() + "m"
	}
	return "\x1b[0;" + t.codes() + "m"
}

// -----------------------------------------------------------------------------
// Text

// runeWidth is the columns r takes on the BBS: two for all but ASCII (as
// in Big5), none for combining marks.
func runeWidth(r rune) int {
	switch {
	case r < 0x80:
		return 1
	case unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf):
		return 0
	}
	return 2
}

// width is the columns s takes (control characters as their caret form).
func width(s string) int {
	n := 0
	for _, r := range s {
		if isControl(r) {
			n += 2
		} else {
			n += runeWidth(r)
		}
	}
	return n
}

func isControl(r rune) bool {
	return r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0)
}

// caret is a control character as it is shown: ^[ for ESC.
func caret(r rune) string {
	if r < 0x20 {
		return "^" + string(rune(r+'@'))
	}
	return "^?"
}

// safe is s with its control characters in caret form and tabs expanded
// (to stops of 4 from col).
func safe(s string, col int) string {
	if !strings.ContainsFunc(s, isControl) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\t':
			n := 4 - col%4
			b.WriteString(strings.Repeat(" ", n))
			col += n
		case isControl(r):
			b.WriteString(caret(r))
			col += 2
		default:
			b.WriteRune(r)
			col += runeWidth(r)
		}
	}
	return b.String()
}

// noBreakBefore and noBreakAfter are the punctuation a line should not
// start or end with.
const (
	noBreakBefore = "，。、；：？！）」』】》〉〕｝…—,.;:!?)]}>%'\""
	noBreakAfter  = "（「『【《〈〔｛([{<"
)

// -----------------------------------------------------------------------------
// Rendering

// ctx is where a block goes: the prefix of its first line and of the
// rest (quote marks, list markers and indents), the width of the lines,
// and the style of its text.
type ctx struct {
	first, rest []piece
	width       int
	base        style
}

// piece is text in a style.
type piece struct {
	text string
	st   style
}

func prefixWidth(p []piece) int {
	n := 0
	for _, x := range p {
		n += width(x.text)
	}
	return n
}

func appendPiece(p []piece, x piece) []piece {
	return append(append([]piece(nil), p...), x)
}

// next is c for the blocks after the first.
func (c ctx) next() ctx {
	c.first = c.rest
	return c
}

// avail is the columns left for text after the prefix.
func (c ctx) avail() int {
	return max(c.width-prefixWidth(c.rest), 10)
}

type renderer struct {
	src       []byte
	lines     []string
	footnotes []string
}

// line adds a line of pieces after prefix.
func (r *renderer) line(prefix []piece, pieces []piece) {
	var l lineBuf
	for _, p := range prefix {
		l.put(p.text, p.st)
	}
	for _, p := range pieces {
		l.put(p.text, p.st)
	}
	r.lines = append(r.lines, l.String())
}

// blank adds an empty line (the prefix of c without its trailing spaces).
func (r *renderer) blank(c ctx) {
	p := append([]piece(nil), c.rest...)
	for len(p) > 0 {
		t := strings.TrimRight(p[len(p)-1].text, " ")
		if t != "" {
			p[len(p)-1].text = t
			break
		}
		p = p[:len(p)-1]
	}
	r.line(p, nil)
}

// blocks renders the blocks under parent; tight leaves no blank line
// between them.
func (r *renderer) blocks(parent ast.Node, c ctx, tight bool) {
	i := 0
	for n := parent.FirstChild(); n != nil; n = n.NextSibling() {
		if i > 0 {
			if !tight {
				r.blank(c)
			}
			c = c.next()
		}
		before := len(r.lines)
		r.block(n, c)
		if len(r.lines) > before {
			i++
		}
	}
}

func (r *renderer) block(n ast.Node, c ctx) {
	switch n := n.(type) {
	case *ast.Paragraph, *ast.TextBlock:
		r.wrap(r.inlines(n, c.base), c)
	case *ast.Heading:
		st, rule := styleH4, style{}
		switch n.Level {
		case 1:
			st, rule = styleH1, styleRule1
		case 2:
			st, rule = styleH2, styleRule
		case 3:
			st = styleH3
		}
		spans := r.inlines(n, c.base.with(st))
		r.wrap(spans, c)
		if rule != (style{}) {
			w := min(max(spanWidth(spans), 2), c.avail())
			r.line(c.rest, []piece{{strings.Repeat("─", (w+1)/2), rule}})
		}
	case *ast.ThematicBreak:
		r.line(c.first, []piece{{strings.Repeat("─", c.avail()/2), styleRule}})
	case *ast.FencedCodeBlock, *ast.CodeBlock:
		r.code(n, c)
	case *ast.HTMLBlock:
		r.code(n, ctx{first: c.first, rest: c.rest, width: c.width, base: c.base})
	case *ast.Blockquote:
		q := piece{": ", styleQuote}
		r.blocks(n, ctx{first: appendPiece(c.first, q), rest: appendPiece(c.rest, q),
			width: c.width, base: c.base.with(styleQuote)}, false)
	case *ast.List:
		r.list(n, c)
	case *east.Table:
		r.table(n, c)
	default:
		r.blocks(n, c, false)
	}
}

// code renders the lines of a code block (or of HTML) as they are.
func (r *renderer) code(n ast.Node, c ctx) {
	st := c.base.with(styleBlock)
	if _, ok := n.(*ast.HTMLBlock); ok {
		st = c.base
	}
	lines := n.Lines()
	var all []string
	for i := 0; i < lines.Len(); i++ {
		seg := lines.At(i)
		all = append(all, strings.TrimRight(string(seg.Value(r.src)), "\n"))
	}
	if h, ok := n.(*ast.HTMLBlock); ok && h.HasClosure() {
		all = append(all, strings.TrimRight(string(h.ClosureLine.Value(r.src)), "\n"))
	}
	for len(all) > 0 && strings.TrimSpace(all[len(all)-1]) == "" {
		all = all[:len(all)-1]
	}
	for i, l := range all {
		prefix := c.rest
		if i == 0 {
			prefix = c.first
		}
		l = strings.TrimRight(safe(l, 0), " ")
		if l == "" {
			r.line(prefix, nil)
			continue
		}
		r.line(prefix, []piece{{l, st}})
	}
	if len(all) == 0 {
		r.line(c.first, nil)
	}
}

var bullets = []string{"• ", "○ ", "■ "}

func (r *renderer) list(n *ast.List, c ctx) {
	depth := 0
	for p := n.Parent(); p != nil; p = p.Parent() {
		if _, ok := p.(*ast.List); ok {
			depth++
		}
	}
	num, last := n.Start, n.Start+n.ChildCount()-1
	markerW := len(strconv.Itoa(last)) + 2
	i := 0
	for item := n.FirstChild(); item != nil; item = item.NextSibling() {
		if i > 0 {
			if !n.IsTight {
				r.blank(c)
			}
			c = c.next()
		}
		marker := bullets[depth%len(bullets)]
		if n.IsOrdered() {
			s := strconv.Itoa(num) + string(n.Marker) + " "
			marker = strings.Repeat(" ", max(markerW-len(s), 0)) + s
			num++
		}
		ic := ctx{first: appendPiece(c.first, piece{marker, c.base}),
			rest:  appendPiece(c.rest, piece{strings.Repeat(" ", width(marker)), style{}}),
			width: c.width, base: c.base}
		before := len(r.lines)
		r.blocks(item, ic, n.IsTight)
		if len(r.lines) == before {
			r.line(ic.first, nil)
		}
		i++
	}
}

// table renders a table in columns as wide as their widest cell.
func (r *renderer) table(t *east.Table, c ctx) {
	var rows [][][]piece
	var widths []int
	header := 0
	for row := t.FirstChild(); row != nil; row = row.NextSibling() {
		_, isHeader := row.(*east.TableHeader)
		var cells [][]piece
		for cell := row.FirstChild(); cell != nil; cell = cell.NextSibling() {
			st := c.base
			if isHeader {
				st = st.with(styleStrong)
			}
			ps := flatten(r.inlines(cell, st))
			cells = append(cells, ps)
			if i := len(cells) - 1; i >= len(widths) {
				widths = append(widths, 0)
			}
			widths[len(cells)-1] = max(widths[len(cells)-1], piecesWidth(ps))
		}
		rows = append(rows, cells)
		if isHeader {
			header = len(rows)
		}
	}
	sep := piece{" | ", c.base}
	for i, cells := range rows {
		var line []piece
		for j, w := range widths {
			if j > 0 {
				line = append(line, sep)
			}
			var cell []piece
			if j < len(cells) {
				cell = cells[j]
			}
			pad := w - piecesWidth(cell)
			left, right := 0, pad
			if j < len(t.Alignments) {
				switch t.Alignments[j] {
				case east.AlignRight:
					left, right = pad, 0
				case east.AlignCenter:
					left, right = pad/2, pad-pad/2
				}
			}
			line = append(line, piece{strings.Repeat(" ", left), style{}})
			line = append(line, cell...)
			if j < len(widths)-1 {
				line = append(line, piece{strings.Repeat(" ", right), style{}})
			}
		}
		prefix := c.rest
		if i == 0 {
			prefix = c.first
		}
		r.line(prefix, trimPieces(line))
		if i+1 == header {
			var rule []string
			for _, w := range widths {
				rule = append(rule, strings.Repeat("-", max(w, 1)))
			}
			r.line(c.rest, []piece{{strings.Join(rule, "-+-"), c.base}})
		}
	}
}

func piecesWidth(ps []piece) int {
	n := 0
	for _, p := range ps {
		n += width(p.text)
	}
	return n
}

// trimPieces drops the spaces at the end of ps.
func trimPieces(ps []piece) []piece {
	for len(ps) > 0 {
		t := strings.TrimRight(ps[len(ps)-1].text, " ")
		if t != "" {
			ps[len(ps)-1].text = t
			break
		}
		ps = ps[:len(ps)-1]
	}
	return ps
}

// -----------------------------------------------------------------------------
// Inlines

// span is inline text: a run of text, a link (never broken), or a soft or
// hard line break.
type span struct {
	text       string
	st         style
	link       bool
	soft, hard bool
}

func spanWidth(spans []span) int {
	n := 0
	for _, s := range spans {
		n += width(s.text)
	}
	return n
}

// plain is the text of the inlines under n, without styles.
func (r *renderer) plain(n ast.Node) string {
	var b strings.Builder
	for _, s := range r.inlines(n, style{}) {
		switch {
		case s.soft || s.hard:
			b.WriteByte(' ')
		default:
			b.WriteString(s.text)
		}
	}
	return b.String()
}

func (r *renderer) inlines(n ast.Node, st style) []span {
	var out []span
	r.inline(n, st, &out)
	return out
}

func expandLemmyInline(s string, footnotes *[]string) string {
	if !strings.ContainsAny(s, "{^~") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '\\' && i+1 < len(s) {
			b.WriteString(s[i : i+2])
			i += 2
			continue
		}
		if s[i] == '{' {
			if end := strings.IndexByte(s[i+1:], '}'); end >= 0 {
				inner := s[i+1 : i+1+end]
				if bar := strings.IndexByte(inner, '|'); bar > 0 && bar < len(inner)-1 &&
					!strings.ContainsAny(inner, "{\n") && !strings.ContainsRune(inner[bar+1:], '|') {
					b.WriteString(inner[:bar])
					b.WriteByte('(')
					b.WriteString(inner[bar+1:])
					b.WriteByte(')')
					i += end + 2
					continue
				}
			}
		}
		if s[i] == '^' {
			if i+1 < len(s) && s[i+1] == '[' {
				if end := strings.IndexByte(s[i+2:], ']'); end > 0 {
					note := s[i+2 : i+2+end]
					if !strings.ContainsRune(note, '\n') {
						*footnotes = append(*footnotes, note)
						fmt.Fprintf(&b, "[%d]", len(*footnotes))
						i += end + 3
						continue
					}
				}
			} else if end := strings.IndexByte(s[i+1:], '^'); end > 0 {
				sup := s[i+1 : i+1+end]
				if !strings.ContainsAny(sup, "[\n") {
					if strings.ContainsRune(sup, ' ') {
						b.WriteString("^(" + sup + ")")
					} else {
						b.WriteString("^" + sup)
					}
					i += end + 2
					continue
				}
			}
		}
		if s[i] == '~' {
			if i+1 < len(s) && s[i+1] == '~' {
				for i < len(s) && s[i] == '~' {
					b.WriteByte('~')
					i++
				}
				continue
			}
			if end := strings.IndexByte(s[i+1:], '~'); end > 0 {
				sub := s[i+1 : i+1+end]
				if !strings.ContainsAny(sub, "~\n") {
					if strings.ContainsRune(sub, ' ') {
						b.WriteString("_(" + sub + ")")
					} else {
						b.WriteString("_" + sub)
					}
					i += end + 2
					continue
				}
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func (r *renderer) inline(parent ast.Node, st style, out *[]span) {
	for n := parent.FirstChild(); n != nil; n = n.NextSibling() {
		switch n := n.(type) {
		case *ast.Text:
			v := n.Segment.Value(r.src)
			if !n.IsRaw() {
				v = util.ResolveEntityNames(util.ResolveNumericReferences(util.UnescapePunctuations(v)))
			}
			*out = append(*out, span{text: string(v), st: st})
			switch {
			case n.HardLineBreak():
				*out = append(*out, span{hard: true})
			case n.SoftLineBreak():
				*out = append(*out, span{soft: true, st: st})
			}
		case *ast.String:
			*out = append(*out, span{text: string(n.Value), st: st})
		case *ast.CodeSpan:
			var b strings.Builder
			for t := n.FirstChild(); t != nil; t = t.NextSibling() {
				if tt, ok := t.(*ast.Text); ok {
					b.Write(tt.Segment.Value(r.src))
					if tt.SoftLineBreak() {
						b.WriteByte(' ')
					}
				} else if s, ok := t.(*ast.String); ok {
					b.Write(s.Value)
				}
			}
			*out = append(*out, span{text: b.String(), st: st.with(styleCode)})
		case *ast.Emphasis:
			e := styleEm
			if n.Level >= 2 {
				e = styleStrong
			}
			r.inline(n, st.with(e), out)
		case *east.Strikethrough:
			r.inline(n, st.with(styleStrike), out)
		case *ast.Link:
			dest := string(n.Destination)
			label := strings.TrimSpace(r.plain(n))
			if dest == "" || label == dest {
				if dest == "" {
					r.inline(n, st, out)
				} else {
					*out = append(*out, span{text: dest, st: st.with(styleURL), link: true})
				}
				continue
			}
			r.inline(n, st, out)
			*out = append(*out, span{text: " <", st: st},
				span{text: dest, st: st.with(styleURL), link: true}, span{text: ">", st: st})
		case *ast.Image:
			if alt := strings.TrimSpace(r.plain(n)); alt != "" {
				*out = append(*out, span{text: alt + " ", st: st})
			}
			*out = append(*out, span{text: string(n.Destination), st: st.with(styleURL), link: true})
		case *ast.AutoLink:
			*out = append(*out, span{text: string(n.Label(r.src)), st: st.with(styleURL), link: true})
		case *ast.RawHTML:
			for i := 0; i < n.Segments.Len(); i++ {
				seg := n.Segments.At(i)
				*out = append(*out, span{text: strings.ReplaceAll(string(seg.Value(r.src)), "\n", " "), st: st})
			}
		case *east.TaskCheckBox:
			box := "[ ] "
			if n.IsChecked {
				box = "[x] "
			}
			*out = append(*out, span{text: box, st: st})
		default:
			r.inline(n, st, out)
		}
	}
}

// flatten makes spans one line of pieces (for table cells).
func flatten(spans []span) []piece {
	var ps []piece
	for _, s := range spans {
		t := s.text
		if s.soft || s.hard {
			t = " "
		}
		if t = safe(t, 0); t != "" {
			ps = append(ps, piece{t, s.st})
		}
	}
	return ps
}

// -----------------------------------------------------------------------------
// Wrapping

// atom is what a line is made of: a character (or a link, or a control
// character in caret form), or a space, or a line break.
type atom struct {
	text  string
	st    style
	w     int
	space bool
	hard  bool
	// brk: a line may break before it (not only at spaces).
	brk bool
	// link: never broken, and kept on one line even if too wide.
	link bool
}

// atoms makes spans into atoms, deciding where lines may break: at spaces,
// and around wide characters (but not before closing punctuation or after
// opening). A soft break is a space, or nothing between wide characters.
func atoms(spans []span) []atom {
	var as []atom
	var prev rune // last character, 0 after a space or break
	for i, s := range spans {
		switch {
		case s.hard:
			as = append(as, atom{hard: true})
			prev = 0
			continue
		case s.soft:
			next := firstRune(spans[i+1:])
			if prev != 0 && runeWidth(prev) == 2 && runeWidth(next) == 2 {
				continue
			}
			as = append(as, atom{text: " ", st: s.st, w: 1, space: true})
			prev = 0
			continue
		case s.link:
			if s.text == "" {
				continue
			}
			as = append(as, atom{text: safe(s.text, 0), st: s.st, w: width(s.text), link: true,
				brk: prev != 0 && !strings.ContainsRune(noBreakAfter, prev)})
			prev, _ = utf8.DecodeLastRuneInString(s.text)
			continue
		}
		for _, c := range s.text {
			if c == ' ' || c == '\t' || c == '\n' {
				as = append(as, atom{text: " ", st: s.st, w: 1, space: true})
				prev = 0
				continue
			}
			a := atom{text: string(c), st: s.st, w: runeWidth(c)}
			if isControl(c) {
				a.text, a.w = caret(c), 2
			}
			wide := a.w == 2 || (prev != 0 && runeWidth(prev) == 2)
			a.brk = prev != 0 && wide && a.w > 0 &&
				!strings.ContainsRune(noBreakBefore, c) && !strings.ContainsRune(noBreakAfter, prev)
			as = append(as, a)
			prev = c
		}
	}
	return as
}

func firstRune(spans []span) rune {
	for _, s := range spans {
		if s.hard || s.soft {
			return 0
		}
		if s.text != "" {
			r, _ := utf8.DecodeRuneInString(s.text)
			return r
		}
	}
	return 0
}

// lineBuf is a line being written, with the style it is in.
type lineBuf struct {
	b   strings.Builder
	cur style
	w   int
}

func (l *lineBuf) put(s string, st style) {
	if s == "" {
		return
	}
	if strings.TrimLeft(s, " ") == "" && !st.underline && st.bg == 0 {
		st = l.cur // spaces look the same in any color
	}
	l.b.WriteString(l.cur.sgr(st))
	l.cur = st
	l.b.WriteString(s)
	l.w += width(s)
}

func (l *lineBuf) String() string {
	return l.b.String() + l.cur.sgr(style{})
}

// wrap renders spans as lines of at most c.avail() columns after the
// prefixes of c.
func (r *renderer) wrap(spans []span, c ctx) {
	as := atoms(spans)
	limit := c.avail()
	var cur []piece
	curW := 0
	var pending []atom // spaces before the next word
	started := false
	flush := func() {
		prefix := c.rest
		if !started {
			prefix = c.first
		}
		r.line(prefix, mergePieces(cur))
		started = true
		cur, curW, pending = nil, 0, nil
	}
	for i := 0; i < len(as); {
		a := as[i]
		switch {
		case a.hard:
			flush()
			i++
			continue
		case a.space:
			if curW > 0 {
				pending = append(pending, a)
			}
			i++
			continue
		}
		// The word: atoms up to the next space, break or place to break.
		j := i + 1
		for j < len(as) && !as[j].space && !as[j].hard && !as[j].brk {
			j++
		}
		word := as[i:j]
		ww := 0
		for _, x := range word {
			ww += x.w
		}
		if curW > 0 && curW+len(pending)+ww > limit {
			flush()
		}
		for _, p := range pending {
			cur = append(cur, piece{p.text, p.st})
			curW += p.w
		}
		pending = nil
		for k, x := range word {
			// Too long for a line: cut, but not at a link.
			if curW > 0 && curW+x.w > limit && !x.link && (k == 0 || !word[k-1].link) {
				flush()
			}
			cur = append(cur, piece{x.text, x.st})
			curW += x.w
		}
		i = j
	}
	if curW > 0 {
		flush()
	}
}

// mergePieces joins neighbours of the same style.
func mergePieces(ps []piece) []piece {
	var out []piece
	for _, p := range ps {
		if n := len(out); n > 0 && out[n-1].st == p.st {
			out[n-1].text += p.text
			continue
		}
		out = append(out, p)
	}
	return out
}
