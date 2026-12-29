// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"fmt"
	"strings"
	"testing"
)

// pasted makes in root what a paste in man/ left: a tree of its own, alike.
func pasted(t *testing.T, s *Store, root string) {
	t.Helper()
	must2(s.AddDir(root, nil, -1, hdr("D1", "top")))
	must2(s.AddDir(root, p("D1"), -1, hdr("D11", "deep")))
	must2(s.AddFile(root, p("D1/D11"), -1, hdr("M.1.A", "f"), []byte("one")))
	must2(s.AddFile(root, p("D1"), -1, hdr("M.2.A", "g"), []byte("two")))
	must2(s.AddDir(root, nil, -1, hdr("E1", "empty")))
}

func TestDedupeDirs(t *testing.T) {
	s := openTest(t, nil)
	for _, r := range []string{"board:A", "board:B", "board:C"} {
		must0(s.CreateRoot(r))
		pasted(t, s, r)
	}
	// Alike but for a title: kept apart.
	must(s.SetHeader(Ref{"board:C", p("D1"), -1, "M.2.A"}, set(hdr("M.2.A", "other"))))
	want := map[string]string{}
	for _, r := range []string{"board:A", "board:B", "board:C"} {
		want[r] = dump(t, s, r)
	}
	before := countPrefix(t, s, pList)

	st := must(s.DedupeDirs(DedupeOptions{DryRun: true}))
	// D1 of A and B, D11 and E1 of all three (C's D1 is not alike): 3
	// sets, 1+2+2 dups.
	if st.Sets != 3 || st.Dups != 5 {
		t.Fatalf("dry run %s", st)
	}
	if countPrefix(t, s, pList) != before {
		t.Fatal("a dry run changed something")
	}
	st = must(s.DedupeDirs(DedupeOptions{Batch: 1, Progress: func(m string) { t.Log(m) }}))
	must(s.FreeAll())
	verifyOK(t, s)
	for r, w := range want {
		if got := dump(t, s, r); got != w {
			t.Errorf("%s:\n%s\nwant\n%s", r, got, w)
		}
	}
	// B's D1 is A's now: 1 listing for D1, 1 for D11 (in it), 1 for E1, and
	// C's D1 apart.
	a := must(s.List("board:A", nil)).Entries
	b := must(s.List("board:B", nil)).Entries
	if a[0].Child != b[0].Child || a[1].Child != b[1].Child {
		t.Errorf("not shared: %v %v", a, b)
	}
	if got := countPrefix(t, s, pList); got != before-int(st.Dups) {
		t.Errorf("%d listings, want %d (%s)", got, before-int(st.Dups), st)
	}
	// Copy on write as ever.
	must2(s.AddFile("board:B", p("D1"), -1, hdr("M.3.A", "new"), []byte("new")))
	if dump(t, s, "board:A") != want["board:A"] {
		t.Error("A changed with B")
	}
	verifyOK(t, s)
}

func TestDedupeDirsMeanwhile(t *testing.T) {
	s := openTest(t, nil)
	for _, r := range []string{"board:A", "board:B"} {
		must0(s.CreateRoot(r))
		pasted(t, s, r)
	}
	// Written after the hashing: B's D1 is no longer alike.
	st := must(s.DedupeDirs(DedupeOptions{Progress: func(m string) {
		if strings.Contains(m, "hashed in") {
			must2(s.AddFile("board:B", p("D1/D11"), -1, hdr("M.9.A", "late"), []byte("late")))
		}
	}}))
	must(s.FreeAll())
	verifyOK(t, s)
	if st.Skipped == 0 {
		t.Errorf("nothing skipped: %s", st)
	}
	if _, _, err := s.ReadFile("board:B", p("D1/D11"), -1, "M.9.A"); err != nil {
		t.Errorf("the late file: %v", err)
	}
	if _, _, err := s.ReadFile("board:A", p("D1/D11"), -1, "M.9.A"); err == nil {
		t.Error("the late file shows in A")
	}
}

// After merging, the shared listings are units of their own, their totals
// moved up through every parent (twice in one area here).
func TestApplyAfterDedupe(t *testing.T) {
	s := openTest(t, nil)
	for _, r := range []string{"board:A", "board:B"} {
		must0(s.CreateRoot(r))
		pasted(t, s, r)
	}
	// A second copy in A, deeper.
	must2(s.AddDir("board:A", nil, -1, hdr("D9", "box")))
	must2(s.Copy(Ref{"board:B", nil, -1, "D1"}, "board:A", p("D9"), -1, nil))
	must2(s.AddFile("board:A", p("D1/D11"), -1, hdr("M.5.A", "x"), []byte("a XX")))
	must2(s.AddFile("board:B", p("D1/D11"), -1, hdr("M.5.A", "x"), []byte("a XX")))
	must(s.DedupeDirs(DedupeOptions{}))
	must(s.FreeAll())
	verifyOK(t, s)
	want := map[string]string{}
	for _, r := range []string{"board:A", "board:B"} {
		want[r] = strings.ReplaceAll(dump(t, s, r), "XX", "-")
	}
	pt := must(OpenPatch(t.TempDir()+"/patch", false))
	defer pt.Close()
	planOf(t, s, pt, nil, 0)
	// Units of 2 entries: the shared listings are met where areas split.
	st := must(ApplyPatchByRoot(s, pt, nil, xxConv, ByRootOptions{MaxNodes: 2, Progress: func(m string) { t.Log(m) }}))
	verifyOK(t, s)
	for r, w := range want {
		if got := dump(t, s, r); got != w {
			t.Errorf("%s:\n%s\nwant\n%s (%s)", r, got, w, st)
		}
	}
}

// A direct patch: nothing planned, every content read and converted.
func TestApplyDirect(t *testing.T) {
	s := openTest(t, nil)
	must0(s.CreateRoot("board:A"))
	pasted(t, s, "board:A")
	must2(s.AddFile("board:A", p("D1"), -1, hdr("M.7.A", "x"), []byte("b XX")))
	want := strings.ReplaceAll(dump(t, s, "board:A"), "XX", "-")
	pt := must(OpenPatch(t.TempDir()+"/patch", false))
	defer pt.Close()
	must0(pt.SetDirect())
	must(ApplyPatchByRoot(s, pt, nil, xxConv, ByRootOptions{}))
	verifyOK(t, s)
	if got := dump(t, s, "board:A"); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// Many areas and shared listings with the same parents, by 8 workers.
func TestApplyParallel(t *testing.T) {
	s := openTest(t, nil)
	var roots []string
	for i := 0; i < 30; i++ {
		r := fmt.Sprintf("board:B%02d", i)
		roots = append(roots, r)
		must0(s.CreateRoot(r))
		pasted(t, s, r)
		must2(s.AddFile(r, p("D1/D11"), -1, hdr("M.8.A", "x"), []byte(fmt.Sprintf("n%d XX", i%3))))
		must2(s.AddFile(r, nil, -1, hdr("M.9.A", "y"), []byte(fmt.Sprintf("top %d XX", i))))
	}
	must(s.DedupeDirs(DedupeOptions{}))
	must(s.FreeAll())
	want := map[string]string{}
	for _, r := range roots {
		want[r] = strings.ReplaceAll(dump(t, s, r), "XX", "-")
	}
	pt := must(OpenPatch(t.TempDir()+"/patch", false))
	defer pt.Close()
	planOf(t, s, pt, nil, 0)
	must(ApplyPatchByRoot(s, pt, nil, xxConv, ByRootOptions{Workers: 8, MaxNodes: 3}))
	verifyOK(t, s)
	for r, w := range want {
		if got := dump(t, s, r); got != w {
			t.Errorf("%s:\n%s\nwant\n%s", r, got, w)
		}
	}
}
