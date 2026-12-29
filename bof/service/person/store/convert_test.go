// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"os"
	"path/filepath"
	"testing"

	"bof/siteapi"
)

func TestConvertUTF8(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	put := func(k []byte, v string) { s.db.Set(k, []byte(v), nil) }
	put(idKey('l', 1), "\x01one")
	put(idKey('l', 2), "\x01two")
	put(idKey('l', 9), "\x01two")
	put(idKey('p', 1), `{"id":1,"name":"a","bbs_kind":0,"published":5}`)
	// Layout 5: each byte of the Big5 as a rune.
	put(idKey('p', 3), `{"id":3,"name":"c","bbs_kind":0,"published":5,"deleted":6,"bbs_deletion":{"kind":"KILL","reason":"`+"\u00a6r"+`"}}`)
	put(idKey('r', 2), `{"email":"b@c","bbs_realname":"`+"\u00a6r\u00ff"+`","bbs_ua_version":7}`)
	put(idKey('o', 2), `{"display_name":"\u001b[1;31m`+"\u00a6"+`r","show_nsfw":1}`)
	if err := s.setLayout(layoutBig5); err != nil {
		t.Fatal(err)
	}
	parse := func(rec []byte) *Account {
		switch string(rec) {
		case "one":
			return &Account{ID: 1, Registration: Registration{Realname: legacy("\xa6r")},
				Settings: Settings{DisplayName: Text("nick")}}
		case "two": // what the store has counts
			return &Account{ID: 2, Registration: Registration{Realname: Text("old")}}
		}
		return &Account{}
	}
	if _, err := ConvertUTF8(dir, parse); err == nil {
		t.Fatal("converted while open")
	}
	s.Close()
	if _, err := Open(dir); err != ErrLayoutBig5 {
		t.Fatalf("layout 5 opened: %v", err)
	}
	n, err := ConvertUTF8(dir, parse)
	if err != nil || *n != (Converted{Records: 3, Registrations: 2, Settings: 2, Deletions: 1, Keys: 8, Skipped: 1}) {
		t.Fatalf("%+v %v", n, err)
	}
	if _, err := ConvertUTF8(dir, parse); err == nil {
		t.Fatal("converted twice")
	}

	// Stopped between the renames.
	core, tmp := filepath.Join(dir, "core"), filepath.Join(dir, convertDir)
	if err := os.Rename(core, tmp); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir); err == nil {
		t.Fatal("made a new core/")
	}
	if _, err := ConvertUTF8(dir, parse); err != nil {
		t.Fatal(err)
	}
	if s, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	scan, err := s.TextScan(1)
	if err != nil {
		t.Fatal(err)
	}
	defer scan.Close()
	for _, c := range []struct {
		id             uint32
		realname, nick string
	}{{1, "\u5b57", "nick"}, {2, "\u5b57\U000F00FF", "\x1b[1;31m\u5b57"}} {
		for how, texts := range map[string]func(uint32, *Registration, *Settings) error{"get": s.Texts, "scan": scan.Texts} {
			var r Registration
			var st Settings
			if err := texts(c.id, &r, &st); err != nil || string(r.Realname) != c.realname || string(st.DisplayName) != c.nick {
				t.Errorf("%s #%d: %q %q %v", how, c.id, r.Realname, st.DisplayName, err)
			}
		}
	}
	if p, err := s.Get(3); err != nil || string(p.Deletion.Reason) != "\u5b57" {
		t.Errorf("%+v %v", p, err)
	}
	if rec, _ := s.Local(1); string(rec) != "one" {
		t.Errorf("record %q", rec)
	}
}

func legacy(s string) Text {
	t, _ := siteapi.Legacy.EscapeContent([]byte(s))
	return t
}
