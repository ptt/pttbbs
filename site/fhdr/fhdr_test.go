// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package fhdr

import (
	"strings"
	"testing"
	"unicode/utf8"

	"bof/lib/svctext"
)

func TestHeader(t *testing.T) {
	var h Header
	h.SetFilename("M.1.A")
	h.SetOwner("alice")
	h.SetTitle([]byte(strings.Repeat("中", 30))) // 90 bytes: cut at a character
	h.SetDate("12/16")
	h.SetModified(0xF0000000) // past 2038
	h.SetUpvote(3)
	h.SetDownvote(-2)
	h.SetMulti(7)
	h.SetFilemode(0x0020)
	h.SetComments(9)
	if h.Filename() != "M.1.A" || h.Owner() != "alice" || len(h.Title()) != 63 || !utf8.Valid(h.Title()) ||
		h.Date() != "12/16" || h.Modified() != 0xF0000000 || h.Upvote() != 3 || h.Downvote() != -2 ||
		h.Multi() != 7 || h.Filemode() != 0x0020 || h.Comments() != 9 {
		t.Fatalf("%q", h[:])
	}
	if got := string(FitText([]byte("ab\xa4\xa4"), 3)); got != "ab" {
		t.Fatalf("big5 cut %q", got)
	}
}

func TestCodec(t *testing.T) {
	big5, utf := Codec{}, Codec{StorageUTF8: true, MBUTF8: true}
	if b, esc := big5.EscapeContent([]byte("\xa4\xa4\xa4\xe5\n")); esc || string(b) != "中文\n" {
		t.Fatalf("%q %v", b, esc)
	}
	if b, esc := big5.EscapeContent([]byte("\xa4\x1b[31m\xa4")); esc || !strings.Contains(string(b), "66") {
		t.Fatalf("split %q %v", b, esc)
	}
	// UTF-8 sent to a Big5 site, a lone lead byte: not text; imported.
	for _, in := range []string{"中文", "ab\xa4", "\x80\x41"} {
		if _, esc := big5.EscapeContent([]byte(in)); !esc {
			t.Errorf("%q taken as text", in)
		}
		if b := big5.ImportContent([]byte(in)); !utf8.Valid(b) {
			t.Errorf("%q imported as %q", in, b)
		}
	}
	if b := big5.ImportContent([]byte("中文")); string(b) != "中文" {
		t.Errorf("utf8 kept: %q", b)
	}
	// Bytes that are not text: escaped, shown as '?', given back as they were.
	for in, shown := range map[string]string{"ab\xa4": "ab?", "a\xff\x80\xa4\xa4": "a??中", "\xa4\x1b[31m": "?\x1b[31m"} {
		b := big5.ImportContent([]byte(in))
		if !utf8.Valid(b) || !svctext.Escaped(string(b)) || svctext.Visible(string(b)) != shown {
			t.Errorf("%q imported as %q", in, b)
		}
		if out := big5.EncodeContent(b); string(out) != in {
			t.Errorf("%q back as %q", in, out)
		}
	}
	if b := utf.ImportContent([]byte("中\xff")); svctext.Visible(string(b)) != "中?" || string(utf.EncodeContent(b)) != "中\xff" {
		t.Errorf("utf8 site: %q", b)
	}
	if s := svctext.EscapeUTF8([]byte("a\xffb")); svctext.Visible(s) != "a?b" || string(utf.EncodeContent([]byte(s))) != "a\xffb" {
		t.Errorf("escape utf8: %q", s)
	}
	if h := big5.EncodeText(big5.ImportText([]byte("\x80A\xbc\xd0")), 63); string(h) != "\x80A\xbc\xd0" {
		t.Errorf("title back as %q", h)
	}
	if _, esc := utf.EscapeContent([]byte("\xa4\xa4")); !esc {
		t.Error("big5 to a utf8 site")
	}
	if b := big5.EncodeContent([]byte("中文 abc")); string(b) != "\xa4\xa4\xa4\xe5 abc" {
		t.Errorf("out %q", b)
	}
	if s := big5.ImportText([]byte("ab\xbc\xd0\xc3")); s != "ab標" {
		t.Errorf("cut title %q", s)
	}
	if s, esc := big5.EscapeText([]byte("\xbc\xd0\xc3D")); esc || s != "標題" {
		t.Errorf("text %q %v", s, esc)
	}
	if b := big5.EncodeText("中文字", 5); string(b) != "\xa4\xa4\xa4\xe5" {
		t.Errorf("cut %q", b)
	}
	if b := utf.EncodeText("中文字", 7); string(b) != "中文" {
		t.Errorf("cut %q", b)
	}
}

func TestEscape(t *testing.T) {
	big5 := Codec{}
	// UTF-8 in a Big5 file is not guessed: it renders back as it was.
	in := []byte("\u4e2d\u6587\n")
	b, esc := big5.EscapeContent(in)
	if !esc || !utf8.Valid(b) || string(big5.EncodeContent(b)) != string(in) {
		t.Errorf("UTF-8 in Big5: %q %v", b, esc)
	}
	if b, esc := big5.EscapeContent([]byte("\xa4\xa4\x1b[1m")); esc || string(b) != "\u4e2d\x1b[1m" {
		t.Errorf("Big5: %q %v", b, esc)
	}
	// A title cut in a character keeps the half as it was.
	if s, esc := big5.EscapeText([]byte("ab\xa4")); !esc || string(big5.EncodeText(s, 63)) != "ab\xa4" {
		t.Errorf("cut title: %q %v", s, esc)
	}
	if s, esc := big5.EscapeText([]byte("a\xffb")); !esc || string(big5.EncodeText(s, 63)) != "a\xffb" {
		t.Errorf("bad title: %q %v", s, esc)
	}
}

func TestFitText(t *testing.T) {
	for _, c := range []struct {
		in   string
		n    int
		want string
	}{
		{"abc", 5, "abc"},
		{"ab\xa4\xa4", 3, "ab"}, // Big5
		{"\xa4\xa4\xa4\xa4", 3, "\xa4\xa4"},
		{"a中文", 5, "a中"}, // UTF-8
		{"中文", 2, ""},
	} {
		if got := string(FitText([]byte(c.in), c.n)); got != c.want {
			t.Errorf("FitText(%q, %d) = %q, want %q", c.in, c.n, got, c.want)
		}
	}
}
