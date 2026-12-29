// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"container/list"
	"sync"

	"bof/service/readmark/marks"
)

// personCache keeps the boards of the persons seen lately, and their last
// Unread: people come back often (on phones, a few boards at a time), and
// a save updates the boards kept rather than dropping them. The boards of
// an entry are used under the person's lock; the rest under mu.
type personCache struct {
	mu       sync.Mutex
	maxN     int
	maxBytes int
	bytes    int
	m        map[string]*list.Element
	l        list.List
}

type personEntry struct {
	id        string
	published uint32
	loaded    uint32 // when the boards were read
	size      int
	boards    map[uint32]*marks.Board
	// The last Unread, if bits is not nil.
	t0   uint32
	n    int
	bits []byte
}

// cacheMaxAge bounds how old an entry is (marks and posts expire).
const cacheMaxAge = 6 * 3600

func (c *personCache) init(maxN, maxBytes int) {
	c.maxN, c.maxBytes = maxN, maxBytes
	c.m = map[string]*list.Element{}
}

// entrySize guesses the memory of an entry.
func entrySize(e *personEntry) int {
	n := 128 + len(e.bits)
	for _, b := range e.boards {
		n += 64 + b.Size()
	}
	return n
}

func (c *personCache) lookup(id string, published, now uint32) *personEntry {
	el := c.m[id]
	if el == nil {
		return nil
	}
	e := el.Value.(*personEntry)
	if e.published != published || now < e.loaded || now-e.loaded > cacheMaxAge {
		c.remove(el)
		return nil
	}
	c.l.MoveToFront(el)
	return e
}

func (c *personCache) remove(el *list.Element) {
	e := el.Value.(*personEntry)
	c.l.Remove(el)
	delete(c.m, e.id)
	c.bytes -= e.size
}

// get returns the entry of id (call with its lock held), nil if none.
func (c *personCache) get(id string, published, now uint32) *personEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lookup(id, published, now)
}

// unread returns the last Unread of id, if not older than cacheMaxAge.
func (c *personCache) unread(id string, published, now uint32) (t0 uint32, n int, bits []byte, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.lookup(id, published, now)
	if e == nil || e.bits == nil || now < e.t0 || now-e.t0 > cacheMaxAge {
		return 0, 0, nil, false
	}
	return e.t0, e.n, e.bits, true
}

// put adds e (call with its lock held).
func (c *personCache) put(e *personEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el := c.m[e.id]; el != nil {
		c.remove(el)
	}
	e.size = entrySize(e)
	c.m[e.id] = c.l.PushFront(e)
	c.bytes += e.size
	for c.l.Len() > c.maxN || c.bytes > c.maxBytes && c.l.Len() > 1 {
		c.remove(c.l.Back())
	}
}

// setUnread keeps the result of Unread in e, if still cached.
func (c *personCache) setUnread(e *personEntry, t0 uint32, n int, bits []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e.t0, e.n, e.bits = t0, n, bits
	c.resize(e)
}

// changed tells that the boards of e changed (call with its lock held):
// its Unread is dropped.
func (c *personCache) changed(e *personEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e.bits = nil
	c.resize(e)
}

func (c *personCache) resize(e *personEntry) {
	if el := c.m[e.id]; el == nil || el.Value != e {
		return
	}
	size := entrySize(e)
	c.bytes += size - e.size
	e.size = size
}

func (c *personCache) drop(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el := c.m[id]; el != nil {
		c.remove(el)
	}
}

// Stats are the persons and bytes kept.
func (c *personCache) stats() (n, bytes int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.l.Len(), c.bytes
}
