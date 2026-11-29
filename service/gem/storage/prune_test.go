// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package storage

import "testing"

func TestPruneMissing(t *testing.T) {
	s := openTest(t, nil)
	must0(s.CreateRoot("board:Test"))
	must2(s.AddDir("board:Test", nil, -1, hdr("D1", "dir")))
	must2(s.AddFile("board:Test", p("D1"), -1, hdr("M.1.A", "kept"), []byte("one")))
	addMissing := func(path []string, name string) {
		must0(s.Update(func(tx *Tx) error {
			_, _, err := tx.add("board:Test", path, -1, Entry{Header: hdr(name, "gone"), Kind: KindMissing})
			return err
		}))
	}
	addMissing(nil, "S1")
	addMissing(p("D1"), "S2")
	addMissing(p("D1"), "S3")
	// Records with no name, as an import keeps empty .DIR records.
	must0(s.Update(func(tx *Tx) error {
		_, _, err := tx.Modify("board:Test", p("D1"), func(l *Listing) error {
			for range 2 {
				l.Entries = append(l.Entries, Entry{Kind: KindMissing})
			}
			l.Recount()
			return nil
		})
		return err
	}))
	// A shared copy of D1: each place loses its own.
	h := hdr("D2", "copy")
	must2(s.Copy(Ref{"board:Test", nil, -1, "D1"}, "board:Test", nil, -1, &h))
	if got := names(t, s, "board:Test"); got != "D1 S1 D2" {
		t.Fatalf("top: %s", got)
	}

	refs := must(s.Missing("board:Test"))
	if len(refs) != 9 {
		t.Fatalf("missing: %v", refs)
	}
	done := must(s.PruneMissing("board:Test", "SYSOP"))
	if len(done) != 9 {
		t.Fatalf("pruned: %v", done)
	}
	if got := names(t, s, "board:Test", "D1"); got != "M.1.A" {
		t.Fatalf("D1: %s", got)
	}
	if tot := must(s.RootTotals("board:Test")); tot.Missing != 0 || tot.Files != 2 {
		t.Fatalf("totals %+v", tot)
	}
	tr, infos := must2(s.Trash("board:Test"))
	if len(tr.Entries) != 9 || infos[0].By != "SYSOP" {
		t.Fatalf("trash: %+v", infos)
	}
	if refs := must(s.Missing("board:Test")); len(refs) != 0 {
		t.Fatalf("left: %v", refs)
	}
	verifyOK(t, s)
}
