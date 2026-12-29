// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"path/filepath"
	"testing"

	"bof/lib/textfix"
	"bof/service/gem/storage"
)

func TestApplyProtocol(t *testing.T) {
	c, home := start(t, storage.Limits{})
	if _, _, err := c.Add("file", "Test", nil, -1, meta("M.1.A", "nul"), []byte("a\x00b")); err != nil {
		t.Fatal(err)
	}
	w, err := c.Call("BACKUP", "name", "before")
	if err != nil {
		t.Fatal(err)
	}
	src, err := storage.OpenBackup(w.Text("path"))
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

	if _, err := c.Call("APPLY_PATCH", "dir", "patch"); code(err) != "bbs_gem_bad_request" {
		t.Errorf("relative: %v", err)
	}
	if w, err := c.Call("APPLY_PATCH", "dir", dir); err != nil {
		t.Fatal(err)
	} else {
		t.Log(w.Text("text"))
	}
	if _, err := c.Call("APPLY_PATCH", "dir", dir, "pause", "frob"); code(err) != "bbs_gem_bad_request" {
		t.Errorf("bad option: %v", err)
	}
	// Again: nothing left to do.
	if _, err := c.Call("APPLY_PATCH", "dir", dir, "pause", "0s", "max", 100); err != nil {
		t.Fatal(err)
	}
	if w, err := c.Call("DEDUPE", "dry", true); err != nil || w.Text("text") == "" {
		t.Fatalf("DEDUPE dry: %q %v", w, err)
	}
	if _, err := c.Call("DEDUPE", "batch", 10, "pause", "0s"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Call("DEDUPE", "batch", "frob"); code(err) != "bbs_gem_bad_request" {
		t.Errorf("DEDUPE frob: %v", err)
	}
	if _, err := c.Call("COMPACT"); err != nil {
		t.Fatal(err)
	}
	w, err = c.Call("BACKUP", "name", "after")
	if err != nil {
		t.Fatal(err)
	}
	after, err := storage.OpenBackup(w.Text("path"))
	if err != nil {
		t.Fatal(err)
	}
	defer after.Close()
	if data, _, err := after.ReadFile("board:Test", nil, -1, "M.1.A"); err != nil || string(data) != "ab" {
		t.Errorf("after: %q %v", data, err)
	}
}
