// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"encoding/binary"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/cockroachdb/pebble"

	"pttbbs/fhdr"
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

func TestMetaHeader(t *testing.T) {
	c := Codec{}
	// No time in its name: published is its modified time (past 2038).
	m := Meta{Name: "M.1.A", Owner: "alice", Title: "◇ 標題", Filemode: FileHide,
		Modified: 0xF0000000, Multi: 123, Upvote: 3, Downvote: -2, Comments: 7}
	m.Published, m.Date = m.Modified, fhdr.ListDate(m.Modified)
	h := m.Header(c)
	if got := ImportMeta(&h, c); got != m {
		t.Fatalf("roundtrip\n%+v\n%+v", got, m)
	}
	if string(h.Title()) != "\xa1\xba \xbc\xd0\xc3D" || h.Owner() != "alice" {
		t.Fatalf("header %q %q", h.Title(), h.Owner())
	}
	// A title fileheader_t cannot hold stays whole when another field
	// changes, and is taken when the title changes.
	long := Meta{Name: "D1", Title: strings.Repeat("長", 40) + "∮"}
	h = long.Header(c)
	h.SetFilemode(FileBM)
	n := long
	if n.SetFromHeader(&h, c) {
		t.Fatal("escaped")
	}
	if n.Title != long.Title || n.Filemode != FileBM {
		t.Fatalf("kept %q %x", n.Title, n.Filemode)
	}
	h.SetTitle([]byte("new"))
	h.SetFilename("")
	if n.SetFromHeader(&h, c) {
		t.Fatal("escaped")
	}
	if n.Title != "new" || n.Name != "D1" {
		t.Fatalf("taken %q %q", n.Title, n.Name)
	}
	// A client's UTF-8 to a Big5 site is kept as it was sent: escapes for
	// what is not Big5.
	h.SetTitle([]byte("新"))
	h.SetFilemode(0)
	if !n.SetFromHeader(&h, c) || !fhdr.Escaped(n.Title) || string(c.EncodeText(n.Title, 63)) != "新" {
		t.Fatalf("utf8 title: %q", n.Title)
	}
	if d := RenderDIR([]Entry{{Meta: m}, {Meta: long}}, c); len(d) != 2*HeaderSize ||
		string(fhdr.Field(d[HeaderSize:], 0, fhdr.FilenameLen)) != "D1" {
		t.Fatalf(".DIR %d bytes", len(d))
	}
}

// encodeListingV3 writes l as layout 3 did, the headers in the encodings
// of c.
func encodeListingV3(l *Listing, c Codec) []byte {
	b := []byte{3}
	b = appendTotals(b, l.Totals)
	b = binary.AppendUvarint(b, uint64(len(l.Entries)))
	for i := range l.Entries {
		e := &l.Entries[i]
		h := e.Meta.Header(c)
		b = append(b, byte(e.Kind))
		b = append(b, h[:]...)
		b = binary.AppendVarint(b, e.Mtime)
		b = appendKind(b, e)
	}
	return b
}

// downgrade makes the database of s one of layout 3 in enc, as gem.svc
// kept it before: the contents are given in enc already.
func downgrade(t *testing.T, s *Store, enc string) {
	t.Helper()
	it := must(s.db.NewIter(&pebble.IterOptions{LowerBound: []byte{pList}, UpperBound: []byte{pList + 1}}))
	b := s.db.NewBatch()
	for it.First(); it.Valid(); it.Next() {
		l := must(decodeListing(it.Value()))
		must0(b.Set(append([]byte(nil), it.Key()...), encodeListingV3(l, Codec{StorageUTF8: enc == "utf8", MBUTF8: enc == "utf8"}), nil))
	}
	must0(it.Close())
	must0(b.Set(keyVersion, binary.AppendUvarint(nil, oldSchemaVersion), nil))
	must0(b.Set(keyEncoding, []byte(enc), nil))
	must0(b.Commit(pebble.Sync))
}

func TestUpgrade(t *testing.T) {
	dir := t.TempDir() + "/gem.pebble"
	open := func(up bool) (*Store, error) {
		return Open(Options{Dir: dir, NoSync: true, NoReaper: true, CacheMB: 8, Upgrade: up})
	}
	s := must(open(false))
	must0(s.CreateRoot("board:Test"))
	must0(s.CreateRoot("board:Other"))
	big5 := []byte("\xa4\xa4\xa4\xe5\n")       // 中文
	bin := []byte{'a', 0xff, 0x80, 0x81, 0xa4} // not text: kept as escapes
	must2(s.AddDir("board:Test", nil, -1, hdr("D1", "目錄")))
	must2(s.AddFile("board:Test", p("D1"), -1, Meta{Name: "M.1.A", Title: "標題", Owner: "alice"}, big5))
	must2(s.AddFile("board:Test", p("D1"), -1, hdr("M.2.A", "bin"), bin))
	must2(s.Copy(Ref{"board:Test", nil, -1, "D1"}, "board:Other", nil, -1, nil))
	must0(s.LockRoot("board:Test", "SYSOP", "\xad\xd7\xb4_")) // Big5, as gem.ctl kept it
	downgrade(t, s, "big5")
	s.Close()

	if _, err := open(false); err == nil || !strings.Contains(err.Error(), "gem.ctl upgrade") {
		t.Fatalf("layout 3 opened: %v", err)
	}
	s = must(open(true))
	st := must(Upgrade(s, UpgradeOptions{}))
	if st.Listings == 0 || st.Contents.Changed != 2 || st.Escaped != 1 || st.Locks != 1 {
		t.Fatalf("stats %s", st)
	}
	check := func(s *Store) {
		t.Helper()
		e, _ := must2(s.Stat("board:Other", p("D1"), -1, "M.1.A"))
		if e.Meta.Title != "標題" || e.Meta.Owner != "alice" {
			t.Fatalf("entry %+v", e.Meta)
		}
		if data, _ := must2(s.ReadFile("board:Other", p("D1"), -1, "M.1.A")); string(data) != "中文\n" {
			t.Fatalf("content %q", data)
		}
		data, _ := must2(s.ReadFile("board:Test", p("D1"), -1, "M.2.A"))
		if !utf8.Valid(data) || string(Codec{}.EncodeContent(data)) != string(bin) {
			t.Fatalf("bytes %q", data)
		}
		if tot := must(s.RootTotals("board:Test")); tot.Bytes != uint64(len("中文\n")+len(data)) {
			t.Fatalf("totals %+v", tot)
		}
		if l, ok := s.RootLocked("board:Test"); !ok || l.Reason != "修復" {
			t.Fatalf("lock %+v", l)
		}
		verifyOK(t, s)
	}
	check(s)
	if _, err := Upgrade(s, UpgradeOptions{}); err == nil {
		t.Fatal("upgraded twice")
	}
	s.Close()
	s = must(open(false))
	check(s)

	// Stopped before its end: run again, nothing converted twice.
	must0(s.db.Set(keyUpgrading, []byte{1}, pebble.Sync))
	must0(s.db.Set(keyEncoding, []byte("big5"), pebble.Sync))
	s.Close()
	if _, err := open(false); err == nil || !strings.Contains(err.Error(), "did not finish") {
		t.Fatalf("half upgraded opened: %v", err)
	}
	s = must(open(true))
	if st := must(Upgrade(s, UpgradeOptions{})); st.Listings != 0 || st.Contents.Changed != 0 {
		t.Fatalf("again: %s", st)
	}
	check(s)
	s.Close()
}

// A database of a UTF-8 site: only the listings change.
func TestUpgradeUTF8(t *testing.T) {
	dir := t.TempDir() + "/gem.pebble"
	s := must(Open(Options{Dir: dir, NoSync: true, NoReaper: true, CacheMB: 8}))
	must0(s.CreateRoot("board:Test"))
	long := strings.Repeat("長", 30) // cut to 63 bytes by layout 3
	must2(s.AddFile("board:Test", nil, -1, Meta{Name: "M.1.A", Title: long}, []byte("中文")))
	downgrade(t, s, "utf8")
	s.Close()
	s = must(Open(Options{Dir: dir, NoSync: true, NoReaper: true, CacheMB: 8, Upgrade: true}))
	defer s.Close()
	if st := must(Upgrade(s, UpgradeOptions{})); st.Listings != 1 || st.Contents.Blobs != 0 {
		t.Fatalf("stats %s", st)
	}
	e, _ := must2(s.Stat("board:Test", nil, -1, "M.1.A"))
	if e.Meta.Title != strings.Repeat("長", 21) {
		t.Fatalf("title %q", e.Meta.Title)
	}
	if data, _ := must2(s.ReadFile("board:Test", nil, -1, "M.1.A")); string(data) != "中文" {
		t.Fatalf("content %q", data)
	}
	verifyOK(t, s)
}

// Published: the time in the name of a .DIR entry, else its modified
// time, else unknown (its date as it was is listed); new entries now.
func TestPublished(t *testing.T) {
	c := Codec{}
	var h Header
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
	s := must(Open(Options{Dir: t.TempDir() + "/gem.pebble", NoSync: true, CacheMB: 8}))
	defer s.Close()
	must0(s.CreateRoot("board:Test"))
	before := time.Now().Unix()
	e, _ := must2(s.AddFile("board:Test", nil, -1, Meta{Name: "M.1.A", Date: "01/01"}, []byte("x")))
	if e.Meta.Published < before || e.Meta.ListDate() != fhdr.ListDate(e.Meta.Published) {
		t.Errorf("added %+v", e.Meta)
	}
	// A change by a client keeps it.
	got := must(s.SetHeader(Ref{Root: "board:Test", Index: -1, Name: "M.1.A"},
		func(m *Meta) error { h := m.Header(c); h.SetTitle([]byte("new")); m.SetFromHeader(&h, c); return nil }))
	if got.Meta.Published != e.Meta.Published || got.Meta.Title != "new" {
		t.Errorf("changed %+v", got.Meta)
	}
}

// A run that stopped goes on where it was: the tops it finished are not
// read again, and the marks are gone once it is done.
func TestUpgradeResume(t *testing.T) {
	dir := t.TempDir() + "/gem.pebble"
	s := must(Open(Options{Dir: dir, NoSync: true, NoReaper: true, CacheMB: 8}))
	big5 := []byte("\xa4\xa4\xa4\xe5\n") // 中文
	for _, r := range []string{"board:A", "board:B"} {
		must0(s.CreateRoot(r))
		must2(s.AddFile(r, nil, -1, hdr("M.1.A", "t"), big5))
	}
	downgrade(t, s, "big5")
	s.Close()
	s = must(Open(Options{Dir: dir, NoSync: true, NoReaper: true, CacheMB: 8, Upgrade: true}))
	defer s.Close()
	// As if a run had stopped after board:B.
	must0(upgradeResume{s}.Finish("board:B", nil))
	st := must(Upgrade(s, UpgradeOptions{}))
	if st.Contents.Changed != 1 {
		t.Fatalf("stats %s", st)
	}
	if data, _ := must2(s.ReadFile("board:A", nil, -1, "M.1.A")); string(data) != "中文\n" {
		t.Fatalf("A %q", data)
	}
	if data, _ := must2(s.ReadFile("board:B", nil, -1, "M.1.A")); string(data) != string(big5) {
		t.Fatalf("B read again: %q", data)
	}
	if _, ok := (upgradeResume{s}).Finished("board:A"); ok {
		t.Fatal("marks left")
	}
}
