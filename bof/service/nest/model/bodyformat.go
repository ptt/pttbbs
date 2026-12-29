// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package model

// The format of the body of a post (bbs_body_format). BBS posts keep the
// text the BBS shows (with the header lines of the author, title and
// time); Markdown posts keep only the Markdown source (Lemmy's post.body),
// and the BBS is shown a rendering of it (BBSContent). BBS-only: Lemmy
// bodies are always Markdown, BBS bodies never were.

import (
	"fmt"
	"strings"
	"time"

	"bof/lib/mdansi"
)

type BodyFormat string

const (
	BodyFormatBBS      BodyFormat = "" // the default, and all posts before
	BodyFormatMarkdown BodyFormat = "markdown"
)

// ParseBodyFormat reads a format of the protocol: "bbs" (or "" or "-")
// or "markdown".
func ParseBodyFormat(s string) (BodyFormat, error) {
	switch s {
	case "", "-", "bbs":
		return BodyFormatBBS, nil
	case "markdown":
		return BodyFormatMarkdown, nil
	}
	return "", fmt.Errorf("invalid body format: %q", s)
}

// Name is f as the protocol and the Lemmy API name it ("bbs" for BBS).
func (f BodyFormat) Name() string {
	if f == BodyFormatBBS {
		return "bbs"
	}
	return string(f)
}

// BBSPostHeader is the header lines of a BBS post (and the blank line
// after them), as bof_bbs_format_post_header() writes them; the time in
// the local time zone, as ctime().
func BBSPostHeader(author, community, title string, when int64) string {
	var b strings.Builder
	b.WriteString("作者: " + author + " ()")
	if community != "" {
		b.WriteString(" 看板: " + community)
	}
	b.WriteString("\n標題: " + title + "\n")
	b.WriteString("時間: " + time.Unix(when, 0).Format("Mon Jan _2 15:04:05 2006") + "\n\n")
	return b.String()
}

// StripBBSHeader is content without the header lines of a BBS post at
// its start (作者:/發信人: up to the first blank line), which Markdown
// bodies never keep: BBSContent makes them from the fields.
func StripBBSHeader(content string) string {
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

// HasBBSHeader reports whether content starts with the header lines of a
// BBS post.
func HasBBSHeader(content string) bool {
	return StripBBSHeader(content) != content
}

// bbsContent is content in format as the BBS shows it.
func bbsContent(format BodyFormat, content, author, community, title string, when int64) string {
	if format != BodyFormatMarkdown {
		return content
	}
	return BBSPostHeader(author, community, title, when) + mdansi.Render(content)
}

// BBSContent is the content of p as the BBS shows it: the content of BBS
// posts, a rendering of Markdown ones under the header of their fields.
func (p *Post) BBSContent() string {
	return bbsContent(p.BodyFormat, p.Content, p.CreatorName, p.Community, p.Title, p.CreatedAt)
}

// BBSContent is the content of r as the BBS shows it (see Post).
func (r *PostRevision) BBSContent() string {
	return bbsContent(r.BodyFormat, r.Content, r.CreatorName, r.Community, r.Title, r.CreatedAt)
}

// writeBodyFormat adds the header of the format to b, if not BBS.
func writeBodyFormat(b *strings.Builder, f BodyFormat) {
	if f != BodyFormatBBS {
		b.WriteString("BodyFormat: " + HeaderValue(string(f)) + "\n")
	}
}
