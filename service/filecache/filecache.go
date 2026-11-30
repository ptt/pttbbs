// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

// Package filecache keeps contents as files named by their SHA-256
// (<dir>/<2 hex>/<64 hex>), for C clients that read a file (pagers,
// mmap) instead of receiving the content: a service writes each content
// once and hands out its path, which every client process then shares.
//
// Contents never change under a name, so there is nothing to invalidate.
// The service owning the directory is its only writer: it scans the files
// on Open, keeps their sizes in memory, and when the total goes over Max
// removes the least recently used down to 90% of it. Use times are kept in
// memory and written to the file's mtime at most hourly, so a restart
// keeps a rough order (the directory may be on a noatime or tmpfs mount).
// A file removed while a client has it open stays readable to that client.
//
// Counters tell how well the size fits: a content written again after it
// was removed (Refetches) means the cache was too small to keep it.
package filecache

import (
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Key is the SHA-256 of a content.
type Key [32]byte

const touchEvery = time.Hour

// evictedMemory is how many removed keys are remembered for Refetches.
const evictedMemory = 1 << 16

// Counters count what a Cache did since they were last taken.
type Counters struct {
	Hits       int64 `json:"hits"`
	HitBytes   int64 `json:"hit_bytes"`
	Misses     int64 `json:"misses"`
	Writes     int64 `json:"writes"`
	WriteBytes int64 `json:"write_bytes"`
	// Writes of contents removed before (of the last evictedMemory).
	Refetches  int64 `json:"refetches"`
	TooBig     int64 `json:"too_big"`
	Errors     int64 `json:"errors"`
	Evictions  int64 `json:"evictions"`
	EvictBytes int64 `json:"evict_bytes"`
	// Seconds the removed files had been unused, summed.
	EvictIdle int64 `json:"evict_idle_seconds"`
	// Files gone from the directory behind the cache's back.
	Stale int64 `json:"stale"`
}

type file struct {
	size    int64
	used    time.Time // in memory
	touched time.Time // the mtime on disk
}

// Cache is a directory of contents bounded by Max bytes.
type Cache struct {
	Dir string // absolute
	Max int64

	mu    sync.Mutex
	files map[Key]*file
	total int64
	n     Counters
	// Keys removed lately, oldest first in ring (from next).
	evicted map[Key]struct{}
	ring    []Key
	next    int
}

// Open scans dir (made if missing) and trims it to max bytes.
func Open(dir string, max int64) (*Cache, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	// Paths go on reply lines of words.
	if strings.ContainsAny(dir, " \t\r\n") {
		return nil, fmt.Errorf("filecache: %q has white space", dir)
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}
	c := &Cache{Dir: dir, Max: max, files: map[Key]*file{}, evicted: map[Key]struct{}{}}
	subs, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, sub := range subs {
		if !sub.IsDir() || len(sub.Name()) != 2 {
			continue
		}
		p := filepath.Join(dir, sub.Name())
		ents, err := os.ReadDir(p)
		if err != nil {
			return nil, err
		}
		for _, e := range ents {
			k, ok := parseName(e.Name())
			fi, err := e.Info()
			if err != nil {
				continue
			}
			// Left by a crash in the middle of Put, or not ours.
			if !ok || !fi.Mode().IsRegular() || e.Name()[:2] != sub.Name() {
				os.Remove(filepath.Join(p, e.Name()))
				continue
			}
			c.files[k] = &file{size: fi.Size(), used: fi.ModTime(), touched: fi.ModTime()}
			c.total += fi.Size()
		}
	}
	c.mu.Lock()
	c.trim(Key{})
	c.n = Counters{}
	c.mu.Unlock()
	return c, nil
}

func parseName(name string) (Key, bool) {
	var k Key
	if len(name) != 2*len(k) {
		return k, false
	}
	if _, err := hex.Decode(k[:], []byte(name)); err != nil || hex.EncodeToString(k[:]) != name {
		return k, false
	}
	return k, true
}

// Path is where the content k is (or would be) kept.
func (c *Cache) Path(k Key) string {
	h := hex.EncodeToString(k[:])
	return filepath.Join(c.Dir, h[:2], h)
}

// Stats are the number of files and their bytes.
func (c *Cache) Stats() (int, int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.files), c.total
}

// Counters returns the counters, and with take starts them again.
func (c *Cache) Counters(take bool) Counters {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := c.n
	if take {
		c.n = Counters{}
	}
	return n
}

// Lookup returns the path of k if it is kept.
func (c *Cache) Lookup(k Key) (string, bool) {
	return c.lookup(k, true)
}

func (c *Cache) lookup(k Key, count bool) (string, bool) {
	p := c.Path(k)
	c.mu.Lock()
	f, ok := c.files[k]
	if !ok {
		if count {
			c.n.Misses++
		}
		c.mu.Unlock()
		return "", false
	}
	size := f.size
	now := time.Now()
	f.used = now
	touch := now.Sub(f.touched) >= touchEvery
	if touch {
		f.touched = now
	}
	c.mu.Unlock()
	if touch {
		if err := os.Chtimes(p, now, now); err != nil {
			// Removed behind our back.
			c.drop(k)
			c.mu.Lock()
			c.n.Stale++
			if count {
				c.n.Misses++
			}
			c.mu.Unlock()
			return "", false
		}
	}
	if count {
		c.mu.Lock()
		c.n.Hits++
		c.n.HitBytes += size
		c.mu.Unlock()
	}
	return p, true
}

// Put keeps data (whose SHA-256 is k) and returns its path. Contents
// larger than a tenth of Max are not kept (ok false).
func (c *Cache) Put(k Key, data []byte) (path string, ok bool, err error) {
	if c.Max <= 0 || int64(len(data)) > c.Max/10 {
		c.mu.Lock()
		c.n.TooBig++
		c.mu.Unlock()
		return "", false, nil
	}
	if p, ok := c.lookup(k, false); ok {
		return p, true, nil
	}
	fail := func(err error) (string, bool, error) {
		c.mu.Lock()
		c.n.Errors++
		c.mu.Unlock()
		return "", false, err
	}
	p := c.Path(k)
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		return fail(err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".put-*")
	if err != nil {
		return fail(err)
	}
	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), 0644)
	}
	if err == nil {
		err = os.Rename(tmp.Name(), p)
	}
	if err != nil {
		os.Remove(tmp.Name())
		return fail(err)
	}
	now := time.Now()
	c.mu.Lock()
	if _, dup := c.files[k]; !dup {
		c.files[k] = &file{size: int64(len(data)), used: now, touched: now}
		c.total += int64(len(data))
		c.n.Writes++
		c.n.WriteBytes += int64(len(data))
		if _, again := c.evicted[k]; again {
			c.n.Refetches++
			delete(c.evicted, k)
		}
		c.trim(k)
	}
	c.mu.Unlock()
	return p, true, nil
}

func (c *Cache) drop(k Key) {
	c.mu.Lock()
	if f, ok := c.files[k]; ok {
		c.total -= f.size
		delete(c.files, k)
	}
	c.mu.Unlock()
}

// trim removes the least recently used files but keep, when over Max,
// down to 90% of it. Called with mu held.
func (c *Cache) trim(keep Key) {
	if c.total <= c.Max {
		return
	}
	type item struct {
		k    Key
		used time.Time
	}
	items := make([]item, 0, len(c.files))
	for k, f := range c.files {
		if k != keep {
			items = append(items, item{k, f.used})
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].used.Before(items[j].used) })
	low := c.Max / 10 * 9
	now := time.Now()
	for _, it := range items {
		if c.total <= low {
			break
		}
		f := c.files[it.k]
		os.Remove(c.Path(it.k))
		c.total -= f.size
		delete(c.files, it.k)
		c.n.Evictions++
		c.n.EvictBytes += f.size
		c.n.EvictIdle += int64(now.Sub(f.used) / time.Second)
		c.remember(it.k)
	}
}

// remember keeps k among the keys removed lately. Called with mu held.
func (c *Cache) remember(k Key) {
	if len(c.ring) < evictedMemory {
		c.ring = append(c.ring, k)
	} else {
		delete(c.evicted, c.ring[c.next])
		c.ring[c.next] = k
		c.next = (c.next + 1) % evictedMemory
	}
	c.evicted[k] = struct{}{}
}

// ParseSize reads 123, 10K, 5M, 1G (powers of 1024).
func ParseSize(s string) (int64, error) {
	s = strings.TrimSpace(strings.ToUpper(s))
	mult := int64(1)
	switch {
	case strings.HasSuffix(s, "K"):
		mult, s = 1<<10, s[:len(s)-1]
	case strings.HasSuffix(s, "M"):
		mult, s = 1<<20, s[:len(s)-1]
	case strings.HasSuffix(s, "G"):
		mult, s = 1<<30, s[:len(s)-1]
	}
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("bad size %q", s)
	}
	return n * mult, nil
}
