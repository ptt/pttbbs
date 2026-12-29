// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"strings"
	"testing"

	"bof-site/service/gem/internal/cgem"
	"bof/service/gem/storage"
)

// The C client (common/bbs/gem.c) speaks UTF-8 to the daemon and gives
// mbbsd the BBS encodings (Big5-UAO here).
func TestCClient(t *testing.T) {
	c, _, st := startStore(t, storage.Limits{})
	cgem.SetSocket(c.Socket)
	if _, err := c.Simple("CREATE_ROOT board:Test"); err != nil {
		t.Fatal(err)
	}
	title := "\xbc\xd0\xc3D \xff"             // a title in Big5 and a bad byte
	body := []byte("\xa4\xa4\xa4\xe5\n\x80x") // Big5 and a bad byte
	e, err := cgem.AddFile("board:Test", "M.1.A", "alice", title, body)
	if err != nil {
		t.Fatal(err)
	}
	if e.Name != "M.1.A" || e.Owner != "alice" || e.Title != title || e.Kind != int(storage.KindFile) {
		t.Fatalf("added %+v", e)
	}
	k, _, err := st.Stat("board:Test", nil, -1, "M.1.A")
	if err != nil || k.Meta.Title != "標題 \U000F00FF" {
		t.Fatalf("kept %+v %v", k.Meta, err)
	}
	if got, err := cgem.Get("board:Test", "M.1.A"); err != nil || string(got) != string(body) {
		t.Fatalf("get %q %v", got, err)
	}
	if err := cgem.Put("board:Test", "M.1.A", []byte("\xa4\xa4")); err != nil {
		t.Fatal(err)
	}
	if got, _ := cgem.Get("board:Test", "M.1.A"); string(got) != "\xa4\xa4" {
		t.Fatalf("put then get %q", got)
	}

	// A title longer than fileheader_t is cut as mbbsd shows it, and kept
	// whole when mbbsd sets another field.
	long := strings.Repeat("長", 40)
	if _, err := st.SetHeader(storage.Ref{Root: "board:Test", Index: -1, Name: "M.1.A"},
		func(m *storage.Meta) error { m.Title = long; return nil }); err != nil {
		t.Fatal(err)
	}
	es, err := cgem.List("board:Test")
	if err != nil || len(es) != 1 || len(es[0].Title) != 64 {
		t.Fatalf("list %+v %v", es, err)
	}
	es[0].Filemode = storage.FileHide
	if _, err := cgem.SetHeader("board:Test", es[0]); err != nil {
		t.Fatal(err)
	}
	if k, _, _ := st.Stat("board:Test", nil, -1, "M.1.A"); k.Meta.Title != long || k.Meta.Filemode != storage.FileHide {
		t.Fatalf("kept %q %x", k.Meta.Title, k.Meta.Filemode)
	}
}
