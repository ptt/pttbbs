// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package pebblecache

import (
	"fmt"
	"testing"

	"github.com/cockroachdb/pebble"
	"github.com/cockroachdb/pebble/vfs"
)

// cachedBlocks flushes twice (so a memtable waits for reuse), reads the keys
// back and returns how many blocks the cache keeps.
func cachedBlocks(t *testing.T, cache *pebble.Cache, memTableSize int64) int64 {
	t.Helper()
	db, err := pebble.Open("", &pebble.Options{FS: vfs.NewMem(), Cache: cache,
		MemTableSize: uint64(memTableSize)})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for round := 0; round < 2; round++ {
		for i := 0; i < 100; i++ {
			if err := db.Set([]byte(fmt.Sprintf("k%d-%03d", round, i)), make([]byte, 100), nil); err != nil {
				t.Fatal(err)
			}
		}
		if err := db.Flush(); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 100; i++ {
		_, closer, err := db.Get([]byte(fmt.Sprintf("k0-%03d", i)))
		if err != nil {
			t.Fatal(err)
		}
		closer.Close()
	}
	return db.Metrics().BlockCache.Count
}

func TestNewKeepsBlocks(t *testing.T) {
	// Pebble's first memtables are 256 KB: at their full size from the start.
	const mem = 256 << 10
	plain := pebble.NewCache(2 * mem)
	defer plain.Unref()
	if n := cachedBlocks(t, plain, mem); n != 0 {
		t.Logf("a cache of 2 x MemTableSize kept %d blocks: Pebble changed?", n)
	}
	c := New(1<<20, mem)
	defer c.Unref()
	if n := cachedBlocks(t, c, mem); n == 0 {
		t.Fatal("no block cached")
	}
}
