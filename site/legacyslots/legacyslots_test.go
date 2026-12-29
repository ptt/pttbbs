// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package legacyslots

import (
	"path/filepath"
	"testing"
)

func TestTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy_slots")
	if tb, err := LoadIfAny(path); tb != nil || err != nil {
		t.Fatalf("none: %v %v", tb, err)
	}
	if err := Write(path, []Entry{{7, 100}, {}, {3, 300}}); err != nil {
		t.Fatal(err)
	}
	tb, err := Load(path)
	if err != nil || tb.Len() != 3 {
		t.Fatalf("load %v %v", tb, err)
	}
	if id, ok := tb.Person(1, 100); !ok || id != 7 {
		t.Errorf("person %d %v", id, ok)
	}
	if _, ok := tb.Person(1, 101); ok {
		t.Error("another firstlogin")
	}
	if id, ok := tb.Person(3, 0); !ok || id != 3 {
		t.Errorf("any firstlogin %d", id)
	}
	if _, ok := tb.Person(2, 0); ok {
		t.Error("empty slot")
	}
	if _, ok := tb.Person(4, 0); ok {
		t.Error("past the end")
	}
	if _, ok := tb.PersonAt(3, 299); ok {
		t.Error("made later")
	}
	if id, ok := tb.PersonAt(3, 300); !ok || id != 3 {
		t.Errorf("at %d", id)
	}
	if slot, fl, ok := tb.Slot(7); !ok || slot != 1 || fl != 100 {
		t.Errorf("slot %d %d %v", slot, fl, ok)
	}
	if _, _, ok := tb.Slot(8); ok {
		t.Error("slot of none")
	}
}

func TestHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy_slots")
	if err := Write(path, []Entry{{9, 500}}); err != nil {
		t.Fatal(err)
	}
	// Slot 1 was #4's, then #6's (both deleted), then #9's.
	if err := WriteHistory(path, []Holder{{1, Entry{6, 300}}, {1, Entry{4, 100}}}); err != nil {
		t.Fatal(err)
	}
	tb, err := Load(path)
	if err != nil || tb.History() != 2 {
		t.Fatalf("load %v %v", tb, err)
	}
	for _, c := range []struct {
		fl   uint32
		want uint32
	}{{100, 4}, {300, 6}, {500, 9}, {0, 9}, {200, 0}} {
		if id, _ := tb.Person(1, c.fl); id != c.want {
			t.Errorf("person of firstlogin %d: %d, want %d", c.fl, id, c.want)
		}
	}
	for _, c := range []struct {
		at   int64
		want uint32
	}{{99, 0}, {100, 4}, {299, 4}, {300, 6}, {499, 6}, {500, 9}} {
		if id, _ := tb.PersonAt(1, c.at); id != c.want {
			t.Errorf("person at %d: %d, want %d", c.at, id, c.want)
		}
	}
}
