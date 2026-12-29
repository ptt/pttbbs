// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package legacyslots is the frozen table of the slots of .PASSWDS, which
// person.svc writes once when it imports an older site: which person each
// slot held then, and its firstlogin. Only the converters of old stored
// values (which name an account by slot) read it.
//
// Layout of $BBSHOME/db/person.db/legacy_slots (little endian):
//
//	"PTTSLOTS" | version u32 (1) | count u32 | count x (person_id u32,
//	firstlogin u32), for slots 1..count (person_id 0: empty)
//
// common/bbs/legacy_slots.c reads it too. Next to it, legacy_slots.history
// has the other holders a slot had, as person.db of layout 4 kept them
// (the deleted accounts whose slot was reused):
//
//	"PTTSLOTH" | version u32 (1) | count u32 | count x (slot u32,
//	firstlogin u32, person_id u32), by slot then firstlogin
package legacyslots

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"sync"

	"bof/siteapi"
)

const (
	magic   = "PTTSLOTS"
	version = 1
	header  = 16
	// HistorySuffix names the history of path (path + HistorySuffix).
	HistorySuffix = ".history"
	histMagic     = "PTTSLOTH"
)

// Path is where the table of a BBS is.
func Path(bbsHome string) string {
	return filepath.Join(bbsHome, "db", "person.db", "legacy_slots")
}

// Entry is what a slot held.
type Entry = siteapi.LegacySlot

// Write writes the table (entries[i] is slot i+1) at path, whole or not
// at all.
func Write(path string, entries []Entry) error {
	return writeFile(path, magic, len(entries), func(i int, b []byte) []byte {
		b = binary.LittleEndian.AppendUint32(b, entries[i].PersonID)
		return binary.LittleEndian.AppendUint32(b, entries[i].Firstlogin)
	})
}

// Holder is a holder of a slot, other than the one the table has.
type Holder = siteapi.LegacySlotHolder

// WriteAll is Write and WriteHistory; without others, there is no history.
func WriteAll(path string, entries []Entry, others []Holder) error {
	if err := Write(path, entries); err != nil {
		return err
	}
	if len(others) > 0 {
		return WriteHistory(path, others)
	}
	if err := os.Remove(path + HistorySuffix); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// WriteHistory writes the other holders h of the slots of the table at
// path, whole or not at all.
func WriteHistory(path string, h []Holder) error {
	h = slices.Clone(h)
	slices.SortFunc(h, cmpHolder)
	return writeFile(path+HistorySuffix, histMagic, len(h), func(i int, b []byte) []byte {
		b = binary.LittleEndian.AppendUint32(b, uint32(h[i].Slot))
		b = binary.LittleEndian.AppendUint32(b, h[i].Firstlogin)
		return binary.LittleEndian.AppendUint32(b, h[i].PersonID)
	})
}

func cmpHolder(a, b Holder) int {
	if a.Slot != b.Slot {
		return a.Slot - b.Slot
	}
	return int(int64(a.Firstlogin) - int64(b.Firstlogin))
}

func writeFile(path, mag string, n int, entry func(i int, b []byte) []byte) error {
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	w := bufio.NewWriter(f)
	b := make([]byte, header, header+12)
	copy(b, mag)
	binary.LittleEndian.PutUint32(b[8:], version)
	binary.LittleEndian.PutUint32(b[12:], uint32(n))
	w.Write(b)
	for i := 0; i < n; i++ {
		w.Write(entry(i, b[:0]))
	}
	if err := w.Flush(); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Table is a table read into memory.
type Table struct {
	e []Entry
	h []Holder // the history, by slot then firstlogin

	once sync.Once
	rev  []uint64 // person_id<<32 | slot, sorted
}

// Load reads the table at path; an error wrapping os.ErrNotExist if there
// is none (a site made after the slots).
func Load(path string) (*Table, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(b) < header || string(b[:8]) != magic {
		return nil, fmt.Errorf("%s: not a table of slots", path)
	}
	if v := binary.LittleEndian.Uint32(b[8:]); v != version {
		return nil, fmt.Errorf("%s: version %d", path, v)
	}
	n := int(binary.LittleEndian.Uint32(b[12:]))
	if len(b) != header+8*n {
		return nil, fmt.Errorf("%s: %d bytes for %d slots", path, len(b), n)
	}
	t := &Table{e: make([]Entry, n)}
	for i := range t.e {
		o := header + 8*i
		t.e[i] = Entry{PersonID: binary.LittleEndian.Uint32(b[o:]), Firstlogin: binary.LittleEndian.Uint32(b[o+4:])}
	}
	if t.h, err = loadHistory(path + HistorySuffix); err != nil {
		return nil, err
	}
	return t, nil
}

func loadHistory(path string) ([]Holder, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(b) < header || string(b[:8]) != histMagic || binary.LittleEndian.Uint32(b[8:]) != version {
		return nil, fmt.Errorf("%s: not a history of slots", path)
	}
	n := int(binary.LittleEndian.Uint32(b[12:]))
	if len(b) != header+12*n {
		return nil, fmt.Errorf("%s: %d bytes for %d holders", path, len(b), n)
	}
	h := make([]Holder, n)
	le := binary.LittleEndian
	for i := range h {
		o := header + 12*i
		h[i] = Holder{Slot: int(le.Uint32(b[o:])),
			LegacySlot: Entry{PersonID: le.Uint32(b[o+8:]), Firstlogin: le.Uint32(b[o+4:])}}
	}
	slices.SortFunc(h, cmpHolder)
	return h, nil
}

// History is the number of other holders kept.
func (t *Table) History() int {
	if t == nil {
		return 0
	}
	return len(t.h)
}

// others are the other holders of slot, oldest first.
func (t *Table) others(slot int) []Holder {
	i := sort.Search(len(t.h), func(i int) bool { return t.h[i].Slot >= slot })
	j := i
	for j < len(t.h) && t.h[j].Slot == slot {
		j++
	}
	return t.h[i:j]
}

// LoadIfAny is Load, with nil (and no error) if there is no table.
func LoadIfAny(path string) (*Table, error) {
	t, err := Load(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return t, err
}

// Len is the number of slots.
func (t *Table) Len() int {
	if t == nil {
		return 0
	}
	return len(t.e)
}

// At is what slot held.
func (t *Table) At(slot int) (Entry, bool) {
	if t == nil || slot < 1 || slot > len(t.e) || t.e[slot-1].PersonID == 0 {
		return Entry{}, false
	}
	return t.e[slot-1], true
}

// PersonIn is the person slot held.
func (t *Table) PersonIn(slot int) (uint32, bool) {
	e, ok := t.At(slot)
	return e.PersonID, ok
}

// Person is the person of the account made in slot at firstlogin (an old
// user_t); firstlogin 0 takes whoever held the slot.
func (t *Table) Person(slot int, firstlogin uint32) (uint32, bool) {
	e, ok := t.At(slot)
	if ok && (firstlogin == 0 || e.Firstlogin == firstlogin) {
		return e.PersonID, true
	}
	if t == nil || firstlogin == 0 {
		return 0, false
	}
	for _, h := range t.others(slot) {
		if h.Firstlogin == firstlogin && h.PersonID != 0 {
			return h.PersonID, true
		}
	}
	return 0, false
}

// PersonAt is the person of the account in slot at time at (what keeps
// only the slot): the one it held, if made by then.
func (t *Table) PersonAt(slot int, at int64) (uint32, bool) {
	e, ok := t.At(slot)
	if ok = ok && int64(e.Firstlogin) <= at; t == nil {
		return 0, false
	}
	// The last made there by then (the history has the older holders).
	for _, h := range t.others(slot) {
		if h.PersonID != 0 && int64(h.Firstlogin) <= at && (!ok || h.Firstlogin > e.Firstlogin) {
			e, ok = h.LegacySlot, true
		}
	}
	if !ok {
		return 0, false
	}
	return e.PersonID, true
}

// Slot is the slot person id held, and its firstlogin.
func (t *Table) Slot(id uint32) (int, uint32, bool) {
	if t == nil || id == 0 {
		return 0, 0, false
	}
	t.once.Do(func() {
		t.rev = make([]uint64, 0, len(t.e))
		for i, e := range t.e {
			if e.PersonID != 0 {
				t.rev = append(t.rev, uint64(e.PersonID)<<32|uint64(i+1))
			}
		}
		sort.Slice(t.rev, func(i, j int) bool { return t.rev[i] < t.rev[j] })
	})
	k := sort.Search(len(t.rev), func(i int) bool { return t.rev[i]>>32 >= uint64(id) })
	if k == len(t.rev) || uint32(t.rev[k]>>32) != id {
		return 0, 0, false
	}
	slot := int(uint32(t.rev[k]))
	return slot, t.e[slot-1].Firstlogin, true
}
