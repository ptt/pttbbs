// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/cockroachdb/pebble"

	"bof/lib/flags"
	"bof/lib/svctext"
	"bof/siteapi"
	"bof/siteapi/test"
)

// testRecords are records of 256 bytes: four texts of 60, then the numbers. Longer
// texts are cut.
type testRecords struct{}

func (testRecords) Size() int { return 256 }

func (testRecords) Meta(rec []byte, c siteapi.Codec) Meta {
	text := func(i int) string {
		s, _ := c.EscapeText(bytes.TrimRight(rec[i*60:i*60+60], "\x00"))
		return s
	}
	le := binary.LittleEndian
	return Meta{Name: text(0), Owner: text(1), Title: text(2), Date: text(3),
		Filemode: le.Uint16(rec[240:]), Modified: int64(le.Uint32(rec[244:]))}
}

func (testRecords) of(m *Meta, c siteapi.Codec) []byte {
	rec := make([]byte, 256)
	for i, s := range []string{m.Name, m.Owner, m.Title, m.ListDate()} {
		copy(rec[i*60:], c.EncodeText(s, 60))
	}
	binary.LittleEndian.PutUint16(rec[240:], m.Filemode)
	binary.LittleEndian.PutUint32(rec[244:], uint32(m.Modified))
	return rec
}

func TestSetFrom(t *testing.T) {
	c := sitetest.Big5{}
	// A title that a record cannot hold stays whole when another field
	// changes, and is taken when the title changes.
	long := Meta{Name: "D1", Title: strings.Repeat("長", 40) + "∮"}
	cut, _ := c.EscapeText(c.EncodeText(long.Title, 64))
	sent := Meta{Name: "D1", Title: cut, Date: long.ListDate(), Filemode: flags.BBSGemModeratorOnly}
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
}

// encodeListingV3 writes l as layout 3 did, the records in the encoding
// of c.
func encodeListingV3(l *Listing, c siteapi.Codec) []byte {
	b := []byte{3}
	b = appendTotals(b, l.Totals)
	b = binary.AppendUvarint(b, uint64(len(l.Entries)))
	for i := range l.Entries {
		e := &l.Entries[i]
		h := testRecords{}.of(&e.Meta, c)
		b = append(b, byte(e.Kind))
		b = append(b, h...)
		b = binary.AppendVarint(b, e.Mtime)
		b = appendKind(b, e)
	}
	return b
}

// downgrade makes the database of s one of layout 3 in enc, as gem.svc
// kept it before: the contents are given in enc already.
func downgrade(t *testing.T, s *Store, enc string) {
	t.Helper()
	c, _, err := oldCodec(enc)
	must0(err)
	it := must(s.db.NewIter(&pebble.IterOptions{LowerBound: []byte{pList}, UpperBound: []byte{pList + 1}}))
	b := s.db.NewBatch()
	for it.First(); it.Valid(); it.Next() {
		l := must(decodeListing(it.Value()))
		must0(b.Set(append([]byte(nil), it.Key()...), encodeListingV3(l, c), nil))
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
	st := must(Upgrade(s, UpgradeOptions{Records: testRecords{}}))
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
		if !utf8.Valid(data) || string(sitetest.Big5{}.EncodeContent(data)) != string(bin) {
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
	if _, err := Upgrade(s, UpgradeOptions{Records: testRecords{}}); err == nil {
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
	if st := must(Upgrade(s, UpgradeOptions{Records: testRecords{}})); st.Listings != 0 || st.Contents.Changed != 0 {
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
	long := strings.Repeat("長", 30) // cut to 60 bytes by testRecords
	must2(s.AddFile("board:Test", nil, -1, Meta{Name: "M.1.A", Title: long}, []byte("中文")))
	downgrade(t, s, "utf8")
	s.Close()
	s = must(Open(Options{Dir: dir, NoSync: true, NoReaper: true, CacheMB: 8, Upgrade: true}))
	defer s.Close()
	if st := must(Upgrade(s, UpgradeOptions{Records: testRecords{}})); st.Listings != 1 || st.Contents.Blobs != 0 {
		t.Fatalf("stats %s", st)
	}
	e, _ := must2(s.Stat("board:Test", nil, -1, "M.1.A"))
	if e.Meta.Title != strings.Repeat("長", 20) {
		t.Fatalf("title %q", e.Meta.Title)
	}
	if data, _ := must2(s.ReadFile("board:Test", nil, -1, "M.1.A")); string(data) != "中文" {
		t.Fatalf("content %q", data)
	}
	verifyOK(t, s)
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
	st := must(Upgrade(s, UpgradeOptions{Records: testRecords{}}))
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

// Published of a new entry is now, whatever its date.
func TestPublished(t *testing.T) {
	s := must(Open(Options{Dir: t.TempDir() + "/gem.pebble", NoSync: true, CacheMB: 8}))
	defer s.Close()
	must0(s.CreateRoot("board:Test"))
	before := time.Now().Unix()
	e, _ := must2(s.AddFile("board:Test", nil, -1, Meta{Name: "M.1.A", Date: "01/01"}, []byte("x")))
	if e.Meta.Published < before || e.Meta.ListDate() != svctext.ListDate(e.Meta.Published) {
		t.Errorf("added %+v", e.Meta)
	}
	// A change by a client keeps it.
	got := must(s.SetHeader(Ref{Root: "board:Test", Index: -1, Name: "M.1.A"},
		func(m *Meta) error { sent := Meta{Title: "new"}; m.SetFrom(&sent, sitetest.Big5{}); return nil }))
	if got.Meta.Published != e.Meta.Published || got.Meta.Title != "new" {
		t.Errorf("changed %+v", got.Meta)
	}
}
