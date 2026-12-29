// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemontest

import (
	"bytes"
	"strings"
	"testing"

	"bof-site/fhdr"
	"bof-site/service/gem/legacy"
	"bof/lib/flags"
	"bof/service/gem/storage"
)

// The wire is UTF-8 as the store; renders are Big5 (the zero Codec).
func TestEncodingProtocol(t *testing.T) {
	c, _, st := startStore(t, storage.Limits{})
	m := meta("", "標題")
	m.Owner = "alice"
	body := []byte("中文\n")
	rec, _, err := c.Add("file", "Test", nil, -1, m, body)
	if err != nil {
		t.Fatal(err)
	}
	name := rec.Meta.Name
	if rec.Meta.Title != "標題" || rec.Meta.Owner != "alice" {
		t.Fatalf("record %+v", rec.Meta)
	}
	if data, err := c.Get("Test", nil, -1, name); err != nil || !bytes.Equal(data, body) {
		t.Fatalf("GET %q %v", data, err)
	}

	// A title longer than fileheader_t holds stays whole when mbbsd sets
	// another field (it sends the title as cut).
	long := strings.Repeat("長", 40)
	if _, err := st.SetHeader(storage.Ref{Root: "board:Test", Index: -1, Name: name},
		func(m *storage.Meta) error { m.Title = long; return nil }); err != nil {
		t.Fatal(err)
	}
	rec, _, _, err = c.Entry("Test", nil, -1, name)
	if err != nil || rec.Meta.Title != long {
		t.Fatalf("entry %q %v", rec.Meta.Title, err)
	}
	c0 := fhdr.Codec{}
	cut, _ := c0.EscapeText(c0.EncodeText(long, fhdr.TitleLen-1))
	m = rec.Meta
	m.Title, m.Filemode = cut, flags.BBSGemHidden
	if _, err := c.SetHeader("Test", nil, -1, name, m); err != nil {
		t.Fatal(err)
	}
	if e, _, _ := st.Stat("board:Test", nil, -1, name); e.Meta.Title != long || e.Meta.Filemode != flags.BBSGemHidden {
		t.Fatalf("kept %q %x", e.Meta.Title, e.Meta.Filemode)
	}

	// RENDER: the .DIR from the fields, in Big5.
	r, err := c.Call("BBS_RENDER_GEMS", "bbs_gem_area", "Test")
	dir, _ := r.Get("content")
	e, _, _ := st.Stat("board:Test", nil, -1, name)
	h := legacy.Header(&e.Meta, c0)
	if err != nil || !bytes.Equal(dir, h[:]) {
		t.Fatalf(".DIR %q %v\nwant %q", dir, err, h[:])
	}

	// Escapes (bytes that were not Big5) are kept; what is not UTF-8 is
	// refused, and nothing changes.
	esc, _, err := c.Add("file", "Test", nil, -1, meta("", "t\U000F00FF"), []byte("a\U000F00A4"))
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := c.Get("Test", nil, -1, esc.Meta.Name); string(data) != "a\U000F00A4" || esc.Meta.Title != "t\U000F00FF" {
		t.Fatalf("escapes %q %q", data, esc.Meta.Title)
	}
	if _, _, err := c.Add("file", "Test", nil, -1, meta("", "t"), []byte("\xa4\xa4")); code(err) != storage.ErrEncoding.Code {
		t.Fatalf("Big5 content: %v", err)
	}
	if _, _, err := c.Add("file", "Test", nil, -1, meta("", "\xbc\xd0"), []byte("x")); code(err) != storage.ErrEncoding.Code {
		t.Fatalf("Big5 title: %v", err)
	}
	if _, err := c.Call("BBS_SET_GEM_CONTENT", "bbs_gem_area", "Test", "bbs_gem_file", name, "content", "\xa4\xa4"); code(err) != storage.ErrEncoding.Code {
		t.Fatalf("Big5 put: %v", err)
	}
	if data, _ := c.Get("Test", nil, -1, name); !bytes.Equal(data, body) {
		t.Fatalf("changed: %q", data)
	}
}
