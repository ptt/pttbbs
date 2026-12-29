// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

// Backups are Pebble checkpoints of core/ in <Dir>/backup/<name>, made by
// the running person.svc (BACKUP); person.ctl daily-backup adds the table
// of legacy slots (LegacySlotsFile), copies and prunes them. sessions/ is
// never backed up.

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/cockroachdb/pebble"
)

// LegacySlotsFile is the name of the table of legacy slots in a backup.
const LegacySlotsFile = "legacy_slots"

// SlotTable is the table of legacy slots (from 1).
type SlotTable interface {
	Len() int
	PersonIn(slot int) (id uint32, ok bool)
}

// Report is what VerifyBackup found.
type Report struct {
	Persons, Accounts, Anonymous, Legacy, Deleted int
	Records, Names                                int // 'l' and 'n'
	NextID                                        uint32
	Slots                                         int // -1: no table of legacy slots
	Bytes                                         int64
	Problems                                      []string // at most maxProblems
	NProblems                                     int
}

const maxProblems = 20

func (r *Report) problem(format string, args ...any) {
	if r.NProblems++; len(r.Problems) < maxProblems {
		r.Problems = append(r.Problems, fmt.Sprintf(format, args...))
	}
}

// OK tells whether no problem was found.
func (r *Report) OK() bool { return r.NProblems == 0 }

const deletedBit = 0x80

// backupPersons are the persons of a backup by ID, for the checks.
type backupPersons struct {
	ids  []uint32 // sorted
	kind []uint8  // Kind | deletedBit
	name []uint32 // fnv32a(lower(name))
}

func nameHash(name string) uint32 {
	h := fnv.New32a()
	h.Write([]byte(strings.ToLower(name)))
	return h.Sum32()
}

func (bp *backupPersons) find(id uint32) int {
	i := sort.Search(len(bp.ids), func(i int) bool { return bp.ids[i] >= id })
	if i < len(bp.ids) && bp.ids[i] == id {
		return i
	}
	return -1
}

// VerifyBackup opens a backup read only (without person.svc) and checks
// that the persons decode and that the indexes, records and the table of
// legacy slots point at persons of the right kind.
//
// readSlots reads that table; nil if there is none.
func VerifyBackup(dir string, readSlots func(path string) (SlotTable, error)) (*Report, error) {
	if _, err := os.Stat(filepath.Join(dir, "CURRENT")); err != nil {
		return nil, fmt.Errorf("%s: not a database: %w", dir, err)
	}
	db, err := pebble.Open(dir, &pebble.Options{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rep := &Report{Slots: -1}
	var bp backupPersons
	maxID := uint32(0)

	// Pass 1: the persons ('p' sorts after the indexes).
	it, err := db.NewIter(&pebble.IterOptions{LowerBound: []byte{'p'}, UpperBound: []byte{'q'}})
	if err != nil {
		return nil, err
	}
	for it.First(); it.Valid(); it.Next() {
		k, v := it.Key(), it.Value()
		if len(k) == 6 {
			continue // per-account sub-row checked in pass 2
		}
		var p Person
		if len(k) != 5 {
			rep.problem("bad person key %x", k)
			continue
		}
		id := binary.BigEndian.Uint32(k[1:])
		if err := json.Unmarshal(v, &p); err != nil || p.ID != id || p.Name == "" || p.Kind > KindLegacy {
			rep.problem("person %d: bad (%v) %q", id, err, v)
			continue
		}
		rep.Persons++
		kind := uint8(p.Kind)
		if p.Deleted != 0 {
			rep.Deleted++
			kind |= deletedBit
		}
		switch p.Kind {
		case KindAccount:
			rep.Accounts++
		case KindAnonymous:
			rep.Anonymous++
		case KindLegacy:
			rep.Legacy++
		}
		bp.ids = append(bp.ids, id)
		bp.kind = append(bp.kind, kind)
		bp.name = append(bp.name, nameHash(p.Name))
		maxID = id
	}
	if err := it.Close(); err != nil {
		return rep, err
	}

	// Pass 2: everything, against the persons.
	it, err = db.NewIter(nil)
	if err != nil {
		return nil, err
	}
	defer it.Close()
	sawLayout, sawNext := false, false
	for it.First(); it.Valid(); it.Next() {
		k, v := it.Key(), it.Value()
		rep.Bytes += int64(len(k) + len(v))
		switch k[0] {
		case 'v':
			sawLayout = true
			if len(k) != 1 || len(v) != 4 || binary.LittleEndian.Uint32(v) != layout {
				rep.problem("layout %x, not %d", v, layout)
			}
		case 's':
			sawNext = true
			if len(k) != 1 || len(v) != 4 {
				rep.problem("bad next ID %x", v)
				continue
			}
			rep.NextID = binary.BigEndian.Uint32(v)
			if rep.NextID <= maxID {
				rep.problem("next ID %d, but person %d exists", rep.NextID, maxID)
			}
		case 'n', 'a', 'g':
			want := map[byte]Kind{'n': KindAccount, 'a': KindAnonymous, 'g': KindLegacy}[k[0]]
			if k[0] == 'n' {
				rep.Names++
			}
			i := -1
			if len(v) == 4 {
				i = bp.find(binary.BigEndian.Uint32(v))
			}
			switch {
			case i < 0:
				rep.problem("%q: no person %x", k, v)
			case Kind(bp.kind[i]&^deletedBit) != want:
				rep.problem("%q: person %d of kind %d", k, bp.ids[i], bp.kind[i]&^deletedBit)
			case k[0] == 'n' && bp.kind[i]&deletedBit != 0:
				rep.problem("%q: person %d deleted", k, bp.ids[i])
			case k[0] != 'a' && bp.name[i] != nameHash(string(k[1:])):
				rep.problem("%q: person %d has another name", k, bp.ids[i])
			}
		case 'p':
			if len(k) == 6 {
				rep.Records++
				id := binary.BigEndian.Uint32(k[1:5])
				if i := bp.find(id); i < 0 || Kind(bp.kind[i]&^deletedBit) != KindAccount {
					rep.problem("account row %x: not of an account", k)
				}
			}
		case 'l':
			rep.problem("unexpected legacy local_user key %x in layout %d", k, layout)
		}
	}
	if err := it.Error(); err != nil {
		return rep, err
	}
	if !sawLayout && rep.Persons > 0 {
		rep.problem("no layout")
	}
	if !sawNext && rep.Persons > 0 {
		rep.problem("no next ID")
	}

	t, err := readSlots(filepath.Join(dir, LegacySlotsFile))
	if err != nil {
		rep.problem("%v", err)
	} else if t != nil {
		rep.Slots = t.Len()
		for slot := 1; slot <= t.Len(); slot++ {
			person, ok := t.PersonIn(slot)
			if !ok {
				continue
			}
			if i := bp.find(person); i < 0 || Kind(bp.kind[i]&^deletedBit) != KindAccount {
				rep.problem("legacy slot %d: person %d is not an account", slot, person)
			}
		}
	}
	return rep, nil
}

// HistoryReport is what VerifyHistoryBackup found.
type HistoryReport struct {
	RegForms, Emails, Registrations int
	Bytes                           int64
	Problems                        []string
	NProblems                       int
}

func (r *HistoryReport) OK() bool { return r.NProblems == 0 }

func (r *HistoryReport) problem(format string, args ...any) {
	if r.NProblems++; len(r.Problems) < maxProblems {
		r.Problems = append(r.Problems, fmt.Sprintf(format, args...))
	}
}

// VerifyHistoryBackup opens a history/ checkpoint read only and checks its entries.
func VerifyHistoryBackup(dir string) (*HistoryReport, error) {
	if _, err := os.Stat(filepath.Join(dir, "CURRENT")); err != nil {
		return nil, fmt.Errorf("%s: not a database: %w", dir, err)
	}
	db, err := pebble.Open(dir, &pebble.Options{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rep := &HistoryReport{}
	it, err := db.NewIter(nil)
	if err != nil {
		return nil, err
	}
	defer it.Close()
	for it.First(); it.Valid(); it.Next() {
		k, v := it.Key(), it.Value()
		rep.Bytes += int64(len(k) + len(v))
		if len(k) < 17 {
			rep.problem("bad history key %x", k)
			continue
		}
		switch k[0] {
		case 'h':
			var e RegFormEvent
			if err := json.Unmarshal(v, &e); err != nil {
				rep.problem("regform event %x: %v", k, err)
			} else {
				rep.RegForms++
			}
		case 'q':
			var e EmailEvent
			if err := json.Unmarshal(v, &e); err != nil {
				rep.problem("email event %x: %v", k, err)
			} else {
				rep.Emails++
			}
		case 'j':
			var e RegEvent
			if err := json.Unmarshal(v, &e); err != nil {
				rep.problem("reg event %x: %v", k, err)
			} else {
				rep.Registrations++
			}
		default:
			rep.problem("unexpected history prefix %q", k[0])
		}
	}
	return rep, it.Error()
}
