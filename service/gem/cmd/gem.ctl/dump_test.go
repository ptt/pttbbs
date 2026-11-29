// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"pttbbs/gem/storage"
)

func TestDump(t *testing.T) {
	dir := t.TempDir()
	st, err := storage.Open(storage.Options{Dir: filepath.Join(dir, "gem.pebble"), NoSync: true, NoReaper: true, CacheMB: 8})
	if err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	hdr := func(name string, title []byte) storage.Header {
		var h storage.Header
		h.SetName(name)
		h.SetTitle(title)
		h.SetOwner("alice")
		return h
	}
	must(st.CreateRoot("board:Test"))
	_, _, err = st.AddDir("board:Test", nil, -1, hdr("D1", []byte("dir")))
	must(err)
	// Big5 for the Chinese word for door.
	_, _, err = st.AddFile("board:Test", []string{"D1"}, -1, hdr("M.1.A", []byte("\xaa\xf9")), []byte("body"))
	must(err)
	_, _, err = st.AddFile("board:Test", nil, -1, hdr("M.2.A", []byte("gone")), []byte("x"))
	must(err)
	_, err = st.Delete(storage.Ref{Root: "board:Test", Index: 1, Name: "M.2.A"}, "bob")
	must(err)
	backup := filepath.Join(dir, "backup")
	must(st.Checkpoint(backup))
	st.Close()

	bst, err := storage.OpenBackup(backup)
	must(err)
	defer bst.Close()
	var buf bytes.Buffer
	must(dump(&buf, bst, "board:Test", dumpOptions{trash: true, raw: true}))
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("lines:\n%s", buf.String())
	}
	var got []dumpEntry
	for _, l := range lines {
		var d dumpEntry
		must(json.Unmarshal([]byte(l), &d))
		got = append(got, d)
	}
	if d := got[0]; d.Kind != "dir" || d.Name != "D1" || d.Totals == nil || d.Totals.Files != 1 || len(d.Path) != 0 {
		t.Errorf("dir: %s", lines[0])
	}
	if d := got[1]; d.Kind != "file" || strings.Join(d.Path, "/") != "D1" || d.Title != "\u9580" || d.Size != 4 || d.Owner != "alice" || len(d.Header) != 2*storage.HeaderSize {
		t.Errorf("file: %s", lines[1])
	}
	if d := got[2]; d.Root != "trash:board:Test" || d.Trash == nil || d.Trash.Name != "M.2.A" || d.Trash.By != "bob" {
		t.Errorf("trash: %s", lines[2])
	}
	if !strings.Contains(lines[0], `"totals":{"files":1,`) {
		t.Errorf("totals not in lower case: %s", lines[0])
	}
}
