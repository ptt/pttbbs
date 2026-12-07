// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), DirName, FileName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func create(t *testing.T, s *Store, community int32, max int, opts ...string) *Poll {
	t.Helper()
	id, err := s.Create(&Poll{CommunityID: community, CreatorID: 7, Title: "t\tx",
		Body: "line1\nline2\n", MaxChoices: max, Published: 100, CloseAt: 1000}, opts)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Get(id, 0)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCreateValidates(t *testing.T) {
	s := open(t)
	for _, p := range []Poll{
		{CommunityID: 1, Title: "", MaxChoices: 1, Published: 1, CloseAt: 2},
		{CommunityID: 1, Title: "t", MaxChoices: 2, Published: 1, CloseAt: 2},
		{CommunityID: 1, Title: "t", MaxChoices: 1, Published: 2, CloseAt: 2},
		{CommunityID: 0, Title: "t", MaxChoices: 1, Published: 1, CloseAt: 2},
	} {
		if _, err := s.Create(&p, []string{"a"}); !errors.Is(err, ErrInvalid) {
			t.Errorf("Create(%+v) = %v, want ErrInvalid", p, err)
		}
	}
	if _, err := s.Create(&Poll{CommunityID: 1, Title: "t", MaxChoices: 1, Published: 1, CloseAt: 2},
		[]string{"a", " "}); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty option: %v", err)
	}
}

func TestVoteOnce(t *testing.T) {
	s := open(t)
	p := create(t, s, 3, 2, "a", "b", "c")
	if p.Title != "t x" || len(p.Options) != 3 || p.Options[1].Text != "b" {
		t.Fatalf("poll %+v", p)
	}
	a, b, c := p.Options[0].ID, p.Options[1].ID, p.Options[2].ID
	if err := s.Vote(p.ID, 11, []int64{a, b, c}, "", "", 200); !errors.Is(err, ErrBadChoice) {
		t.Errorf("too many: %v", err)
	}
	if err := s.Vote(p.ID, 11, []int64{a, a}, "", "", 200); !errors.Is(err, ErrBadChoice) {
		t.Errorf("twice the same: %v", err)
	}
	if err := s.Vote(p.ID, 11, []int64{a, b}, "1.2.3.4", "hi", 200); err != nil {
		t.Fatal(err)
	}
	if err := s.Vote(p.ID, 11, []int64{c}, "", "", 201); !errors.Is(err, ErrAlreadyVoted) {
		t.Errorf("again: %v", err)
	}
	if err := s.Vote(p.ID, 12, []int64{b}, "", "", 1000); !errors.Is(err, ErrClosed) {
		t.Errorf("at close_at: %v", err)
	}
	r, err := s.Results(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := [3]int{r.Poll.Options[0].Votes, r.Poll.Options[1].Votes, r.Poll.Options[2].Votes}; got != [3]int{1, 1, 0} {
		t.Errorf("votes %v", got)
	}
	if len(r.Voters) != 1 || r.Voters[0].PersonID != 11 || r.Voters[0].Comment != "hi" ||
		len(r.Voters[0].Choices) != 2 {
		t.Errorf("voters %+v", r.Voters)
	}
}

func TestVoteConcurrent(t *testing.T) {
	s := open(t)
	p := create(t, s, 3, 1, "a", "b")
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if s.Vote(p.ID, 5, []int64{p.Options[0].ID}, "", "", 200) == nil {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if ok != 1 {
		t.Errorf("%d ballots counted, want 1", ok)
	}
}

func TestOpenPollsAndUnvoted(t *testing.T) {
	s := open(t)
	p1 := create(t, s, 3, 1, "a")
	p2 := create(t, s, 3, 1, "a")
	create(t, s, 4, 1, "a")
	if ok, _ := s.HasUnvoted(3, 9, 200); !ok {
		t.Error("HasUnvoted before voting")
	}
	if err := s.Vote(p1.ID, 9, []int64{p1.Options[0].ID}, "", "", 200); err != nil {
		t.Fatal(err)
	}
	if err := s.Skip(p2.ID, 9); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.HasUnvoted(3, 9, 200); ok {
		t.Error("HasUnvoted after voting and skipping")
	}
	if ok, _ := s.HasUnvoted(3, 10, 1000); ok {
		t.Error("HasUnvoted after close_at")
	}
	polls, err := s.OpenPolls(3, 9, 200)
	if err != nil {
		t.Fatal(err)
	}
	if len(polls) != 2 || !polls[0].Voted || polls[0].Skipped || polls[1].Voted || !polls[1].Skipped {
		t.Errorf("polls %+v %+v", polls[0], polls[1])
	}
	// A skipped poll can still be voted in.
	if err := s.Vote(p2.ID, 9, []int64{p2.Options[0].ID}, "", "", 200); err != nil {
		t.Error(err)
	}
}

func TestCloseAndReports(t *testing.T) {
	s := open(t)
	p1 := create(t, s, 3, 1, "a")
	p2 := create(t, s, 3, 1, "a")
	p3 := create(t, s, 3, 1, "a")
	if err := s.RemovePoll(p2.ID, 300); err != nil {
		t.Fatal(err)
	}
	if err := s.ClosePoll(p2.ID, 301); !errors.Is(err, ErrClosed) {
		t.Errorf("close removed: %v", err)
	}
	if err := s.ClosePoll(99, 301); !errors.Is(err, ErrNotFound) {
		t.Errorf("close missing: %v", err)
	}
	if err := s.ClosePoll(p3.ID, 400); err != nil {
		t.Fatal(err)
	}
	ids, err := s.CloseDue(1000)
	if err != nil || len(ids) != 1 || ids[0] != p1.ID {
		t.Fatalf("CloseDue = %v, %v", ids, err)
	}
	due, err := s.DueReports()
	if err != nil || len(due) != 2 || due[0] != p1.ID || due[1] != p3.ID {
		t.Fatalf("DueReports = %v, %v", due, err)
	}
	if err := s.AckReport(p1.ID, 42); err != nil {
		t.Fatal(err)
	}
	if due, _ = s.DueReports(); len(due) != 1 || due[0] != p3.ID {
		t.Errorf("after ack %v", due)
	}
	p, _ := s.Get(p1.ID, 0)
	if !p.Reported || p.ReportPostID != 42 || p.Status != "closed" || p.Closed != 1000 {
		t.Errorf("poll %+v", p)
	}
}

func TestListPolls(t *testing.T) {
	s := open(t)
	p1 := create(t, s, 3, 1, "a")
	p2 := create(t, s, 4, 1, "a")
	if err := s.Vote(p1.ID, 9, []int64{p1.Options[0].ID}, "", "", 200); err != nil {
		t.Fatal(err)
	}
	if err := s.ClosePoll(p2.ID, 300); err != nil {
		t.Fatal(err)
	}
	opened, err := s.ListPolls(true)
	if err != nil || len(opened) != 1 || opened[0].ID != p1.ID || opened[0].VoterCount != 1 ||
		opened[0].Body != "" {
		t.Fatalf("ListPolls(open) = %+v, %v", opened, err)
	}
	all, err := s.ListPolls(false)
	if err != nil || len(all) != 2 || all[1].ID != p2.ID || all[1].Status != "closed" ||
		all[1].CommunityID != 4 || all[1].VoterCount != 0 {
		t.Fatalf("ListPolls(all) = %+v, %v", all, err)
	}
}
