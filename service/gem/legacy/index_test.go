// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package legacy

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"pttbbs/gem/storage"
)

// bigArea stores an area of dirs directories of files files each (the files
// share one content) as board:Big.
func bigArea(tb testing.TB, dirs, files int) *storage.Store {
	tb.Helper()
	st, err := storage.Open(storage.Options{Dir: filepath.Join(tb.TempDir(), "gem.pebble"), NoSync: true, NoReaper: true})
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { st.Close() })
	err = st.Update(func(t *storage.Tx) error {
		var top []storage.Entry
		for d := 0; d < dirs; d++ {
			var ents []storage.Entry
			for f := 0; f < files; f++ {
				e, err := t.FileEntry(hdr(fmt.Sprintf("M.%d.A", f), fmt.Sprintf("article %d of %d", f, d)), []byte("body"))
				if err != nil {
					return err
				}
				ents = append(ents, e)
			}
			id, tot, err := t.NewListing(ents)
			if err != nil {
				return err
			}
			h := hdr(fmt.Sprintf("D%X", d), fmt.Sprintf("directory %d", d))
			h.SetFilemode(0)
			top = append(top, storage.Entry{Header: h, Kind: storage.KindDir, Child: id, Sub: tot})
		}
		id, _, err := t.NewListing(top)
		if err != nil {
			return err
		}
		return t.SetRoot("board:Big", id)
	})
	if err != nil {
		tb.Fatal(err)
	}
	return st
}

func TestIndexBig(t *testing.T) {
	st := bigArea(t, 100, 100)
	text, err := Index(st, "board:Big")
	if err != nil {
		t.Fatal(err)
	}
	// The header, and a line for each of the 100 directories and 10000
	// files.
	if n := countLines(text); n != 2+100+100*100 {
		t.Fatalf("%d lines", n)
	}
}

func countLines(b []byte) int {
	n := 0
	for _, c := range b {
		if c == '\n' {
			n++
		}
	}
	return n
}

// 1000 directories of 1000 files: a million entries, past IndexMaxBytes.
func BenchmarkIndex(b *testing.B) {
	st := bigArea(b, 1000, 1000)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		text, err := Index(st, "board:Big")
		if err != nil {
			b.Fatal(err)
		}
		b.SetBytes(int64(len(text)))
	}
}

// The texts gem.svc makes follow the encoding of the database.
func TestUTF8Texts(t *testing.T) {
	st, err := storage.Open(storage.Options{Dir: filepath.Join(t.TempDir(), "gem.pebble"), NoSync: true, NoReaper: true, Encoding: storage.EncodingUTF8})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.CreateRoot("board:U"); err != nil {
		t.Fatal(err)
	}
	text, err := Index(st, "board:U")
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.Valid(text) || !strings.Contains(string(text), "精華區主題") {
		t.Errorf("index %q", text)
	}
	var h storage.Header
	setIndexHeader(st, &h, map[string]bool{})
	if string(h.Title()) != "◎ 精華區目錄索引" || h.Owner() != "自動更新" {
		t.Errorf("index entry %q %q", h.Title(), h.Owner())
	}
	post := hdr("M.1.A", "標題")
	if d := digestItemHeader(st, &post, "M.1.A"); string(d.Title()) != "◇ 標題" {
		t.Errorf("digest item %q", d.Title())
	}
	if d := digestDirHeader(st, time.Now()); string(d.Title()) != "◆ [文摘]" {
		t.Errorf("digest dir %q", d.Title())
	}
}
