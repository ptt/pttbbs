// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/cockroachdb/pebble"
)

func xxConv(b []byte) ([]byte, bool, error) {
	if !bytes.Contains(b, []byte("XX")) {
		return b, false, nil
	}
	return bytes.ReplaceAll(b, []byte("XX"), []byte("-")), true, nil
}

func planOf(t *testing.T, s *Store, p *Patch, sel Select, limit uint64) ConvertStats {
	t.Helper()
	bk := t.TempDir() + "/bk"
	must0(s.Checkpoint(bk))
	src := must(OpenBackup(bk))
	defer src.Close()
	return must(PlanConvert(src, p, sel, xxConv, limit, func(m string) { t.Log(m) }))
}

func TestPlanApply(t *testing.T) {
	s := openTest(t, nil)
	must0(s.CreateRoot("board:A"))
	must0(s.CreateRoot("board:B"))
	must2(s.AddDir("board:A", nil, -1, hdr("D1", "top")))
	must2(s.AddDir("board:A", p("D1"), -1, hdr("D2", "deep")))
	must2(s.AddFile("board:A", p("D1/D2"), -1, hdr("M.1.A", "split"), []byte("a XXb XX")))
	must2(s.AddFile("board:A", p("D1/D2"), -1, hdr("M.2.A", "same"), []byte("plain")))
	// Becomes the content of M.4.A, stored already.
	must2(s.AddFile("board:A", p("D1"), -1, hdr("M.3.A", "merge"), []byte("yXX")))
	must2(s.AddFile("board:A", p("D1"), -1, hdr("M.4.A", "kept"), []byte("y-")))
	must2(s.AddFile("board:A", nil, -1, hdr("M.5.A", "gone"), []byte("XXXX")))
	must(s.Delete(Ref{"board:A", nil, -1, "M.5.A"}, "SYSOP"))
	// Changed after the plan: its old content is gone.
	must2(s.AddFile("board:A", nil, -1, hdr("M.6.A", "edited"), []byte("old XX")))
	must2(s.Copy(Ref{"board:A", nil, -1, "D1"}, "board:B", nil, -1, nil))
	verifyOK(t, s)

	pt := must(OpenPatch(t.TempDir()+"/patch", false))
	defer pt.Close()
	if st := planOf(t, s, pt, nil, 1); st.Changed != 1 {
		t.Fatalf("limit: %s", st)
	}
	if _, err := ApplyPatchByRoot(s, pt, nil, xxConv, ByRootOptions{}); err == nil {
		t.Fatal("applied an incomplete patch")
	}
	if st := planOf(t, s, pt, nil, 0); st.Changed != 3 {
		t.Fatalf("the rest: %s", st) // M.3, M.5, M.6 (M.1 before)
	}

	// After the plan: an edit, and a new file.
	must(s.PutFile(Ref{"board:A", nil, -1, "M.6.A"}, []byte("new XX!")))
	must2(s.AddFile("board:B", nil, -1, hdr("M.7.A", "after"), []byte("late XX")))
	want := map[string]string{}
	for _, r := range []string{"board:A", "board:B"} {
		want[r] = strings.ReplaceAll(dump(t, s, r), "XX", "-")
	}
	lists := countPrefix(t, s, pList)
	mtimes := map[string]int64{}
	for _, d := range []string{"", "D1", "D1/D2"} {
		for _, e := range must(s.List("board:A", p(d))).Entries {
			mtimes[d+"/"+e.Name()] = e.Mtime
		}
	}
	time.Sleep(1100 * time.Millisecond) // a change now would show

	st, err := ApplyPatchByRoot(s, pt, nil, xxConv, ByRootOptions{Progress: func(m string) { t.Log(m) }})
	if err != nil {
		t.Fatal(err)
	}
	// M.1, M.3 (merged), M.5 from the patch; M.6 and M.7 made after it.
	if st.Changed != 5 || st.Merged != 1 {
		t.Errorf("stats %s", st)
	}
	verifyOK(t, s)
	for r, w := range want {
		if got := dump(t, s, r); got != w {
			t.Errorf("%s:\n%s\nwant\n%s", r, got, w)
		}
	}
	if got := countPrefix(t, s, pList); got != lists {
		t.Errorf("%d listings, want %d (still shared)", got, lists)
	}
	for _, d := range []string{"", "D1", "D1/D2"} {
		for _, e := range must(s.List("board:A", p(d))).Entries {
			if m := mtimes[d+"/"+e.Name()]; m != e.Mtime {
				t.Errorf("%s/%s: time %d, was %d", d, e.Name(), e.Mtime, m)
			}
		}
	}
	tl, _ := must2(s.Trash("board:A"))
	if data, _ := must2(s.ReadFile(TrashRoot("board:A"), nil, -1, tl.Entries[0].Name())); string(data) != "--" {
		t.Errorf("trash %q", data)
	}

	// Again: nothing left to change.
	if st, err := ApplyPatchByRoot(s, pt, nil, xxConv, ByRootOptions{}); err != nil || st.Changed != 0 {
		t.Errorf("again: %s %v", st, err)
	}
	verifyOK(t, s)
}

func TestPlanSelect(t *testing.T) {
	s := openTest(t, nil)
	must0(s.CreateRoot("board:A"))
	must0(s.CreateRoot("board:B"))
	must2(s.AddFile("board:A", nil, -1, hdr("M.1.A", "a"), []byte("a XX")))
	must2(s.AddFile("board:B", nil, -1, hdr("M.1.A", "b"), []byte("b XX")))
	must2(s.AddFile("board:B", nil, -1, hdr("M.2.A", "b2"), []byte("b2 XX")))
	must(s.Delete(Ref{"board:B", nil, -1, "M.2.A"}, "SYSOP"))
	in := must(s.RootBlobs([]string{"board:B"}))
	if len(in) != 2 {
		t.Fatalf("blobs of B (and its trash): %d", len(in))
	}
	pt := must(OpenPatch(t.TempDir()+"/patch", false))
	defer pt.Close()
	sel := func(h BlobID, _ uint64) bool { return in[h] }
	if st := planOf(t, s, pt, sel, 0); st.Changed != 2 {
		t.Fatalf("%s", st)
	}
	must(ApplyPatchByRoot(s, pt, sel, xxConv, ByRootOptions{}))
	verifyOK(t, s)
	if data, _ := must2(s.ReadFile("board:A", nil, -1, "M.1.A")); string(data) != "a XX" {
		t.Errorf("A changed: %q", data)
	}
	if data, _ := must2(s.ReadFile("board:B", nil, -1, "M.1.A")); string(data) != "b -" {
		t.Errorf("B: %q", data)
	}
}

func TestApplyOnline(t *testing.T) {
	s := openTest(t, nil)
	must0(s.CreateRoot("board:A"))
	must0(s.CreateRoot("board:B"))
	must2(s.AddDir("board:A", nil, -1, hdr("D1", "top")))
	must2(s.AddFile("board:A", p("D1"), -1, hdr("M.1.A", "split"), []byte("a XX")))
	must2(s.AddFile("board:A", p("D1"), -1, hdr("M.2.A", "same"), []byte("plain")))
	must2(s.Copy(Ref{"board:A", nil, -1, "D1"}, "board:B", nil, -1, nil))
	pt := must(OpenPatch(t.TempDir()+"/patch", false))
	defer pt.Close()
	planOf(t, s, pt, nil, 0)
	must2(s.AddFile("board:B", nil, -1, hdr("M.3.A", "after"), []byte("late XX")))

	// A write while the first try works it out: it starts again.
	wrote := false
	fn := func(b []byte) ([]byte, bool, error) {
		if !wrote {
			wrote = true
			must2(s.AddFile("board:A", nil, -1, hdr("M.4.A", "meanwhile"), []byte("mid XX")))
		}
		return xxConv(b)
	}
	st, err := applyAtOnce(s, pt, nil, fn, 3, func(m string) { t.Log(m) })
	if err != nil {
		t.Fatal(err)
	}
	if st.Changed != 3 { // M.1, M.3, M.4
		t.Errorf("stats %s", st)
	}
	verifyOK(t, s)
	for _, c := range []struct{ root, path, name, want string }{
		{"board:A", "D1", "M.1.A", "a -"},
		{"board:B", "D1", "M.1.A", "a -"},
		{"board:B", "", "M.3.A", "late -"},
		{"board:A", "", "M.4.A", "mid -"},
		{"board:A", "D1", "M.2.A", "plain"},
	} {
		if data, _ := must2(s.ReadFile(c.root, p(c.path), -1, c.name)); string(data) != c.want {
			t.Errorf("%s %s/%s = %q", c.root, c.path, c.name, data)
		}
	}

	// Written on every try: it gives up.
	pt2 := must(OpenPatch(t.TempDir()+"/patch", false))
	defer pt2.Close()
	planOf(t, s, pt2, nil, 0)
	must2(s.AddFile("board:A", nil, -1, hdr("M.5.A", "x"), []byte("x XX")))
	n := 0
	busy := func(b []byte) ([]byte, bool, error) {
		n++
		must2(s.AddFile("board:A", nil, -1, hdr("", "busy"), []byte(strings.Repeat("y", n))))
		return xxConv(b)
	}
	if _, err := applyAtOnce(s, pt2, nil, busy, 2, nil); err == nil {
		t.Error("committed while written meanwhile")
	}
	verifyOK(t, s)
}

// A copy of a directory in use opens as it (the lock itself is only seen
// from another process: see openPebble).
func TestCloneDir(t *testing.T) {
	dir := t.TempDir() + "/patch"
	pt := must(OpenPatch(dir, false))
	must0(pt.SetSpec([]string{"-sgr66"}))
	pt.Close()
	tmp := must(cloneDir(dir))
	if !strings.Contains(tmp, ".patch.ro-") {
		t.Errorf("copy %s", tmp)
	}
	cp := must(OpenPatch(tmp, true))
	if spec := must(cp.Spec()); len(spec) != 1 || spec[0] != "-sgr66" {
		t.Errorf("spec %q", spec)
	}
	cp.Close()
	if !isLocked(fmt.Errorf("lock: %w", syscall.EAGAIN)) {
		t.Error("EAGAIN is a lock")
	}
}

// The new contents keep the order of the old ones.
func TestApplyKeepsOrder(t *testing.T) {
	s := openTest(t, nil)
	must0(s.CreateRoot("board:A"))
	names := []string{"M.1.A", "M.2.A", "M.3.A", "M.4.A"}
	// Contents whose hashes are in another order than they were made.
	for i, n := range names {
		must2(s.AddFile("board:A", nil, -1, hdr(n, "t"), []byte(strings.Repeat("z", i+1)+" XX")))
	}
	pt := must(OpenPatch(t.TempDir()+"/patch", false))
	defer pt.Close()
	planOf(t, s, pt, nil, 0)
	must(ApplyPatchByRoot(s, pt, nil, xxConv, ByRootOptions{}))
	verifyOK(t, s)
	var last uint64
	for _, n := range names {
		e, _ := must2(s.Stat("board:A", nil, -1, n))
		m := must(decodeBlobMeta(must(getCopy(s.db, blobKey(e.Blob)))))
		if m.serial <= last {
			t.Errorf("%s: serial %d after %d", n, m.serial, last)
		}
		last = m.serial
	}
}

// serialsStored counts the contents that have chunks.
func serialsStored(t *testing.T, s *Store) int {
	t.Helper()
	it := must(s.data.NewIter(&pebble.IterOptions{LowerBound: []byte{pChunk}, UpperBound: []byte{pChunk + 1}}))
	defer it.Close()
	seen := map[uint64]bool{}
	for it.First(); it.Valid(); it.Next() {
		seen[binary.BigEndian.Uint64(it.Key()[1:9])] = true
	}
	return len(seen)
}

func TestApplyByRoot(t *testing.T) {
	s := openTest(t, nil)
	for _, r := range []string{"board:A", "board:B", "board:C"} {
		must0(s.CreateRoot(r))
	}
	must2(s.AddDir("board:A", nil, -1, hdr("D1", "own")))
	must2(s.AddDir("board:A", p("D1"), -1, hdr("D11", "deep")))
	for i := 0; i < 4; i++ {
		must2(s.AddFile("board:A", p("D1/D11"), -1, hdr(fmt.Sprintf("M.%d.A", i), "f"), []byte(fmt.Sprintf("a%d XX", i))))
	}
	must2(s.AddFile("board:A", p("D1"), -1, hdr("M.9.A", "f"), []byte("plain")))
	must2(s.AddDir("board:A", nil, -1, hdr("D2", "shared")))
	must2(s.AddFile("board:A", p("D2"), -1, hdr("M.1.A", "f"), []byte("shared XX")))
	must2(s.Copy(Ref{"board:A", nil, -1, "D2"}, "board:B", nil, -1, nil))
	// The same content in two areas, one of them shared.
	must2(s.AddFile("board:C", nil, -1, hdr("M.1.A", "f"), []byte("shared XX")))
	must2(s.AddFile("board:C", nil, -1, hdr("M.2.A", "f"), []byte("gone XX")))
	must(s.Delete(Ref{"board:C", nil, -1, "M.2.A"}, "SYSOP"))
	pt := must(OpenPatch(t.TempDir()+"/patch", false))
	defer pt.Close()
	planOf(t, s, pt, nil, 0)
	must2(s.AddFile("board:B", nil, -1, hdr("M.5.A", "after"), []byte("late XX")))

	want := map[string]string{}
	mtimes := map[string]int64{}
	for _, r := range []string{"board:A", "board:B", "board:C"} {
		want[r] = strings.ReplaceAll(dump(t, s, r), "XX", "-")
		for _, e := range must(s.List(r, nil)).Entries {
			mtimes[r+e.Name()] = e.Mtime
		}
	}
	lists := countPrefix(t, s, pList)

	// A write in another area while a unit is worked out.
	wrote := false
	fn := func(b []byte) ([]byte, bool, error) {
		if !wrote {
			wrote = true
			must2(s.AddFile("board:C", nil, -1, hdr("M.7.A", "meanwhile"), []byte("plain 2")))
		}
		return xxConv(b)
	}
	st, err := ApplyPatchByRoot(s, pt, nil, fn, ByRootOptions{MaxNodes: 3, Progress: func(m string) { t.Log(m) }})
	if err != nil {
		t.Fatal(err)
	}
	t.Log(st)
	verifyOK(t, s)
	for r, w := range want {
		got := dump(t, s, r)
		if r == "board:C" {
			got = strings.Replace(got, "file M.7.A \"meanwhile\" = \"plain 2\"\n", "", 1)
		}
		if got != w {
			t.Errorf("%s:\n%s\nwant\n%s", r, got, w)
		}
		for _, e := range must(s.List(r, nil)).Entries {
			if m, ok := mtimes[r+e.Name()]; ok && m != e.Mtime {
				t.Errorf("%s %s: time changed", r, e.Name())
			}
		}
	}
	if got := countPrefix(t, s, pList); got != lists+0 {
		t.Errorf("%d listings, want %d", got, lists)
	}
	tl, _ := must2(s.Trash("board:C"))
	if data, _ := must2(s.ReadFile(TrashRoot("board:C"), nil, -1, tl.Entries[0].Name())); string(data) != "gone -" {
		t.Errorf("trash %q", data)
	}
	// Nothing written and left: one chunked content per blob.
	if n, b := serialsStored(t, s), countPrefix(t, s, pBlob); n != b {
		t.Errorf("%d contents stored, %d recorded", n, b)
	}
}

func TestApplyByRootRetry(t *testing.T) {
	s := openTest(t, nil)
	must0(s.CreateRoot("board:A"))
	must2(s.AddFile("board:A", nil, -1, hdr("M.1.A", "f"), []byte("a XX")))
	pt := must(OpenPatch(t.TempDir()+"/patch", false))
	defer pt.Close()
	planOf(t, s, pt, nil, 0)
	must2(s.AddFile("board:A", nil, -1, hdr("M.2.A", "f"), []byte("b XX")))
	// A write in the same area while it is worked out: once.
	n := 0
	fn := func(b []byte) ([]byte, bool, error) {
		if n++; n == 1 {
			must2(s.AddFile("board:A", nil, -1, hdr("M.3.A", "meanwhile"), []byte("c XX")))
		}
		return xxConv(b)
	}
	st := must(ApplyPatchByRoot(s, pt, nil, fn, ByRootOptions{}))
	verifyOK(t, s)
	for name, want := range map[string]string{"M.1.A": "a -", "M.2.A": "b -", "M.3.A": "c -"} {
		if data, _ := must2(s.ReadFile("board:A", nil, -1, name)); string(data) != want {
			t.Errorf("%s = %q (%s)", name, data, st)
		}
	}
	if n, b := serialsStored(t, s), countPrefix(t, s, pBlob); n != b {
		t.Errorf("%d contents stored, %d recorded", n, b)
	}
}

// A backup that lacks the chunks of a content its index has: the plan goes
// on, and apply converts that content from the database.
func TestPlanMissingChunks(t *testing.T) {
	s := openTest(t, nil)
	must0(s.CreateRoot("board:A"))
	must2(s.AddFile("board:A", nil, -1, hdr("M.1.A", "f"), []byte("a XX")))
	e, _ := must2(s.AddFile("board:A", nil, -1, hdr("M.2.A", "f"), []byte("b XX")))
	bk := t.TempDir() + "/bk"
	must0(s.Checkpoint(bk))
	broken := must(Open(Options{Dir: bk + "/index", ContentsDir: bk + "/contents", NoReaper: true}))
	m := must(decodeBlobMeta(must(getCopy(broken.db, blobKey(e.Blob)))))
	must0(broken.dropContents([]uint64{m.serial}, pebble.Sync))
	broken.Close()

	src := must(OpenBackup(bk))
	pt := must(OpenPatch(t.TempDir()+"/patch", false))
	defer pt.Close()
	st := must(PlanConvert(src, pt, nil, xxConv, 0, nil))
	src.Close()
	if _, complete, _ := pt.Progress(); st.Missing != 1 || st.Changed != 1 || !complete {
		t.Fatalf("plan %s complete=%v", st, complete)
	}
	must(ApplyPatchByRoot(s, pt, nil, xxConv, ByRootOptions{}))
	verifyOK(t, s)
	for name, want := range map[string]string{"M.1.A": "a -", "M.2.A": "b -"} {
		if data, _ := must2(s.ReadFile("board:A", nil, -1, name)); string(data) != want {
			t.Errorf("%s = %q", name, data)
		}
	}
}

func TestFindBlobs(t *testing.T) {
	s := openTest(t, nil)
	must0(s.CreateRoot("board:A"))
	must0(s.CreateRoot("board:B"))
	must2(s.AddDir("board:A", nil, -1, hdr("D1", "d")))
	e, _ := must2(s.AddFile("board:A", p("D1"), -1, hdr("M.1.A", "f"), []byte("x")))
	must2(s.AddFile("board:A", nil, -1, hdr("M.2.A", "f"), []byte("y")))
	must2(s.Copy(Ref{"board:A", nil, -1, "D1"}, "board:B", nil, -1, nil))
	var got []string
	must0(s.FindBlobs(map[BlobID]bool{e.Blob: true}, func(places []Place, e *Entry) error {
		for _, pl := range places {
			got = append(got, pl.Root+" "+strings.Join(append(pl.Path, e.Name()), "/"))
		}
		return nil
	}))
	slices.Sort(got)
	if want := []string{"board:A D1/M.1.A", "board:B D1/M.1.A"}; !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}
