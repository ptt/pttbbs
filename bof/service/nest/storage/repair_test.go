// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"strings"
	"testing"

	"bof/service/nest/model"
)

func TestRepair(t *testing.T) {
	e, _ := openTestEngine(t)
	a := mustCreatePost(t, e, "A", "M.1.A.001", "a XX body")
	b := mustCreatePost(t, e, "B", "M.2.A.001", "b XX body")
	if _, err := e.AddComment(&model.Comment{PostID: a.ID, CreatorName: "c", Content: "c XX", CreatedAt: 1727800001}); err != nil {
		t.Fatal(err)
	}
	before, err := e.GetPost(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	fix := func(s string) (string, bool, error) {
		if !strings.Contains(s, "XX") {
			return s, false, nil
		}
		return strings.ReplaceAll(s, "XX", "-"), true, nil
	}

	st, err := e.Repair(RepairOptions{Communities: []string{"A"}, Comments: true, DryRun: true, Fix: fix})
	if err != nil || st.Posts != 1 || st.PostsFixed != 1 || st.CommentsFixed != 1 {
		t.Fatalf("dry run %s %v", st, err)
	}
	if p, _ := e.GetPost(a.ID); !strings.Contains(p.Content, "XX") {
		t.Fatal("a dry run changed the post")
	}

	st, err = e.Repair(RepairOptions{Communities: []string{"A"}, Comments: true, Fix: fix})
	if err != nil || st.PostsFixed != 1 || st.CommentsFixed != 1 {
		t.Fatalf("%s %v", st, err)
	}
	p, err := e.GetPost(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if p.Content != "a - body" || p.Modified != before.Modified {
		t.Errorf("post %q modified %d (was %d)", p.Content, p.Modified, before.Modified)
	}
	cs, err := e.GetComments(a.ID, 0, 10)
	if err != nil || len(cs) != 1 || cs[0].Content != "c -" {
		t.Errorf("comments %v %v", cs, err)
	}
	if h, err := e.GetPostHistory(a.ID, 1); err == nil && h != nil {
		t.Errorf("a revision kept: %+v", h)
	}
	if p, _ := e.GetPost(b.ID); p.Content != "b XX body" {
		t.Errorf("B repaired: %q", p.Content)
	}
	// All communities, posts only.
	if st, err := e.Repair(RepairOptions{Fix: fix}); err != nil || st.Posts != 2 || st.PostsFixed != 1 {
		t.Errorf("all: %s %v", st, err)
	}
}
