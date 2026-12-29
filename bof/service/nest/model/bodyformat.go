// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package model

// The format of the body of a post (bbs_body_format). BBS posts keep the
// text the BBS shows (see bbsheader.go for its header lines); Markdown posts keep only the Markdown source (Lemmy's post.body),
// and the BBS is shown a rendering of it (BBSContent). BBS-only: Lemmy
// bodies are always Markdown, BBS bodies never were.

import (
	"fmt"
	"strings"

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

// bbsContent is content in format as the BBS shows it, with header over it
// if it is made (Markdown, RenderHeaders).
func bbsContent(format BodyFormat, content string, h BBSHeader, header string) string {
	switch {
	case format == BodyFormatMarkdown:
		return header + mdansi.Render(content)
	case h.RenderHeaders:
		return header + content
	}
	return content
}

// Header is the header lines made for p (see BBSHeader).
func (p *Post) Header() string {
	return p.BBSHeader.Lines(p.CreatorName, p.Community, p.Title, p.CreatedAt)
}

// BBSContent is the content of p as the BBS shows it: a rendering of
// Markdown, and the header lines unless the content has its own.
func (p *Post) BBSContent() string {
	return bbsContent(p.BodyFormat, p.Content, p.BBSHeader, p.Header())
}

// BBSContent is the content of r as the BBS shows it (see Post).
func (r *PostRevision) BBSContent() string {
	return bbsContent(r.BodyFormat, r.Content, r.BBSHeader,
		r.BBSHeader.Lines(r.CreatorName, r.Community, r.Title, r.CreatedAt))
}

// writeBodyFormat adds the header of the format to b, if not BBS.
func writeBodyFormat(b *strings.Builder, f BodyFormat) {
	if f != BodyFormatBBS {
		b.WriteString("BodyFormat: " + HeaderValue(string(f)) + "\n")
	}
}
