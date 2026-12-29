// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"os"
	"path/filepath"
	"testing"

	"bof/siteapi/test"
)

func TestExtractBackup(t *testing.T) {
	e := newEnv(t)
	a := e.create(t, "Bob", "a", "kept")
	b := e.create(t, "Bob", "b", "deleted")
	e.create(t, "Carol", "c", "other")
	if _, err := e.s.Delete("Bob", "Bob", []string{b.Filename()}); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(e.root, "backup", "b1")
	if err := e.s.Checkpoint(dest); err != nil {
		t.Fatal(err)
	}
	st, err := Open(Options{Dir: dest, ReadOnly: true, Codec: sitetest.Big5{}})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	all, err := st.Boxes("")
	if err != nil || len(all) != 2 {
		t.Fatalf("Boxes: %v %+v", err, all)
	}
	bob, err := st.Boxes("bob")
	if err != nil || len(bob) != 1 || bob[0].Mailbox != "Bob" || bob[0].Mails != 1 || bob[0].Trash != 1 {
		t.Fatalf("Boxes(bob): %v %+v", err, bob)
	}

	for _, c := range []struct {
		trash bool
		m     *Mail
		body  string
	}{{false, a, "kept"}, {true, b, "deleted"}} {
		dir := filepath.Join(t.TempDir(), "out")
		n, err := st.Extract("Bob", bob[0].Published, c.trash, dir, writeList)
		if err != nil || n != 1 {
			t.Fatalf("Extract(trash=%v) = %d, %v", c.trash, n, err)
		}
		d, err := os.ReadFile(filepath.Join(dir, "list"))
		if err != nil || string(d) != c.m.File+"\n" {
			t.Errorf("list: %v, %q, want %s", err, d, c.m.File)
		}
		if got, _ := os.ReadFile(filepath.Join(dir, c.m.Filename())); string(got) != c.body {
			t.Errorf("%s = %q, want %q", c.m.Filename(), got, c.body)
		}
	}
	if _, err := st.Extract("Nobody", 0, false, t.TempDir(), writeList); err == nil {
		t.Error("Extract of no mailbox: want an error")
	}
}

// writeList lists the files of rs.
func writeList(dir string, rs []Record) error {
	var b []byte
	for i := range rs {
		b = append(b, rs[i].File+"\n"...)
	}
	return os.WriteFile(filepath.Join(dir, "list"), b, 0644)
}
