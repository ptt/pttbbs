// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package model

// The header lines the BBS shows over a post:
//
//	作者: alice (Alice) 看板: Test
//	標題: Hello
//	時間: Mon Nov 30 22:53:26 2026
//
// With RenderHeaders they are not in the content but made from the fields of
// the post whenever it is shown, so that they follow its title. Without, the
// content is all there is: posts kept before this, those whose author
// changed or removed the header in mbbsd, and texts never given one.
// Markdown never has them in the content. BBS-only: Lemmy has no such lines.

import (
	"strconv"
	"strings"
	"time"

	"bof/lib/posthead"
)

// BBSHeader is what the header needs beyond the fields of the post.
type BBSHeader struct {
	RenderHeaders bool `json:"bbs_render_headers,omitempty"`
	// HeaderNickname: of the author, as it was then.
	HeaderNickname string `json:"bbs_header_nickname,omitempty"`
	// HeaderTime: the time shown, 0 if that of the post.
	HeaderTime int64 `json:"bbs_header_time,omitempty"`
}

// headerTime is how ctime() shows a time.
const headerTime = "Mon Jan _2 15:04:05 2006"

// Lines is the header, and the blank line after it, of a post with these
// fields, as bof_bbs_format_post_header() writes it; the time in the local
// time zone.
func (h BBSHeader) Lines(author, community, title string, when int64) string {
	var b strings.Builder
	b.WriteString("作者: " + author + " (" + h.HeaderNickname + ")")
	if community != "" {
		b.WriteString(" 看板: " + community)
	}
	if h.HeaderTime != 0 {
		when = h.HeaderTime
	}
	b.WriteString("\n標題: " + title + "\n")
	b.WriteString("時間: " + time.Unix(when, 0).Format(headerTime) + "\n\n")
	return b.String()
}

// TakeHeader moves the header at the start of the content of a new BBS post
// into its fields, if they give the very same lines back.
func (p *Post) TakeHeader() {
	header := posthead.Of(p.Content)
	lines := strings.Split(header, "\n")
	if p.RenderHeaders || p.BodyFormat != BodyFormatBBS || len(lines) != 5 {
		return
	}
	nick, ok := strings.CutPrefix(lines[0], "作者: "+p.CreatorName+" (")
	nick, ok2 := strings.CutSuffix(nick, ") 看板: "+p.Community)
	at, err := time.ParseInLocation(headerTime, strings.TrimPrefix(lines[2], "時間: "), time.Local)
	if !ok || !ok2 || err != nil {
		return
	}
	h := BBSHeader{RenderHeaders: true, HeaderNickname: nick}
	if at.Unix() != p.CreatedAt {
		h.HeaderTime = at.Unix()
	}
	if h.Lines(p.CreatorName, p.Community, p.Title, p.CreatedAt) == header && h.kept() == h {
		p.BBSHeader, p.Content = h, p.Content[len(header):]
	}
}

// kept is h as it is after being written and read back.
func (h BBSHeader) kept() BBSHeader {
	var b strings.Builder
	h.writeRFC822(&b)
	return BBSHeaderFromRFC822(DecodeRFC822PostMeta([]byte(b.String())))
}

func (h BBSHeader) writeRFC822(b *strings.Builder) {
	if h.RenderHeaders {
		b.WriteString("RenderHeaders: true\n")
	}
	if h.HeaderNickname != "" {
		b.WriteString("HeaderNickname: " + strconv.Quote(h.HeaderNickname) + "\n")
	}
	if h.HeaderTime != 0 {
		b.WriteString("HeaderTime: " + strconv.FormatInt(h.HeaderTime, 10) + "\n")
	}
}

// BBSHeaderFromRFC822 reads the headers of writeRFC822.
func BBSHeaderFromRFC822(meta map[string]string) BBSHeader {
	h := BBSHeader{RenderHeaders: meta["RenderHeaders"] == "true"}
	h.HeaderNickname, _ = strconv.Unquote(meta["HeaderNickname"])
	h.HeaderTime, _ = strconv.ParseInt(meta["HeaderTime"], 10, 64)
	return h
}
