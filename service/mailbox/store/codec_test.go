// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package store

import (
	"encoding/binary"
	"os"
	"strings"
	"testing"

	"github.com/cockroachdb/pebble"
	"pttbbs/big5uao"
)

func TestUTF8(t *testing.T) {
	e := newEnv(t)
	big5 := func(s string) []byte { return big5uao.Encode(s) }

	// A home of Big5 files: taken in UTF-8, the files left as they are.
	h := named("M.1600000000.A.001", "alice", 0, 0)
	h.SetTitle(big5("\u6a19\u984c"))
	writeHome(t, e, "Bob", map[string]string{"M.1600000000.A.001": string(big5("\u4e2d\u6587 x"))}, []Header{h})
	if _, _, err := e.s.Import("Bob", false, false); err != nil {
		t.Fatal(err)
	}
	_, ms, _ := e.s.List("Bob", false, false, 0, 0)
	m := ms[0]
	if m.Title != "\u6a19\u984c" || m.FileSize != 6 || m.Size != len64("\u4e2d\u6587 x") {
		t.Fatalf("imported %+v", m)
	}
	if _, data, _ := e.s.Get("Bob", m.Filename()); string(data) != "\u4e2d\u6587 x" {
		t.Errorf("content %q", data)
	}
	// Written back in Big5 when the file is gone; .DIR in Big5 too.
	os.Remove(e.cache.Path("Bob", m.Filename()))
	if _, restored, err := e.s.Render("Bob"); err != nil || restored != 1 {
		t.Fatalf("render: %v %d", err, restored)
	}
	if got := fileContent(t, e.cache.Path("Bob", m.Filename())); got != string(big5("\u4e2d\u6587 x")) {
		t.Errorf("file %q", got)
	}
	if hs, _ := e.cache.ReadDir("Bob"); string(hs[0].Title()) != string(big5("\u6a19\u984c")) {
		t.Errorf(".DIR title %q", hs[0].Title())
	}

	// What Big5 lacks stays in the database, '?' in the home.
	m2, err := e.s.Create(CreateRequest{Mailbox: "Bob", Owner: "ming.", Title: "hi \U0001F600",
		Content: []byte("smile \U0001F600")})
	if err != nil {
		t.Fatal(err)
	}
	if got := fileContent(t, e.cache.Path("Bob", m2.Filename())); got != "smile ?" {
		t.Errorf("file %q", got)
	}
	if _, data, _ := e.s.Get("Bob", m2.Filename()); string(data) != "smile \U0001F600" {
		t.Errorf("content %q", data)
	}
	if hd := m2.Header(e.s.Codec()); string(hd.Title()) != "hi ?" || m2.Title != "hi \U0001F600" {
		t.Errorf("title %q %q", hd.Title(), m2.Title)
	}
	e.verify(t)
}

func len64(s string) uint64 { return uint64(len(s)) }

func TestTextOut(t *testing.T) {
	var c Codec
	if got := c.TextOut("\u4e2d\u6587\u5b57", 5); len(got) != 4 {
		t.Errorf("Big5 cut %q", got)
	}
	if got := (Codec{MBUTF8: true}).TextOut("\u4e2d\u6587", 5); string(got) != "\u4e2d" {
		t.Errorf("UTF-8 cut %q", got)
	}
	if got := c.ContentIn([]byte("a\x1b[1;31mb")); !strings.Contains(string(got), "\x1b[1;31m") {
		t.Errorf("colors %q", got)
	}
}

func TestStats(t *testing.T) {
	e := newEnv(t)
	a := e.create(t, "Bob", "a", "12345")
	e.create(t, "Bob", "b", "123")
	st, _ := e.s.Stat("bob")
	if st != (Stats{Mails: 2, Unread: 2, Bytes: 8}) {
		t.Errorf("stat %+v", st)
	}
	e.s.MarkRead("Bob", a.Filename(), true)
	e.s.Delete("Bob", "bob", []string{a.Filename()})
	if st, _ = e.s.Stat("Bob"); st != (Stats{Mails: 1, Unread: 1, Bytes: 3, Trash: 1}) {
		t.Errorf("stat %+v", st)
	}
	e.s.Drop("Bob")
	if st, _ = e.s.Stat("Bob"); st != (Stats{}) {
		t.Errorf("stat after drop %+v", st)
	}
	// Verify tells wrong counts, and fixes them.
	e.create(t, "Carol", "c", "x")
	e.s.db.Set(statsKey("carol"), Stats{Mails: 9}.encode(), pebble.Sync)
	if rep, _ := e.s.Verify(false); rep.OK {
		t.Error("wrong counts not told")
	}
	e.s.Verify(true)
	e.verify(t)
}

func TestLayout1(t *testing.T) {
	e := newEnv(t)
	dir := e.s.opts.Dir
	e.s.db.Set(keyVersion, binary.AppendUvarint(nil, 1), pebble.Sync)
	e.s.Close()
	if s, err := Open(Options{Dir: dir, Cache: e.cache}); err == nil || !strings.Contains(err.Error(), "import-all") {
		if s != nil {
			s.Close()
		}
		t.Errorf("layout 1 opened: %v", err)
	}
}
