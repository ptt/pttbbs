// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package legacy

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bof-site/fhdr"
	"bof/service/gem/storage"
)

func TestImportDigest(t *testing.T) {
	tmp := t.TempDir()
	st, err := storage.Open(storage.Options{Dir: filepath.Join(tmp, "gem.pebble"), NoSync: true, NoReaper: true, CacheMB: 8})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	bbsHome := filepath.Join(tmp, "bbshome")
	bdir := filepath.Join(bbsHome, "boards", "T", "Test")
	if err := os.MkdirAll(bdir, 0755); err != nil {
		t.Fatal(err)
	}

	var dirBuf bytes.Buffer
	addRec := func(name, owner, date, title, content string) {
		var h fhdr.Header
		h.SetFilename(name)
		h.SetOwner(owner)
		h.SetDate(date)
		h.SetTitle([]byte(title))
		dirBuf.Write(h[:])
		if content != "" {
			if err := os.WriteFile(filepath.Join(bdir, name), []byte(content), 0644); err != nil {
				t.Fatal(err)
			}
		}
	}

	addRec("G.1000.A.001", "alice", "11/01", "first post", "body 1")
	addRec("M.1001.A.002", "bob", "11/02", "second post", "body 2")
	addRec("G.1002.A.003", "carol", "11/03", "missing file", "")
	// Duplicate name after G->M mapping.
	addRec("M.1000.A.001", "alice", "11/01", "dup", "body dup")
	if err := os.WriteFile(filepath.Join(bdir, ".Names"), dirBuf.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}

	got, err := ImportDigest(st, ImportDigestOptions{Codec: fhdr.Codec{}, BBSHome: bbsHome, Board: "Test", Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got.Added != 2 || got.Existing != 1 || got.Missing != 1 || got.Errors != 0 {
		t.Fatalf("first import = %+v, want added=2 existing=1 missing=1 errors=0", got)
	}

	l, err := st.List("board:Test", []string{DigestDir})
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Entries) != 2 || l.Entries[0].Name() != "M.1000.A.001" || l.Entries[1].Name() != "M.1001.A.002" {
		t.Fatalf("entries = %+v", l.Entries)
	}
	if !strings.HasPrefix(l.Entries[0].Meta.Title, Text(digestTitlePrefix)) {
		t.Fatalf("title = %q", l.Entries[0].Meta.Title)
	}
	content, err := st.ReadBlob(l.Entries[0].Blob)
	if err != nil || string(content) != "body 1" {
		t.Fatalf("content = %q, %v", content, err)
	}

	// Re-running skips everything already present without re-reading.
	got2, err := ImportDigest(st, ImportDigestOptions{Codec: fhdr.Codec{}, BBSHome: bbsHome, Board: "Test", Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got2.Added != 0 || got2.Existing != 3 || got2.Missing != 1 || got2.Bytes != 0 {
		t.Fatalf("second import = %+v, want added=0 existing=3 missing=1 bytes=0", got2)
	}

	// Appending a new entry preserves order and skips existing ones.
	addRec("G.1003.A.004", "dave", "11/04", "third", "body 3")
	if err := os.WriteFile(filepath.Join(bdir, ".Names"), dirBuf.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}
	got3, err := ImportDigest(st, ImportDigestOptions{Codec: fhdr.Codec{}, BBSHome: bbsHome, Board: "Test", Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got3.Added != 1 || got3.Existing != 3 || got3.Missing != 1 {
		t.Fatalf("third import = %+v, want added=1 existing=3 missing=1", got3)
	}
	l, err = st.List("board:Test", []string{DigestDir})
	if err != nil || len(l.Entries) != 3 || l.Entries[2].Name() != "M.1003.A.004" {
		t.Fatalf("after append = %+v, %v", l, err)
	}
	_ = fmt.Sprint(got3)
}
