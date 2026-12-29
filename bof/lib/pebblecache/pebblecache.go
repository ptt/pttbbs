// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package pebblecache makes Pebble block caches that keep blocks.
//
// Pebble (v1) charges its memtables to the block cache: the one in use and
// the one kept for reuse after a flush hold 2 x MemTableSize of it for
// good. A cache no larger than that keeps no block at all (metrics show
// "Block cache: 0 entries"), and every read decompresses its blocks again.
package pebblecache

import "github.com/cockroachdb/pebble"

// New makes a cache of blockBytes for blocks, plus what the memtables of
// memTableSize take from it.
func New(blockBytes, memTableSize int64) *pebble.Cache {
	return pebble.NewCache(blockBytes + 2*memTableSize)
}
