package store

import "testing"

func TestBlocks(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	a, err := s.CreateVerified("alice", 1000, "")
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateVerified("bob", 1000, "")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.SetBlock(a.ID, b.ID, true); err != nil {
		t.Fatalf("SetBlock(true): %v", err)
	}
	// Duplicate block is idempotent.
	if _, err := s.SetBlock(a.ID, b.ID, true); err != nil {
		t.Fatalf("SetBlock(true) dup: %v", err)
	}
	list, err := s.Blocks(a.ID)
	if err != nil || len(list) != 1 || list[0].ID != b.ID || list[0].Name != "bob" {
		t.Fatalf("Blocks = %+v %v", list, err)
	}
	if _, err := s.SetBlock(a.ID, b.ID, false); err != nil {
		t.Fatalf("SetBlock(false): %v", err)
	}
	list, err = s.Blocks(a.ID)
	if err != nil || len(list) != 0 {
		t.Fatalf("Blocks after unblock = %+v %v", list, err)
	}

	// Blocks ('B') and Moderation counters ('b') must not collide.
	if _, err := s.SetBlock(a.ID, b.ID, true); err != nil {
		t.Fatalf("SetBlock: %v", err)
	}
	if _, err := s.Adjust(a.ID, &Adjustment{Badpost: 1}, nil); err != nil {
		t.Fatalf("Adjust: %v", err)
	}
	if list, err = s.Blocks(a.ID); err != nil || len(list) != 1 || list[0].ID != b.ID {
		t.Fatalf("Blocks after Adjust = %+v %v", list, err)
	}
	if c, err := s.Counters(a.ID, nil); err != nil || c.Badpost != 1 {
		t.Fatalf("Counters after SetBlock = %+v %v", c, err)
	}
}
