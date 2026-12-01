package store

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"

	"pttbbs/readmark/marks"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestSaveMergesAndLoads(t *testing.T) {
	s := open(t)
	now := uint32(time.Now().Unix())
	if err := s.Save("Tester", 10, []marks.Board{{BID: 1, Ranges: []marks.Range{{Lo: now - 100, Hi: now - 100}}}}); err != nil {
		t.Fatal(err)
	}
	// Another session, another board and more of the first.
	if err := s.Save("tester", 10, []marks.Board{
		{BID: 1, Ranges: []marks.Range{{Lo: now - 50, Hi: now - 50}}},
		{BID: 2, W: now - 10},
	}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load("TESTER", 10)
	if err != nil || len(got) != 2 {
		t.Fatalf("got %+v, %v", got, err)
	}
	for _, b := range got {
		if b.BID == 1 && (!b.Covered(now-100) || !b.Covered(now-50) || b.Covered(now-75)) {
			t.Fatalf("board 1: %+v", b)
		}
	}
}

func TestOtherAccountOfSameName(t *testing.T) {
	s := open(t)
	now := uint32(time.Now().Unix())
	s.Save("tester", 10, []marks.Board{{BID: 1, W: now}})
	if got, _ := s.Load("tester", 0); len(got) != 1 {
		t.Fatalf("published 0 should see them: %+v", got)
	}
	if got, _ := s.Load("tester", 11); len(got) != 0 {
		t.Fatalf("another account got %+v", got)
	}
	if got, _ := s.Load("tester", 11); len(got) != 0 {
		t.Fatalf("again: %+v", got)
	}
}

func TestExpiredAndDelete(t *testing.T) {
	s := open(t)
	now := uint32(time.Now().Unix())
	s.Save("tester", 0, []marks.Board{{BID: 1, W: now - Keep - 10}, {BID: 2, W: now}})
	got, _ := s.Load("tester", 0)
	if len(got) != 1 || got[0].BID != 2 {
		t.Fatalf("got %+v", got)
	}
	if err := s.Delete("tester"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Load("tester", 0); len(got) != 0 {
		t.Fatalf("after delete: %+v", got)
	}
	if _, err := s.Load("a/b", 0); err != ErrBadUser {
		t.Fatalf("bad userid: %v", err)
	}
}

func TestTrim(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := uint32(time.Now().Unix())
	// Boards of the most ranges each: about 1.2 KB, so 256 KB holds ~220.
	var bs []marks.Board
	for bid := uint32(1); bid <= 300; bid++ {
		b := marks.Board{BID: bid}
		for i := uint32(0); i < marks.MaxRanges; i++ {
			at := now - 100000 + bid*100 + i*1000
			b.Ranges = append(b.Ranges, marks.Range{Lo: at, Hi: at})
		}
		bs = append(bs, b)
	}
	if err := s.Save("tester", 1, bs); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load("tester", 1)
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, b := range got {
		total += b.Size()
		if int(b.BID) <= 300-len(got) {
			t.Fatalf("kept board %d, read before the others", b.BID)
		}
	}
	if total > MaxBytes || len(got) < 150 {
		t.Fatalf("kept %d boards, %d bytes", len(got), total)
	}
}

func TestUnread(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := uint32(time.Now().Unix())
	if err := s.Save("tester", 1, []marks.Board{{BID: 2, W: now - 100}}); err != nil {
		t.Fatal(err)
	}
	last := []uint32{now - 50, now - 100, now - 2*marks.Year}
	t0, n, bits, err := s.Unread("Tester", 1, last, now)
	if err != nil || t0 != now || n != 3 || bits[0] != 0b001 {
		t.Fatalf("got %d %d %b %v", t0, n, bits, err)
	}
	// Cached: the old t0 comes back.
	if t0, _, _, _ = s.Unread("tester", 1, last, now+10); t0 != now || s.UnreadHits.Load() != 1 {
		t.Fatalf("not cached: t0 %d hits %d", t0, s.UnreadHits.Load())
	}
	// A save drops it.
	if err := s.Save("tester", 1, []marks.Board{{BID: 1, W: now - 50}}); err != nil {
		t.Fatal(err)
	}
	if t0, _, bits, _ = s.Unread("tester", 1, last, now+20); t0 != now+20 || bits[0] != 0 {
		t.Fatalf("after save: %d %b", t0, bits)
	}
}

func TestBytes(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := uint32(time.Now().Unix())
	b := marks.Board{BID: 1, Ranges: []marks.Range{{Lo: now - 10, Hi: now - 10}}}
	s.Import("tester", 0, []marks.Board{b})
	s.Save("tester", 7, []marks.Board{{BID: 2, W: now}})
	v, closer, err := s.db.Get(personKey("tester"))
	if err != nil {
		t.Fatal(err)
	}
	defer closer.Close()
	size, _ := s.size("tester")
	if pub, n := binary.LittleEndian.Uint32(v), int(binary.LittleEndian.Uint32(v[4:])); pub != 7 || n != size {
		t.Fatalf("person %d %d, size %d", pub, n, size)
	}
}

func brc3(bid uint32, times ...uint32) []byte {
	le := binary.LittleEndian
	p := le.AppendUint32(nil, bid)
	p = le.AppendUint16(p, uint16(len(times)))
	for _, t := range times {
		p = le.AppendUint32(p, t)
		p = le.AppendUint32(p, t)
	}
	return p
}

func TestSyncBRC(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "brc.tester")
	merges := 0
	s, err := OpenWith(filepath.Join(dir, "db"), Options{
		BRCFile:    func(string) string { return file },
		OnBRCMerge: func(_ time.Duration, boards, bytes int) { merges++ },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := uint32(time.Now().Unix())
	os.WriteFile(file, brc3(5, now-100), 0644)
	os.Chtimes(file, time.Now(), time.Unix(int64(now-10), 0))
	last := []uint32{0, 0, 0, 0, now - 100}
	if _, _, bits, err := s.Unread("tester", 1, last, now); err != nil || bits[0] != 0 {
		t.Fatalf("merged: %b %v", bits, err)
	}
	// Read more on brc (a newer file), and through readmark.svc meanwhile.
	s.Save("tester", 1, []marks.Board{{BID: 5, Ranges: []marks.Range{{Lo: now - 50, Hi: now - 50}}}})
	os.WriteFile(file, brc3(5, now-100, now-30), 0644)
	os.Chtimes(file, time.Now(), time.Unix(int64(now-5), 0))
	got, err := s.Load("tester", 1)
	if err != nil || len(got) != 1 || !got[0].Covered(now-30) || !got[0].Covered(now-50) {
		t.Fatalf("got %+v %v", got, err)
	}
	if merges != 2 {
		t.Fatalf("merges = %d", merges)
	}
	// Merged once: a change made later is not undone by the file.
	s.ImportBRC3("tester", 1, brc3(6, now-20))
	if b, _ := s.LoadBoard("tester", 1, 6); b == nil || !b.Covered(now-20) {
		t.Fatalf("import: %+v", b)
	}
}

func TestSaveSkipsUnchanged(t *testing.T) {
	s := open(t)
	now := uint32(time.Now().Unix())
	var bs []marks.Board
	for bid := uint32(1); bid <= 50; bid++ {
		bs = append(bs, marks.Board{BID: bid, Ranges: []marks.Range{{Lo: now - 100, Hi: now - 10}}})
	}
	if err := s.Save("tester", 1, bs); err != nil {
		t.Fatal(err)
	}
	before := s.db.Metrics().WAL.BytesIn
	if err := s.Save("tester", 1, bs); err != nil {
		t.Fatal(err)
	}
	// Only the person row is written again.
	if d := s.db.Metrics().WAL.BytesIn - before; d > 100 {
		t.Fatalf("wrote %d bytes for no change", d)
	}
	got, err := s.Load("tester", 1)
	if err != nil || len(got) != 50 {
		t.Fatalf("got %d %v", len(got), err)
	}
}

// A save of many boards reads them by a scan; it merges as Gets do.
func TestSaveManyBoards(t *testing.T) {
	s := open(t)
	now := uint32(time.Now().Unix())
	var first, second []marks.Board
	for bid := uint32(1); bid <= 40; bid++ {
		first = append(first, marks.Board{BID: bid, Ranges: []marks.Range{{Lo: now - 100, Hi: now - 100}}})
		second = append(second, marks.Board{BID: bid + 20, Ranges: []marks.Range{{Lo: now - 50, Hi: now - 50}}})
	}
	if err := s.Save("tester", 1, first); err != nil {
		t.Fatal(err)
	}
	if err := s.Save("tester", 1, second); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load("tester", 1)
	if err != nil || len(got) != 60 {
		t.Fatalf("got %d %v", len(got), err)
	}
	for _, b := range got {
		if (b.BID <= 40) != b.Covered(now-100) || (b.BID > 20) != b.Covered(now-50) {
			t.Fatalf("board %d: %+v", b.BID, b)
		}
	}
}
