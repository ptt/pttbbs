// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"bytes"
	"strings"
	"testing"
)

func TestConvert(t *testing.T) {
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
	// Shared: the copy keeps sharing D1 after the conversion.
	must2(s.Copy(Ref{"board:A", nil, -1, "D1"}, "board:B", nil, -1, nil))
	must0(s.LockRoot("board:B", "SYSOP", "test"))
	verifyOK(t, s)

	conv := func(b []byte) ([]byte, bool) {
		if !bytes.Contains(b, []byte("XX")) {
			return b, false
		}
		return bytes.ReplaceAll(b, []byte("XX"), []byte("-")), true
	}
	want := map[string]string{}
	wantTot := map[string]Totals{}
	for _, r := range []string{"board:A", "board:B"} {
		want[r] = strings.ReplaceAll(dump(t, s, r), "XX", "-")
		tot := must(s.RootTotals(r))
		tot.Bytes -= 3 // "a XXb XX" -> "a -b -", "yXX" -> "y-"
		wantTot[r] = tot
	}
	lists := countPrefix(t, s, pList)

	bk := t.TempDir() + "/bk"
	must0(s.Checkpoint(bk))
	src := must(OpenBackup(bk))
	defer src.Close()
	dst := openTest(t, nil)
	st, err := Convert(src, dst, Converter{Content: conv}, func(m string) { t.Log(m) })
	if err != nil {
		t.Fatal(err)
	}
	if st.Changed != 3 || st.Merged != 1 || st.Blobs != 5 {
		t.Errorf("stats %s", st)
	}
	verifyOK(t, dst)
	for r, w := range want {
		if got := dump(t, dst, r); got != w {
			t.Errorf("%s:\n%s\nwant\n%s", r, got, w)
		}
		if got := must(dst.RootTotals(r)); got != wantTot[r] {
			t.Errorf("%s: totals %+v, want %+v", r, got, wantTot[r])
		}
	}
	if got := countPrefix(t, dst, pList); got != lists {
		t.Errorf("%d listings, want %d (still shared)", got, lists)
	}
	if _, ok := dst.RootLocked("board:B"); !ok {
		t.Error("lock not copied")
	}
	tl, infos := must2(dst.Trash("board:A"))
	if len(infos) != 1 {
		t.Fatalf("trash %+v", infos)
	}
	data, _ := must2(dst.ReadFile(TrashRoot("board:A"), nil, -1, tl.Entries[0].Name()))
	if string(data) != "--" {
		t.Errorf("trash content %q", data)
	}

	// The new database takes changes as any.
	must2(dst.AddFile("board:A", nil, -1, hdr("M.6.A", "new"), []byte("new")))
	verifyOK(t, dst)

	if _, err := Convert(src, dst, Converter{Content: conv}, nil); err == nil {
		t.Error("converted into a database that is not empty")
	}
}
