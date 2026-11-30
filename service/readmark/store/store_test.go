package store

import (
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
