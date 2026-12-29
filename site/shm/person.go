// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package shm

import (
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

// Persons reads the SHM of the persons that person.svc keeps, as the
// readers of bof/client/person_shm.c; it maps it again if made again.
type Persons struct {
	cur   atomic.Pointer[personMap]
	mu    sync.Mutex
	retry time.Time // no new try to map before, under mu
}

// personMap is unmapped once no reader has it (a finalizer): others may be
// reading when it is replaced.
type personMap struct {
	mem               []byte
	capacity, buckets uint32
}

// Person is an account.
type Person struct {
	ID           uint32
	Name         string
	Published    int64
	Perms        uint32
	ShowNSFW     bool
	Badpost      int
	NumLoginDays int
}

func (p *Persons) reader() *personMap {
	m := p.cur.Load()
	if m == nil || load32(m.mem, offPRetired) != 0 {
		if m = p.remap(m); m == nil {
			return nil
		}
	}
	if load32(m.mem, offPReady) == 0 {
		return nil
	}
	return m
}

func (p *Persons) remap(old *personMap) *personMap {
	p.mu.Lock()
	defer p.mu.Unlock()
	if m := p.cur.Load(); m != old {
		return m
	}
	if time.Now().Before(p.retry) {
		return nil
	}
	p.cur.Store(nil)
	m := openPersons(personPath)
	if m == nil {
		p.retry = time.Now().Add(time.Second)
		return nil
	}
	p.cur.Store(m)
	return m
}

func openPersons(path string) *personMap {
	mem, err := mapFile(path, personHeaderSize)
	if err != nil {
		return nil
	}
	m := &personMap{mem, load32(mem, offPCapacity), load32(mem, offPBuckets)}
	need := personHeaderSize + uint64(m.capacity)*personEntrySize + 8*uint64(m.buckets)
	if load32(mem, offPVersion) != personVersion ||
		load32(mem, offPEntrySize) != personEntrySize ||
		load32(mem, offPLayout) != personLayout ||
		le.Uint64(mem[offPSize:]) > uint64(len(mem)) || need > uint64(len(mem)) ||
		m.buckets == 0 || m.buckets&(m.buckets-1) != 0 {
		syscall.Munmap(mem)
		return nil
	}
	runtime.SetFinalizer(m, func(m *personMap) { syscall.Munmap(m.mem) })
	return m
}

// entry copies entry i under its seqlock, by atomic loads so that they
// stay in order.
func (m *personMap) entry(i uint32, e *[personEntrySize / 8]uint64) bool {
	at := unsafe.Pointer(&m.mem[personHeaderSize+int(i)*personEntrySize])
	seq := (*uint32)(unsafe.Add(at, offESeq))
	for try := 0; try < 100; try++ {
		s := atomic.LoadUint32(seq)
		if s&1 != 0 {
			continue
		}
		for w := range e {
			e[w] = atomic.LoadUint64((*uint64)(unsafe.Add(at, 8*w)))
		}
		if atomic.LoadUint32(seq) == s {
			return true
		}
	}
	return false
}

func personOf(e *[personEntrySize / 8]uint64) Person {
	b := unsafe.Slice((*byte)(unsafe.Pointer(e)), personEntrySize)
	return Person{le.Uint32(b[offEID:]), string(cstr(b[offEUserid : offEUserid+personNameLen])),
		int64(le.Uint64(b[offEPublished:])), le.Uint32(b[offEUserlevel:]),
		b[offEShowNSFW] != 0, int(b[offEBadpost]), int(le.Uint32(b[offENumLoginDays:]))}
}

func (m *personMap) find(hash int, h uint32, match func(id uint32, name []byte) bool) (Person, bool) {
	var e [personEntrySize / 8]uint64
	b := unsafe.Slice((*byte)(unsafe.Pointer(&e)), personEntrySize)
	mask := m.buckets - 1
	for n := uint32(0); n < m.buckets; n++ {
		v := load32(m.mem, hash+4*int((h+n)&mask))
		if v == 0 {
			break
		}
		if v == personGone || v > m.capacity || !m.entry(v-1, &e) {
			continue
		}
		id := le.Uint32(b[offEID:])
		if id != 0 && match(id, cstr(b[offEUserid:offEUserid+personNameLen])) {
			return personOf(&e), true
		}
	}
	return Person{}, false
}

// Ready tells whether person.svc has made the SHM.
func (p *Persons) Ready() bool { return p.reader() != nil }

// ByName is the account named name, in any case.
func (p *Persons) ByName(name string) (Person, bool) {
	m := p.reader()
	if m == nil || name == "" {
		return Person{}, false
	}
	defer runtime.KeepAlive(m)
	h := uint32(2166136261) // FNV-1a of the name in lower case
	for i := 0; i < len(name); i++ {
		h = (h ^ uint32(lower(name[i]))) * 16777619
	}
	names := personHeaderSize + int(m.capacity)*personEntrySize
	return m.find(names, h, func(_ uint32, n []byte) bool { return casecmp(name, n) == 0 })
}

// ByID is the account of a person ID.
func (p *Persons) ByID(id uint32) (Person, bool) {
	m := p.reader()
	if m == nil || id == 0 {
		return Person{}, false
	}
	defer runtime.KeepAlive(m)
	ids := personHeaderSize + int(m.capacity)*personEntrySize + 4*int(m.buckets)
	return m.find(ids, id*2654435761, func(i uint32, _ []byte) bool { return i == id })
}

// Each calls fn with every account, in no order, until it returns false.
func (p *Persons) Each(fn func(Person) bool) {
	m := p.reader()
	if m == nil {
		return
	}
	defer runtime.KeepAlive(m)
	var e [personEntrySize / 8]uint64
	for i := uint32(0); i < m.capacity; i++ {
		if !m.entry(i, &e) {
			continue
		}
		if p := personOf(&e); p.ID != 0 && !fn(p) {
			return
		}
	}
}
