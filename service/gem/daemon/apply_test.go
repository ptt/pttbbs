// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"path/filepath"
	"testing"

	"pttbbs/gem/storage"
	"pttbbs/textfix"
)

func TestApplyProtocol(t *testing.T) {
	c, home := start(t, storage.Limits{})
	h := hdr("M.1.A", "nul")
	if _, err := c.Simple("ADD file Test . -1 3", append(h[:], "a\x00b"...)); err != nil {
		t.Fatal(err)
	}
	w, err := c.Simple("BACKUP before")
	if err != nil {
		t.Fatal(err)
	}
	src, err := storage.OpenBackup(w[0])
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, "patch")
	pt, err := storage.OpenPatch(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	strip := func(b []byte) ([]byte, bool, error) { out, ok := textfix.StripNUL(b); return out, ok, nil }
	if err := pt.SetSpec([]string{"-strip-nul"}); err != nil {
		t.Fatal(err)
	}
	if _, err := storage.PlanConvert(src, pt, nil, strip, 0, nil); err != nil {
		t.Fatal(err)
	}
	pt.Close()
	src.Close()

	if _, err := c.Simple("APPLY patch"); code(err) != "bbs_gem_bad_request" {
		t.Errorf("relative: %v", err)
	}
	if w, err := c.Simple("APPLY " + dir); err != nil {
		t.Fatal(err)
	} else {
		t.Log(w)
	}
	if _, err := c.Simple("APPLY " + dir + " frob"); code(err) != "bbs_gem_bad_request" {
		t.Errorf("bad option: %v", err)
	}
	// Again: nothing left to do.
	if _, err := c.Simple("APPLY " + dir + " pause=0s max=100"); err != nil {
		t.Fatal(err)
	}
	if w, err := c.Simple("DEDUPE dry"); err != nil || len(w) == 0 {
		t.Fatalf("DEDUPE dry: %q %v", w, err)
	}
	if _, err := c.Simple("DEDUPE batch=10 pause=0s"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Simple("DEDUPE frob"); code(err) != "bbs_gem_bad_request" {
		t.Errorf("DEDUPE frob: %v", err)
	}
	if _, err := c.Simple("COMPACT"); err != nil {
		t.Fatal(err)
	}
	w, err = c.Simple("BACKUP after")
	if err != nil {
		t.Fatal(err)
	}
	after, err := storage.OpenBackup(w[0])
	if err != nil {
		t.Fatal(err)
	}
	defer after.Close()
	if data, _, err := after.ReadFile("board:Test", nil, -1, "M.1.A"); err != nil || string(data) != "ab" {
		t.Errorf("after: %q %v", data, err)
	}
}
