// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package progress tells how far a long scan (verify, rebuild) is and
// about how long it has left, for its progress lines.
//
// A stage that knows its total (posts up to the last ID, listings handed
// out) gives done and total itself; a scan of Pebble keys with no count
// uses Disk, which compares the disk usage of the keys done with that of
// the whole range.
package progress

import (
	"fmt"
	"time"

	"github.com/cockroachdb/pebble"
)

// ETA is "x%, about y left" for done of total after took, or "" when it
// cannot tell (nothing done yet, or past an estimated total).
func ETA(done, total float64, took time.Duration) string {
	if done <= 0 || total <= 0 || done > total {
		return ""
	}
	left := time.Duration(float64(took) * (total - done) / done)
	if left >= time.Minute {
		left = left.Round(time.Minute)
	}
	return fmt.Sprintf("%.1f%%, about %v left", done*100/total, left.Round(time.Second))
}

// Disk keeps the disk usage of a key range [lo, hi), to tell how far a
// scan of it in key order is.
type Disk struct {
	db     *pebble.DB
	lo, hi []byte
	total  uint64 // 0 until known
}

// NewDisk is a Disk for [lo, hi) of db; a nil hi is the end of the keys.
func NewDisk(db *pebble.DB, lo, hi []byte) *Disk {
	if lo == nil {
		lo = []byte{}
	}
	if hi == nil {
		hi = []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}
	}
	return &Disk{db: db, lo: lo, hi: hi}
}

// ETA is ETA for a scan now at key k after took ("" if db is nil).
// Estimating is cheap but not free: call it for progress lines only.
func (d *Disk) ETA(k []byte, took time.Duration) string {
	if d == nil || d.db == nil {
		return ""
	}
	if d.total == 0 {
		d.total, _ = d.db.EstimateDiskUsage(d.lo, d.hi)
	}
	done, err := d.db.EstimateDiskUsage(d.lo, k)
	if err != nil {
		return ""
	}
	return ETA(float64(done), float64(d.total), took)
}
