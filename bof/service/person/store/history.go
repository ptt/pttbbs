// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

// Audit history in $BBSHOME/db/person.db/history/, separate from core/ so
// writes or corruption here never block logins or registrations:
//
//	'h' id(u32 BE) time(u64 BE) seq(u32 BE) -> RegFormEvent (JSON)
//	'q' id(u32 BE) time(u64 BE) seq(u32 BE) -> EmailEvent (JSON)
//	'j' id(u32 BE) time(u64 BE) seq(u32 BE) -> RegEvent (JSON)

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/cockroachdb/pebble"
)

const (
	historyCacheMB      = 32
	historyMemTableSize = 8 << 20
)

// ErrHistoryUnavailable is returned when history/ could not be opened.
var ErrHistoryUnavailable = errors.New("bbs_history_unavailable")

// History holds append-only audit logs in person.db/history/.
type History struct {
	db *pebble.DB
	mu sync.Mutex
}

// OpenHistory opens history/ in dir.
func OpenHistory(dir string) (*History, error) {
	db, err := openPebble(filepath.Join(dir, "history"), historyCacheMB, historyMemTableSize, 0)
	if err != nil {
		return nil, err
	}
	return &History{db: db}, nil
}

func (h *History) Close() error { return h.db.Close() }

// Checkpoint makes a consistent copy of history/ in dest.
func (h *History) Checkpoint(dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		return err
	}
	return h.db.Checkpoint(dest, pebble.WithFlushedWAL())
}

func (h *History) Metrics() string { return h.db.Metrics().String() }

func (h *History) PutRegFormEvent(personID uint32, e RegFormEvent) error {
	k := u32(u64(idKey('h', personID), uint64(e.Time)), regFormHistSeq.Add(1))
	v, _ := json.Marshal(e)
	return h.db.Set(k, v, pebble.Sync)
}

func (h *History) RegFormHistory(id uint32) ([]RegFormEvent, error) {
	prefix := idKey('h', id)
	it, err := h.db.NewIter(&pebble.IterOptions{LowerBound: prefix, UpperBound: idKey('h', id+1)})
	if err != nil {
		return nil, err
	}
	defer it.Close()
	var out []RegFormEvent
	for it.First(); it.Valid(); it.Next() {
		var e RegFormEvent
		if json.Unmarshal(it.Value(), &e) == nil {
			out = append(out, e)
		}
	}
	return out, it.Error()
}

func (h *History) ScanRegFormHistory(fn func(personID uint32, e RegFormEvent) bool) error {
	it, err := h.db.NewIter(&pebble.IterOptions{LowerBound: []byte{'h'}, UpperBound: []byte{'i'}})
	if err != nil {
		return err
	}
	defer it.Close()
	for it.First(); it.Valid(); it.Next() {
		k := it.Key()
		if len(k) < 5 {
			continue
		}
		pid := binary.BigEndian.Uint32(k[1:5])
		var e RegFormEvent
		if json.Unmarshal(it.Value(), &e) != nil {
			continue
		}
		if !fn(pid, e) {
			break
		}
	}
	return it.Error()
}

func (h *History) ImportRegFormEvent(id uint32, e RegFormEvent, since int64) (string, error) {
	const slack = 5
	h.mu.Lock()
	defer h.mu.Unlock()
	foreign := e.Time < since
	b := h.db.NewBatch()
	defer b.Close()
	it, err := h.db.NewIter(&pebble.IterOptions{
		LowerBound: u64(idKey('h', id), uint64(max(e.Time-slack, 0))),
		UpperBound: u64(idKey('h', id), uint64(e.Time+slack+1)),
	})
	if err != nil {
		return "", err
	}
	defer it.Close()
	for it.First(); it.Valid(); it.Next() {
		var o RegFormEvent
		if json.Unmarshal(it.Value(), &o) != nil ||
			o.Realname != e.Realname || o.Career != e.Career || o.Address != e.Address {
			continue
		}
		if o.AppID != 0 {
			if o.Action == e.Action && !foreign {
				return RegFormEventDup, nil
			}
			continue
		}
		if o.Time != e.Time {
			continue
		}
		k := append([]byte(nil), it.Key()...)
		if foreign {
			b.Delete(k, nil)
			return RegFormEventSkipped, b.Commit(pebble.NoSync)
		}
		if o == e {
			return RegFormEventDup, nil
		}
		if o.Action == "import" || (o.Action == e.Action && o.AdminID == 0) {
			v, _ := json.Marshal(e)
			b.Set(k, v, nil)
			return RegFormEventUpdated, b.Commit(pebble.NoSync)
		}
	}
	if err := it.Error(); err != nil {
		return "", err
	}
	if foreign {
		return RegFormEventSkipped, nil
	}
	k := u32(u64(idKey('h', id), uint64(e.Time)), regFormHistSeq.Add(1))
	v, _ := json.Marshal(e)
	b.Set(k, v, nil)
	return RegFormEventAdded, b.Commit(pebble.NoSync)
}

func (h *History) PutEmailEvent(id uint32, e EmailEvent) error {
	k := u32(u64(idKey('q', id), uint64(e.Time)), emailEvtSeq.Add(1))
	v, _ := json.Marshal(e)
	return h.db.Set(k, v, pebble.Sync)
}

func (h *History) EmailEvents(id uint32) ([]EmailEvent, error) {
	prefix := idKey('q', id)
	it, err := h.db.NewIter(&pebble.IterOptions{LowerBound: prefix, UpperBound: idKey('q', id+1)})
	if err != nil {
		return nil, err
	}
	defer it.Close()
	var out []EmailEvent
	for it.First(); it.Valid(); it.Next() {
		var e EmailEvent
		if len(it.Key()) == len(prefix)+12 && json.Unmarshal(it.Value(), &e) == nil {
			out = append(out, e)
		}
	}
	return out, it.Error()
}

func (h *History) PutRegEvent(id uint32, e RegEvent, syncWrite bool) error {
	k := u32(u64(idKey('j', id), uint64(e.Time)), regSeq.Add(1))
	v, _ := json.Marshal(e)
	wo := pebble.NoSync
	if syncWrite {
		wo = pebble.Sync
	}
	return h.db.Set(k, v, wo)
}

func (h *History) RegEvents(id uint32) ([]RegEvent, error) {
	prefix := idKey('j', id)
	it, err := h.db.NewIter(&pebble.IterOptions{LowerBound: prefix, UpperBound: idKey('j', id+1)})
	if err != nil {
		return nil, err
	}
	defer it.Close()
	var out []RegEvent
	for it.First(); it.Valid(); it.Next() {
		var e RegEvent
		if len(it.Key()) == len(prefix)+12 && json.Unmarshal(it.Value(), &e) == nil {
			if e.Time == 0 {
				e.Time = int64(binary.BigEndian.Uint64(it.Key()[len(prefix):]))
			}
			out = append(out, e)
		}
	}
	return out, it.Error()
}

// PurgePerson deletes all audit history entries of person id.
func (h *History) PurgePerson(id uint32) error {
	b := h.db.NewBatch()
	defer b.Close()
	for _, p := range []byte{'h', 'q', 'j'} {
		b.DeleteRange(idKey(p, id), idKey(p, id+1), nil)
	}
	return b.Commit(pebble.Sync)
}

// Flush syncs unsynced history writes (e.g. imports).
func (h *History) Flush() error { return h.db.LogData(nil, pebble.Sync) }
