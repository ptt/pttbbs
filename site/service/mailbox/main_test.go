// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"bof-site/fhdr"
	"bof/lib/flags"
	"bof/service/mailbox/store"
)

// TestBBSCache runs the store on the cache of libcmbbs in a temporary
// BBSHOME (no SHM: mails are created read, so nobody is alerted).
func TestBBSCache(t *testing.T) {
	home := t.TempDir()
	wd, _ := os.Getwd()
	if err := os.Chdir(home); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(wd)
	os.MkdirAll(filepath.Join("home", "T"), 0755)

	c := bbsCache{fhdr.Codec{}}
	st, err := store.Open(store.Options{Dir: store.DBPath(filepath.Join(home, "db", "mailbox.db")),
		Cache: c, Codec: c.codec, NoSync: true, Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	req := store.CreateRequest{Mailbox: "Tester", Owner: "Alice", Title: "hello",
		Filemode: flags.PrivateMessageRead, Content: []byte("one")}
	m1, err := st.Create(req)
	if err != nil {
		t.Fatal(err)
	}
	if m1.ListDate() == "" || m1.Published < time.Now().Unix()-60 {
		t.Errorf("stamp: %q %d", m1.ListDate(), m1.Published)
	}
	path := c.Path("Tester", m1.Filename())
	if path != filepath.Join("home", "T", "Tester", m1.Filename()) {
		t.Errorf("path %q", path)
	}
	if b, _ := os.ReadFile(path); string(b) != "one" {
		t.Errorf("file %q", b)
	}
	req.Content = []byte("two")
	m2, err := st.Create(req)
	if err != nil {
		t.Fatal(err)
	}
	names := func() []string {
		hs, err := c.ReadDir("Tester")
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for i := range hs {
			out = append(out, hs[i].File)
		}
		return out
	}
	if n := names(); len(n) != 2 || n[0] != m1.Filename() || n[1] != m2.Filename() {
		t.Fatalf(".DIR = %v", n)
	}
	if _, err := st.Edit("Tester", m1.Filename(), store.EditRequest{Owner: "Alice", Title: "edited",
		Filemode: flags.PrivateMessageRead}); err != nil {
		t.Fatal(err)
	}
	hs, _ := c.ReadDir("Tester")
	if hs[0].Title != "edited" {
		t.Errorf("title %q", hs[0].Title)
	}
	if n, err := st.Delete("Tester", "Tester", []string{m1.Filename()}); err != nil || n != 1 {
		t.Fatalf("delete: %v %d", err, n)
	}
	if n := names(); len(n) != 1 || n[0] != m2.Filename() {
		t.Errorf(".DIR after delete = %v", n)
	}
	if _, err := st.Restore("Tester", m1.Filename()); err != nil {
		t.Fatal(err)
	}
	if n := names(); len(n) != 2 || n[0] != m1.Filename() {
		t.Errorf(".DIR after restore = %v", n)
	}
	os.Remove(path)
	if n, restored, err := st.Render("Tester"); err != nil || n != 2 || restored != 1 {
		t.Errorf("render: %v %d %d", err, n, restored)
	}
	if n, missing, err := st.Import("Tester", true, false); err != nil || n != 2 || missing != 0 {
		t.Errorf("import: %v %d %d", err, n, missing)
	}
	if rep, err := st.Verify(false); err != nil || !rep.OK {
		t.Errorf("verify: %v %+v", err, rep)
	}
}
