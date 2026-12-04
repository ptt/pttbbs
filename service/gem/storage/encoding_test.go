// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"

	"pttbbs/big5uao"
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
	if _, err := open(EncodingBig5, false); err == nil || !strings.Contains(err.Error(), "convert -to big5") {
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

func TestConvertEncoding(t *testing.T) {
	s := openTest(t, nil)
	must0(s.CreateRoot("board:A"))
	longTitle := bytes.Repeat([]byte("\xa4\xa4"), 32) // 64 bytes, 96 in UTF-8
	must2(s.AddDir("board:A", nil, -1, hdr("D1", "\xa5\xd8\xbf\xfd")))
	split := []byte("\xa4\x1b[31m\xa4 \xa4\xe5")
	must2(s.AddFile("board:A", p("D1"), -1, hdr("M.1.A", string(longTitle)), split))
	binary := []byte("\xff\xfe\x00bin")
	must2(s.AddFile("board:A", p("D1"), -1, hdr("M.2.A", "bin"), binary))
	must2(s.AddFile("board:A", nil, -1, hdr("M.3.A", "ascii"), []byte("plain")))
	must0(s.LockRoot("board:A", "SYSOP", "\xba\xfb\xc5\x40"))
	verifyOK(t, s)
	bk := t.TempDir() + "/bk"
	must0(s.Checkpoint(bk))
	src := must(OpenBackup(bk))
	defer src.Close()

	toUTF8 := &EncodingConverter{To: EncodingUTF8}
	dst := must(Open(Options{Dir: t.TempDir() + "/gem.pebble", NoSync: true, NoReaper: true, Encoding: EncodingUTF8}))
	defer dst.Close()
	if _, err := Convert(src, dst, must(toUTF8.Converter()), nil); err != nil {
		t.Fatal(err)
	}
	verifyOK(t, dst)
	if toUTF8.Cut != 1 {
		t.Errorf("%s", toUTF8)
	}
	if dst.Encoding() != EncodingUTF8 {
		t.Errorf("encoding %s", dst.Encoding())
	}
	e, _ := must2(dst.Stat("board:A", nil, -1, "D1"))
	if string(e.Header.Title()) != "目錄" {
		t.Errorf("title %q", e.Header.Title())
	}
	e, _ = must2(dst.Stat("board:A", p("D1"), -1, "M.1.A"))
	if got := e.Header.Title(); !utf8.Valid(got) || len(got) != 63 {
		t.Errorf("long title %q", got)
	}
	data, _ := must2(dst.ReadFile("board:A", p("D1"), -1, "M.1.A"))
	if string(data) != big5uao.DecodeSGR66(split) {
		t.Errorf("content %q", data)
	}
	if data, _ = must2(dst.ReadFile("board:A", p("D1"), -1, "M.2.A")); !bytes.Equal(data, binary) {
		t.Errorf("binary %q", data)
	}
	if l, ok := dst.RootLocked("board:A"); !ok || l.Reason != "維護" {
		t.Errorf("lock %+v", l)
	}

	// And back: the split character stays SGR 66.
	bk2 := t.TempDir() + "/bk"
	must0(dst.Checkpoint(bk2))
	src2 := must(OpenBackup(bk2))
	defer src2.Close()
	toBig5 := &EncodingConverter{To: EncodingBig5}
	back := openTest(t, nil)
	if _, err := Convert(src2, back, must(toBig5.Converter()), nil); err != nil {
		t.Fatal(err)
	}
	verifyOK(t, back)
	merged, _ := big5uao.MergeSGR66(split)
	if data, _ = must2(back.ReadFile("board:A", p("D1"), -1, "M.1.A")); !bytes.Equal(data, merged) {
		t.Errorf("back %q, want %q", data, merged)
	}
	if e, _ = must2(back.Stat("board:A", nil, -1, "D1")); string(e.Header.Title()) != "\xa5\xd8\xbf\xfd" {
		t.Errorf("title back %q", e.Header.Title())
	}
	if toBig5.Lossy != 0 {
		t.Errorf("%s", toBig5)
	}
}

func TestNULStripper(t *testing.T) {
	ns := &NULStripper{}
	c := ns.Wrap(MergeSGR66())
	for _, tc := range []struct {
		in, want string
		changed  bool
	}{
		{"a\x00\x00b", "ab", true},
		{"\xa4\x00\x1b[31m\xa4", "\x1b[66;31m\xa4\xa4", true}, // stripped, then merged
		{"\xff\x00\xfe", "\xff\x00\xfe", false},               // not text
		{"plain", "plain", false},
	} {
		out, ok := c.Content([]byte(tc.in))
		if string(out) != tc.want || ok != tc.changed {
			t.Errorf("%q -> %q %v, want %q %v", tc.in, out, ok, tc.want, tc.changed)
		}
	}
	if ns.Files != 2 || ns.Bytes != 3 {
		t.Errorf("%s", ns)
	}
	if out, ok := (&NULStripper{}).Wrap(Converter{}).Content([]byte("x\x00")); string(out) != "x" || !ok {
		t.Errorf("alone: %q %v", out, ok)
	}
}
