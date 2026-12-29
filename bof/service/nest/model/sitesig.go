// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package model

// The site signature of a post: the lines the BBS shows after the body and
// its last "--", where it was posted from, its web address and its last
// edit, as the BBS wrote them:
//
//	--
//	※ 發信站: 批踢踢實業坊(ptt.cc), 來自: 1.2.3.4 (臺灣)
//	※ 文章網址: https://www.ptt.cc/bbs/Test/M.1764312345.A.1B2.html
//	※ 編輯: alice (5.6.7.8 臺灣), 11/30/2026 22:53:26
//
// They are kept apart from the body (which holds what the author wrote), so
// that editing a post never shows or loses them: where it was posted from
// and its address as they are (BBSOrigin), made into lines when shown, and
// the line of its last edit in Post.BBSEditMark, replaced by each edit.
// Lines not of this form, e.g. of another site name, and those of posts
// written before stay as text in Post.BBSSiteSig, or in the body until
// SplitSiteSig and TakeEditMarks take them out (nest.ctl split-site-sig).
// PTT-specific: Lemmy and Reddit show none (Lemmy shows an edit by
// post.updated alone).

import (
	"strconv"
	"strings"
)

// isSiteSigLine reports whether l (without colors) is a line of the BBS.
func isSiteSigLine(l string) bool {
	return strings.HasPrefix(l, "※") || strings.HasPrefix(l, "◆")
}

// sigLineIs reports whether l (without colors) is a line of the BBS of
// the given kind (e.g. "發信站:"), however many spaces after its mark
// (PTT2 writes "※  發信站:").
func sigLineIs(l, kind string) bool {
	for _, mark := range []string{"※", "◆"} {
		if rest, ok := strings.CutPrefix(l, mark); ok {
			return strings.HasPrefix(strings.TrimLeft(rest, " "), kind)
		}
	}
	return false
}

// SplitSiteSig takes the site signature out of the end of content (a post
// as the BBS wrote it): what follows its last "--" line, if the first line
// there is the origin ("※ 發信站:" or "◆ From:") and all are lines of the
// BBS (e.g. not comments). body + "\n--\n" + sig is content again.
func SplitSiteSig(content string) (body, sig string, ok bool) {
	i := strings.LastIndex(content, "\n--\n")
	if i < 0 {
		return content, "", false
	}
	sig = content[i+4:]
	first := true
	for _, l := range strings.Split(sig, "\n") {
		l = strings.TrimSpace(StripANSI(l))
		if l == "" {
			continue
		}
		if first && !sigLineIs(l, "發信站:") && !sigLineIs(l, "From:") {
			return content, "", false
		}
		if !isSiteSigLine(l) {
			return content, "", false
		}
		first = false
	}
	if first {
		return content, "", false
	}
	return content[:i], sig, true
}

// TakeEditMarks takes the lines of edits out of sig: rest is sig without
// them, and last the last of them ("" if none).
func TakeEditMarks(sig string) (rest, last string) {
	var b strings.Builder
	for _, l := range strings.SplitAfter(sig, "\n") {
		if sigLineIs(strings.TrimSpace(StripANSI(l)), "編輯:") {
			last = strings.TrimRight(l, "\r\n")
			continue
		}
		b.WriteString(l)
	}
	return b.String(), last
}

// PostText is a post as shown: its body, its site signature after "--"
// (sig) and the line of its last edit (mark).
func PostText(body, sig, mark string) string {
	text := body
	if sig != "" {
		text += "\n--\n" + sig
	}
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if mark != "" {
		text += mark + "\n"
	}
	return text
}

// SiteOrigin is the site in the line of the origin: its name and, in
// parentheses, its host name (SetSite).
var SiteOrigin = "批踢踢實業坊(ptt.cc)"

// SetSite sets SiteOrigin, before any post is read.
func SetSite(name, host string) { SiteOrigin = name + "(" + host + ")" }

// BBSOrigin is what the site signature of a post tells.
type BBSOrigin struct {
	// BBSFrom: where it was posted from, an address and its place.
	BBSFrom string `json:"bbs_from,omitempty"`
	BBSURL  string `json:"bbs_url,omitempty"`
}

// lines is o as the BBS shows it, "" if it tells nothing.
func (o BBSOrigin) lines() string {
	var b strings.Builder
	if o.BBSFrom != "" {
		b.WriteString("※ 發信站: " + SiteOrigin + ", 來自: " + o.BBSFrom + "\n")
	}
	if o.BBSURL != "" {
		b.WriteString("※ 文章網址: " + o.BBSURL + "\n")
	}
	return b.String()
}

// parseOrigin reads the lines of a site signature, if they are just those
// that o gives.
func parseOrigin(sig string) (o BBSOrigin, ok bool) {
	for _, l := range strings.Split(sig, "\n") {
		if v, ok := strings.CutPrefix(l, "※ 發信站: "+SiteOrigin+", 來自: "); ok {
			o.BBSFrom = v
		} else if v, ok := strings.CutPrefix(l, "※ 文章網址: "); ok {
			o.BBSURL = v
		}
	}
	return o, sig != "" && o.lines() == sig && o == originFromRFC822(o.meta())
}

// TakeOrigin turns the text of the site signature of p into BBSOrigin, if
// it is shown the same. Reports whether it was.
func (p *Post) TakeOrigin() bool {
	o, ok := parseOrigin(p.BBSSiteSig)
	if ok && p.BBSOrigin == (BBSOrigin{}) {
		p.BBSOrigin, p.BBSSiteSig = o, ""
		return true
	}
	return false
}

// SiteSig is the site signature of p as shown, "" if none.
func (p *Post) SiteSig() string { return p.BBSOrigin.lines() + p.BBSSiteSig }

func (o BBSOrigin) writeRFC822(b *strings.Builder) {
	if o.BBSFrom != "" {
		b.WriteString("BBSFrom: " + strconv.Quote(o.BBSFrom) + "\n")
	}
	if o.BBSURL != "" {
		b.WriteString("BBSURL: " + strconv.Quote(o.BBSURL) + "\n")
	}
}

func (o BBSOrigin) meta() map[string]string {
	var b strings.Builder
	o.writeRFC822(&b)
	return DecodeRFC822PostMeta([]byte(b.String()))
}

func originFromRFC822(meta map[string]string) (o BBSOrigin) {
	o.BBSFrom, _ = strconv.Unquote(meta["BBSFrom"])
	o.BBSURL, _ = strconv.Unquote(meta["BBSURL"])
	return o
}

// Text is the post as shown, without its comments.
func (p *Post) Text() string {
	return PostText(p.BBSContent(), p.SiteSig(), p.BBSEditMark)
}

// Text is the revision as shown.
func (r *PostRevision) Text() string {
	return PostText(r.BBSContent(), r.BBSOrigin.lines()+r.BBSSiteSig, r.BBSEditMark)
}

// writeSiteSig adds the headers of a site signature to b: quoted, as it
// has several lines.
func writeSiteSig(b *strings.Builder, o BBSOrigin, sig, mark string) {
	o.writeRFC822(b)
	if sig != "" {
		b.WriteString("BBSSiteSig: " + strconv.Quote(sig) + "\n")
	}
	if mark != "" {
		b.WriteString("BBSEditMark: " + HeaderValue(mark) + "\n")
	}
}

// SiteSigFromRFC822 reads the headers of writeSiteSig.
func SiteSigFromRFC822(meta map[string]string) (o BBSOrigin, sig, mark string) {
	sig = meta["BBSSiteSig"]
	if s, err := strconv.Unquote(sig); err == nil {
		sig = s
	}
	return originFromRFC822(meta), sig, meta["BBSEditMark"]
}
