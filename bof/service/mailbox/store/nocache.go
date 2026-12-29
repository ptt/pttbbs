// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"fmt"
	"sync/atomic"
	"time"
)

// NoCache is a Cache for standalone sites without BBS home/.DIR files.
// Pair with Options.NoMailFiles = true.
type NoCache struct {
	seq atomic.Uint32
}

// NewNoCache returns a NoCache.
func NewNoCache() *NoCache { return &NoCache{} }

func (n *NoCache) Stamp(string) (string, string, error) {
	id := n.seq.Add(1) & 0xFFF
	return fmt.Sprintf("M.%d.A.%03X", time.Now().Unix(), id), "", nil
}

func (*NoCache) Path(string, string) string            { return "" }
func (*NoCache) StatDir(string) (int64, int64, bool)   { return 0, 0, false }
func (*NoCache) Append(string, *Record) error          { return nil }
func (*NoCache) Replace(string, *Record) error         { return nil }
func (*NoCache) Remove(string, []string) error         { return nil }
func (*NoCache) ReadDir(string) ([]Record, error)      { return nil, nil }
func (*NoCache) WriteDir(string, []Record) error       { return nil }
func (*NoCache) RecordSize() int                       { return 0 }
func (*NoCache) Alert(string)                          {}
