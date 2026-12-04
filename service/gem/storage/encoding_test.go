// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"strings"
	"testing"
	"unicode/utf8"
)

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
	var h Header
	h.SetTitle([]byte(strings.Repeat("中", 30))) // 90 bytes
	if got := h.Title(); len(got) != 63 || !utf8.Valid(got) {
		t.Errorf("title %d bytes, valid %v", len(got), utf8.Valid(got))
	}
}

func TestEncodingKept(t *testing.T) {
	dir := t.TempDir() + "/gem.pebble"
	open := func(enc string, ro bool) (*Store, error) {
		return Open(Options{Dir: dir, NoSync: true, NoReaper: true, CacheMB: 8, Encoding: enc, ReadOnly: ro})
	}
	s := must(open(EncodingUTF8, false))
	if s.Encoding() != EncodingUTF8 || string(s.Text([]byte("\xa4\xa4"))) != "中" {
		t.Fatalf("encoding %s", s.Encoding())
	}
	must0(s.CreateRoot("board:A"))
	s.Close()
	if _, err := open(EncodingBig5, false); err == nil || !strings.Contains(err.Error(), "the database is in utf8") {
		t.Fatalf("a utf8 database opened for big5: %v", err)
	}
	s = must(open("", true))
	if s.Encoding() != EncodingUTF8 {
		t.Fatalf("encoding %s", s.Encoding())
	}
	s.Close()

	// A database of before the encoding was kept is Big5.
	old := openTest(t, nil)
	must0(old.CreateRoot("board:A"))
	must0(old.db.Delete(keyEncoding, nil))
	old.opts.Encoding = EncodingUTF8
	if err := old.loadEncoding(); err == nil {
		t.Fatal("an old database taken as utf8")
	}
	old.opts.Encoding = EncodingBig5
	must0(old.loadEncoding())
	if v := must(getCopy(old.db, keyEncoding)); string(v) != EncodingBig5 {
		t.Fatalf("kept %q", v)
	}
}

func TestStripNUL(t *testing.T) {
	for _, tc := range []struct {
		in, want string
		changed  bool
	}{
		{"a\x00\x00b", "ab", true},
		{"\xa4\x00\xa4", "\xa4\xa4", true},
		{"\xff\x00\xfe", "\xff\x00\xfe", false}, // not text
		{"plain", "plain", false},
	} {
		out, ok := StripNUL([]byte(tc.in))
		if string(out) != tc.want || ok != tc.changed {
			t.Errorf("%q -> %q %v, want %q %v", tc.in, out, ok, tc.want, tc.changed)
		}
	}
}
