// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package svctext

import (
	"testing"

	"bof/siteapi"
)

var (
	_ siteapi.Codec      = UTF8{}
	_ siteapi.LegacyText = UTF8{}
)

func TestEscape(t *testing.T) {
	for in, want := range map[string]string{"": "", "abc": "abc", "\u4e2d": "\u4e2d", "a\xffb": "a?b", "\xe4\xb8": "??"} {
		s := EscapeUTF8([]byte(in))
		if Visible(s) != want || Escaped(s) != (s != in) {
			t.Errorf("%q: %q", in, s)
		}
		if b := (UTF8{}).EncodeContent([]byte(s)); string(b) != in {
			t.Errorf("%q back as %q", in, b)
		}
	}
	if c, ok := Unescape(Escape(0x80)); c != 0x80 || !ok {
		t.Errorf("%x %v", c, ok)
	}
	if _, ok := Unescape('a'); ok {
		t.Error("'a' is an escape")
	}
	if b := (UTF8{}).EncodeText("\u4e2d\u6587", 5); string(b) != "\u4e2d" {
		t.Errorf("cut %q", b)
	}
}

// A program whose main does not tell the encoding must not read old text.
func TestLegacyUnset(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("read by no encoding")
		}
	}()
	siteapi.Legacy.ImportText([]byte("abc"))
}
