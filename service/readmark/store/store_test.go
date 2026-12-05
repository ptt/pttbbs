// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cockroachdb/pebble"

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

func TestRename(t *testing.T) {
	s := open(t)
	now := uint32(time.Now().Unix())
	s.Save("Old", 7, []marks.Board{{BID: 1, W: now}, {BID: 2, W: now - 5}})
	s.Save("new", 9, []marks.Board{{BID: 3, W: now}}) // dropped by the rename
	if got, _ := s.Load("old", 7); len(got) != 2 {
		t.Fatalf("before: %+v", got)
	}
	if err := s.Rename("OLD", "New"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Load("old", 7); len(got) != 0 {
		t.Fatalf("old after rename: %+v", got)
	}
	got, _ := s.Load("new", 7)
	if len(got) != 2 || got[0].BID+got[1].BID != 3 {
		t.Fatalf("new after rename: %+v", got)
	}
	if err := s.Rename("new", "NEW"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Load("new", 7); len(got) != 2 {
		t.Fatalf("rename to itself: %+v", got)
	}
	if err := s.Rename("new", "a/b"); err != ErrBadUser {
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

// A person seen is kept: a save updates the boards kept, LoadBoard is
// answered from them, another account of the name drops them.
func TestPersonCache(t *testing.T) {
	s := open(t)
	now := uint32(time.Now().Unix())
	s.now = func() time.Time { return time.Unix(int64(now), 0) }
	if err := s.Save("tester", 1, []marks.Board{{BID: 1, W: now - 100}}); err != nil {
		t.Fatal(err)
	}
	last := []uint32{now - 50, now - 60}
	if _, _, bits, _ := s.Unread("tester", 1, last, now); bits[0] != 0b11 {
		t.Fatalf("bits %b", bits)
	}
	if err := s.Save("tester", 1, []marks.Board{{BID: 2, W: now - 60}}); err != nil {
		t.Fatal(err)
	}
	hits := s.UnreadHits.Load()
	if _, _, bits, _ := s.Unread("tester", 1, last, now+1); bits[0] != 0b01 || s.UnreadHits.Load() != hits+1 {
		t.Fatalf("after save: %b, hits %d", bits, s.UnreadHits.Load()-hits)
	}
	if b, err := s.LoadBoard("tester", 1, 2); err != nil || b == nil || b.W != now-60 || s.BoardHits.Load() != 1 {
		t.Fatalf("LoadBoard %+v %v hits %d", b, err, s.BoardHits.Load())
	}
	if b, _ := s.LoadBoard("tester", 1, 3); b != nil {
		t.Fatalf("board 3: %+v", b)
	}
	// Another account of the same name.
	if b, _ := s.LoadBoard("tester", 2, 2); b != nil {
		t.Fatalf("other account: %+v", b)
	}
	if n, _ := s.CacheStats(); n != 0 {
		t.Fatalf("kept %d", n)
	}
}

func TestSyncLoop(t *testing.T) {
	s, err := OpenWith(t.TempDir(), Options{SyncEvery: 10 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Save("tester", 1, []marks.Board{{BID: 1, W: uint32(time.Now().Unix())}}); err != nil {
		t.Fatal(err)
	}
	if !s.dirty.Load() {
		t.Fatal("not dirty after save")
	}
	for i := 0; i < 100 && s.dirty.Load(); i++ {
		time.Sleep(5 * time.Millisecond)
	}
	if s.dirty.Load() {
		t.Fatal("not synced")
	}
}

func TestPersonCacheConcurrent(t *testing.T) {
	s, err := OpenWith(t.TempDir(), Options{CacheUsers: 3})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := uint32(time.Now().Unix())
	last := make([]uint32, 50)
	for i := range last {
		last[i] = now - uint32(i)
	}
	ids := []string{"alpha", "bravo", "charlie", "delta", "echo"}
	done := make(chan bool)
	for g := 0; g < 8; g++ {
		go func(g int) {
			for i := 0; i < 200; i++ {
				id := ids[(g+i)%len(ids)]
				bid := uint32(i%50 + 1)
				switch i % 3 {
				case 0:
					s.Save(id, 1, []marks.Board{{BID: bid, W: now - uint32(i)}})
				case 1:
					s.Unread(id, 1, last, now+uint32(i))
				default:
					s.LoadBoard(id, 1, bid)
				}
			}
			done <- true
		}(g)
	}
	for g := 0; g < 8; g++ {
		<-done
	}
	// What is kept agrees with the database.
	for _, id := range ids {
		_, _, bits, _ := s.Unread(id, 1, last, now+1000)
		s.persons.drop(id)
		_, _, fresh, _ := s.Unread(id, 1, last, now+1000)
		if !bytes.Equal(bits, fresh) {
			t.Fatalf("%s: kept %x, database %x", id, bits, fresh)
		}
	}
}

// The WAL elsewhere: moved there from the database, flushed on Close, and
// a lost one (tmpfs after a reboot) loses only what was not flushed.
func TestWALDir(t *testing.T) {
	dir := t.TempDir()
	db, wal, wal2 := filepath.Join(dir, "db"), filepath.Join(dir, "wal"), filepath.Join(dir, "wal2")
	now := uint32(time.Now().Unix())
	save := func(s *Store, bid uint32) {
		t.Helper()
		if err := s.Save("tester", 1, []marks.Board{{BID: bid, W: now}}); err != nil {
			t.Fatal(err)
		}
	}
	has := func(s *Store, bid uint32) bool {
		b, err := s.LoadBoard("tester", 1, bid)
		return err == nil && b != nil
	}
	// WAL with the database, not flushed (a crash): moved to wal on open.
	s, err := OpenWith(db, Options{})
	if err != nil {
		t.Fatal(err)
	}
	save(s, 1)
	s.db.LogData(nil, pebble.Sync)
	s.Close()
	s, err = OpenWith(db, Options{WALDir: wal, FlushEvery: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if !has(s, 1) {
		t.Fatal("board 1 lost moving the WAL")
	}
	save(s, 2)
	s.Close() // flushes
	// The WAL dir changed: nothing needed from the old one.
	os.RemoveAll(wal)
	s, err = OpenWith(db, Options{WALDir: wal2, FlushEvery: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if !has(s, 1) || !has(s, 2) {
		t.Fatal("lost flushed boards")
	}
	save(s, 3)
	// A crash with the WAL lost: closed with no flush, WAL gone.
	close(s.stop)
	<-s.stopped
	s.db.Close()
	s.fs.Close()
	os.RemoveAll(wal2)
	s, err = OpenWith(db, Options{WALDir: wal2, FlushEvery: time.Hour})
	if err != nil {
		t.Fatalf("open with the WAL lost: %v", err)
	}
	defer s.Close()
	if !has(s, 1) || !has(s, 2) {
		t.Fatal("lost flushed boards")
	}
}

func TestBackup(t *testing.T) {
	dir := t.TempDir()
	db, wal := filepath.Join(dir, "db"), filepath.Join(dir, "wal")
	s, err := OpenWith(db, Options{WALDir: wal, FlushEvery: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	now := uint32(time.Now().Unix())
	if err := s.Save("tester", 1, []marks.Board{{BID: 1, W: now}, {BID: 2, W: now}}); err != nil {
		t.Fatal(err)
	}
	// Not flushed: the checkpoint copies the WAL from its own dir.
	cp := filepath.Join(s.BackupDir(), "daily-1")
	if err := s.Checkpoint(cp); err != nil {
		t.Fatal(err)
	}
	s.Close()
	rep, err := VerifyBackup(cp)
	if err != nil || !rep.OK() || rep.Persons != 1 || rep.Boards != 2 {
		t.Fatalf("VerifyBackup: %+v, %v", rep, err)
	}
	bk, err := OpenBackup(cp)
	if err != nil {
		t.Fatal(err)
	}
	if ps, err := bk.Persons(); err != nil || len(ps) != 1 || ps[0] != (BackupPerson{"tester", 1, 2}) {
		t.Errorf("Persons: %+v, %v", ps, err)
	}
	if p, bs, err := bk.Marks("Tester"); err != nil || p.Published != 1 || len(bs) != 2 || bs[1].BID != 2 {
		t.Errorf("Marks: %+v %+v, %v", p, bs, err)
	}
	if _, bs, err := bk.Marks("nobody"); err != nil || len(bs) != 0 {
		t.Errorf("Marks(nobody): %+v, %v", bs, err)
	}
	bk.Close()
	// The backup inside the database does not bother it.
	if s, err = OpenWith(db, Options{WALDir: wal}); err != nil {
		t.Fatalf("reopen: %v", err)
	}
	s.Close()
	// Put back.
	if s, err = Open(cp); err != nil {
		t.Fatal(err)
	}
	if b, err := s.LoadBoard("tester", 1, 2); err != nil || b == nil {
		t.Fatalf("restored board 2: %v, %v", b, err)
	}
	s.db.Set([]byte("mbad"), []byte{1}, pebble.Sync)
	s.Close()
	if rep, err := VerifyBackup(cp); err != nil || rep.OK() {
		t.Fatalf("VerifyBackup of a bad row: %+v, %v", rep, err)
	}
	if _, err := VerifyBackup(dir); err == nil {
		t.Fatal("VerifyBackup of no database: no error")
	}
}
