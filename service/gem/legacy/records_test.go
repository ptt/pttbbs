// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package legacy

import (
	"strings"
	"testing"

	"bof-site/fhdr"
	"bof/lib/flags"
	"bof/service/gem/storage"
)

func TestMetaHeader(t *testing.T) {
	c := fhdr.Codec{}
	// No time in its name: published is its modified time (past 2038).
	m := storage.Meta{Name: "M.1.A", Owner: "alice", Title: "◇ 標題", Filemode: flags.BBSGemHidden,
		Modified: 0xF0000000, Multi: 123, Upvote: 3, Downvote: -2, Comments: 7}
	m.Published, m.Date = m.Modified, fhdr.ListDate(m.Modified)
	h := Header(&m, c)
	if got := ImportMeta(&h, c); got != m {
		t.Fatalf("roundtrip\n%+v\n%+v", got, m)
	}
	if string(h.Title()) != "\xa1\xba \xbc\xd0\xc3D" || h.Owner() != "alice" {
		t.Fatalf("header %q %q", h.Title(), h.Owner())
	}
	// A title fileheader_t cannot hold stays whole when another field
	// changes, and is taken when the title changes.
	long := storage.Meta{Name: "D1", Title: strings.Repeat("長", 40) + "∮"}
	// What a client shows of it: the title cut to fileheader_t.
	sent := ImportMeta(func() *fhdr.Header { h := Header(&long, c); return &h }(), c)
	sent.Filemode = flags.BBSGemModeratorOnly
	n := long
	n.SetFrom(&sent, c)
	if n.Title != long.Title || n.Filemode != flags.BBSGemModeratorOnly {
		t.Fatalf("kept %q %x", n.Title, n.Filemode)
	}
	sent.Title, sent.Name = "new", ""
	n.SetFrom(&sent, c)
	if n.Title != "new" || n.Name != "D1" {
		t.Fatalf("taken %q %q", n.Title, n.Name)
	}
	if d := RenderDIR([]storage.Entry{{Meta: m}, {Meta: long}}, c); len(d) != 2*fhdr.Size ||
		string(fhdr.Field(d[fhdr.Size:], 0, fhdr.FilenameLen)) != "D1" {
		t.Fatalf(".DIR %d bytes", len(d))
	}
}

// Published: the time in the name of a .DIR entry, else its modified
// time, else unknown (its date as it was is listed).
func TestImportPublished(t *testing.T) {
	c := fhdr.Codec{}
	var h fhdr.Header
	h.SetFilename("M.1700000000.A.123")
	h.SetDate("\xa1\xb9") // a mark, not listed any more
	h.SetModified(1800000000)
	if m := ImportMeta(&h, c); m.Published != 1700000000 || m.ListDate() != fhdr.ListDate(1700000000) {
		t.Errorf("stamped %+v", m)
	}
	h.SetFilename("D1A2")
	if m := ImportMeta(&h, c); m.Published != 1800000000 {
		t.Errorf("modified %+v", m)
	}
	h.SetModified(0)
	h.SetDate("11/30")
	if m := ImportMeta(&h, c); m.Published != 0 || m.ListDate() != "11/30" {
		t.Errorf("unknown %+v", m)
	}
}
