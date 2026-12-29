// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package legacy

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"bof-site/fhdr"
	"bof/service/gem/storage"
)

// Files in Big5 are kept in UTF-8 and written back as they were, but for
// what is not text.
func TestImportExportBig5(t *testing.T) {
	home := t.TempDir()
	in := filepath.Join(home, "in")
	a := hdr("M.1.A", "\xbc\xd0\xc3D") // 標題
	a.SetOwner("\xa6\xdb\xb0\xca")     // 自動, as mandex owned the index
	b := hdr("M.2.A", "bin")
	writeDir(t, in, a, b)
	body := []byte("\x1b[1;31m\xa4\xa4\x1b[m\xa4\x1b[32m\xe5\n") // a split character
	bin := []byte{0, 0xff, 0x80}
	for name, data := range map[string][]byte{"M.1.A": body, "M.2.A": bin} {
		if err := os.WriteFile(filepath.Join(in, name), data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	st, err := storage.Open(storage.Options{Dir: filepath.Join(home, "gem.pebble"), NoSync: true, NoReaper: true})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := ImportRoot(st, ImportOptions{Codec: fhdr.Codec{}, Root: "board:Test", Dir: in}); err != nil {
		t.Fatal(err)
	}
	e, _, err := st.Stat("board:Test", nil, -1, "M.1.A")
	if err != nil || e.Meta.Title != "標題" || e.Meta.Owner != "自動" {
		t.Fatalf("kept %+v %v", e.Meta, err)
	}
	data, _, _ := st.ReadFile("board:Test", nil, -1, "M.1.A")
	if !bytes.Contains(data, []byte("66;")) || !bytes.Contains(data, []byte("中")) {
		t.Fatalf("kept %q", data)
	}

	out := filepath.Join(home, "out")
	if _, err := ExportRoot(st, "board:Test", out, home, fhdr.Codec{}); err != nil {
		t.Fatal(err)
	}
	dir, _ := os.ReadFile(filepath.Join(out, ".DIR"))
	if want := append(a[:], b[:]...); !bytes.Equal(dir, want) {
		t.Fatalf(".DIR\n%q\nwant %q", dir, want)
	}
	// Not text: kept as escapes, written back as it was.
	if got, _ := os.ReadFile(filepath.Join(out, "M.2.A")); string(got) != "\x00\xff\x80" {
		t.Fatalf("M.2.A %q", got)
	}
	// The split character comes back as SGR 66, which pfterm shows.
	if got, _ := os.ReadFile(filepath.Join(out, "M.1.A")); !bytes.Contains(got, []byte("\xa4\xa4")) || !bytes.Contains(got, []byte("66;")) {
		t.Fatalf("M.1.A %q", got)
	}
}
