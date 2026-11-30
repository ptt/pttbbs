// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package filecache

import (
	"bytes"
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func put(t *testing.T, c *Cache, data []byte) string {
	t.Helper()
	p, ok, err := c.Put(sha256.Sum256(data), data)
	if err != nil || !ok {
		t.Fatalf("put %q: %v %v", data, ok, err)
	}
	got, err := os.ReadFile(p)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("read %s: %q %v", p, got, err)
	}
	return p
}

func TestPutLookupTrim(t *testing.T) {
	dir := t.TempDir()
	c, err := Open(dir, 1000)
	if err != nil {
		t.Fatal(err)
	}
	a := bytes.Repeat([]byte("a"), 90)
	pa := put(t, c, a)
	if p, ok := c.Lookup(sha256.Sum256(a)); !ok || p != pa {
		t.Fatalf("lookup: %q %v", p, ok)
	}
	if _, ok := c.Lookup(sha256.Sum256([]byte("x"))); ok {
		t.Fatal("lookup of a missing key")
	}
	// Too big for the cache.
	if _, ok, err := c.Put(sha256.Sum256(make([]byte, 101)), make([]byte, 101)); ok || err != nil {
		t.Fatalf("big: %v %v", ok, err)
	}
	// Fill it; a stays in use, so the oldest others go first.
	var paths []string
	for i := 0; i < 11; i++ {
		time.Sleep(2 * time.Millisecond)
		paths = append(paths, put(t, c, bytes.Repeat([]byte{byte('b' + i)}, 90)))
		c.Lookup(sha256.Sum256(a))
	}
	n, total := c.Stats()
	if total > 1000 || total != int64(n)*90 {
		t.Fatalf("stats: %d files, %d bytes", n, total)
	}
	if _, err := os.Stat(pa); err != nil {
		t.Fatalf("recently used removed: %v", err)
	}
	if _, err := os.Stat(paths[0]); !os.IsNotExist(err) {
		t.Fatalf("oldest kept: %v", err)
	}
	if _, err := os.Stat(paths[len(paths)-1]); err != nil {
		t.Fatalf("newest removed: %v", err)
	}

	// A restart finds the same files; leftovers of Put go.
	os.WriteFile(filepath.Join(filepath.Dir(pa), ".put-123"), []byte("x"), 0644)
	c2, err := Open(dir, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if n2, total2 := c2.Stats(); n2 != n || total2 != total {
		t.Fatalf("reopened: %d %d, want %d %d", n2, total2, n, total)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(pa), ".put-123")); !os.IsNotExist(err) {
		t.Fatalf("leftover kept: %v", err)
	}
	// A smaller limit trims on Open.
	c3, err := Open(dir, 500)
	if err != nil {
		t.Fatal(err)
	}
	if _, total3 := c3.Stats(); total3 > 450 {
		t.Fatalf("trimmed to %d", total3)
	}
}

func TestCounters(t *testing.T) {
	c, err := Open(t.TempDir(), 300)
	if err != nil {
		t.Fatal(err)
	}
	data := func(b byte) []byte { return bytes.Repeat([]byte{b}, 30) }
	key := func(b byte) Key { return sha256.Sum256(data(b)) }
	c.Lookup(key('a')) // miss
	put(t, c, data('a'))
	c.Lookup(key('a'))                  // hit
	c.Put(key('z'), make([]byte, 31))   // too big
	for b := byte('b'); b <= 'k'; b++ { // fills it: a goes
		time.Sleep(2 * time.Millisecond)
		put(t, c, data(b))
	}
	put(t, c, data('a')) // again
	n := c.Counters(true)
	want := Counters{Hits: 1, HitBytes: 30, Misses: 1, Writes: 12, WriteBytes: 360,
		Refetches: 1, TooBig: 1, Evictions: n.Evictions, EvictBytes: n.Evictions * 30,
		EvictIdle: n.EvictIdle}
	if n != want || n.Evictions == 0 {
		t.Fatalf("counters %+v, want %+v", n, want)
	}
	if n := c.Counters(false); n != (Counters{}) {
		t.Fatalf("not taken: %+v", n)
	}
}
