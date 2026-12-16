// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"

	"pttbbs/gem/storage"
)

// The wire is Big5 (the zero Codec), the store UTF-8.
func TestEncodingProtocol(t *testing.T) {
	c, _, st := startStore(t, storage.Limits{})
	h := hdr("", "\xbc\xd0\xc3D") // 標題
	h.SetOwner("alice")
	body := []byte("\xa4\xa4\xa4\xe5\n") // 中文
	rec, _, err := c.Add("file", "Test", nil, -1, h, body)
	if err != nil {
		t.Fatal(err)
	}
	name := rec.Header.Filename()
	if !bytes.Equal(rec.Header.Title(), h.Title()) {
		t.Fatalf("record title %q", rec.Header.Title())
	}
	e, _, err := st.Stat("board:Test", nil, -1, name)
	if err != nil || e.Meta.Title != "標題" || e.Meta.Owner != "alice" {
		t.Fatalf("kept %+v %v", e.Meta, err)
	}
	if data, _, _ := st.ReadFile("board:Test", nil, -1, name); string(data) != "中文\n" {
		t.Fatalf("kept %q", data)
	}
	if data, err := c.Get("Test", nil, -1, name); err != nil || !bytes.Equal(data, body) {
		t.Fatalf("GET %q %v", data, err)
	}

	// A title longer than fileheader_t holds stays whole when mbbsd sets
	// another field (it sends the title as cut).
	long := strings.Repeat("長", 40)
	if _, err := st.SetHeader(storage.Ref{Root: "board:Test", Index: -1, Name: name},
		func(m *storage.Meta) error { m.Title = long; return nil }); err != nil {
		t.Fatal(err)
	}
	rec, _, _, err = c.Entry("Test", nil, -1, name)
	if err != nil || len(rec.Header.Title()) != 64 {
		t.Fatalf("entry %q %v", rec.Header.Title(), err)
	}
	h = rec.Header
	h.SetFilemode(storage.FileHide)
	r, err := c.Do(fmt.Sprintf("SET_HEADER Test . -1 %s", name), h[:])
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	if e, _, _ := st.Stat("board:Test", nil, -1, name); e.Meta.Title != long || e.Meta.Filemode != storage.FileHide {
		t.Fatalf("kept %q %x", e.Meta.Title, e.Meta.Filemode)
	}

	// RENDER: the .DIR from the fields.
	r, err = c.Do("RENDER Test .")
	if err != nil {
		t.Fatal(err)
	}
	dir, err := io.ReadAll(io.LimitReader(r.R, r.Int(0)))
	r.Close()
	if err != nil || len(dir) != storage.HeaderSize {
		t.Fatalf(".DIR %d %v", len(dir), err)
	}
	if !bytes.Equal(dir, h[:]) {
		t.Fatalf(".DIR %q\nwant %q", dir, h[:])
	}

	// UTF-8 sent to a Big5 site (as a broken mbbsd once did) is kept as
	// it was sent: escapes for what is not Big5.
	e2, _, err := c.Add("file", "Test", nil, -1, hdr("", "標題"), []byte("中文"))
	if err != nil {
		t.Fatalf("utf8 add: %v", err)
	}
	if data, _ := c.Get("Test", nil, -1, e2.Header.Filename()); string(data) != "中文" {
		t.Fatalf("utf8 content: %q", data)
	}
	if data, _ := c.Get("Test", nil, -1, name); !bytes.Equal(data, body) {
		t.Fatalf("changed: %q", data)
	}
}
