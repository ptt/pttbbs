// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

// Package svcstats counts the commands a service answers (how many, how
// many failed, how long they took) and appends them, with what else the
// service counts, as a line of JSON a day: what to size caches and find
// hot paths by. A restart in a day splits it into lines to sum by date.
package svcstats

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Command is what a command did.
type Command struct {
	Count  int64 `json:"count"`
	Errors int64 `json:"errors"`
	// Microseconds, summed and the longest.
	Micros    int64 `json:"us"`
	MaxMicros int64 `json:"max_us"`
}

// Recorder counts commands since it was last taken.
type Recorder struct {
	mu    sync.Mutex
	since time.Time
	cmds  map[string]*Command
}

// New makes a Recorder counting from now.
func New() *Recorder {
	return &Recorder{since: time.Now(), cmds: map[string]*Command{}}
}

// Observe counts a command that took d.
func (r *Recorder) Observe(cmd string, d time.Duration, failed bool) {
	us := d.Microseconds()
	r.mu.Lock()
	c := r.cmds[cmd]
	if c == nil {
		c = &Command{}
		r.cmds[cmd] = c
	}
	c.Count++
	if failed {
		c.Errors++
	}
	c.Micros += us
	if us > c.MaxMicros {
		c.MaxMicros = us
	}
	r.mu.Unlock()
}

// Report is a line of the log.
type Report struct {
	Since    time.Time          `json:"since"`
	Until    time.Time          `json:"until"`
	Commands map[string]Command `json:"commands"`
	// What else the service counts (e.g. its caches).
	Extra map[string]any `json:"extra,omitempty"`
}

// Report returns the counts, and with take starts them again.
func (r *Recorder) Report(take bool) Report {
	r.mu.Lock()
	defer r.mu.Unlock()
	rep := Report{Since: r.since, Until: time.Now(), Commands: map[string]Command{}}
	for k, c := range r.cmds {
		rep.Commands[k] = *c
	}
	if take {
		r.since = rep.Until
		r.cmds = map[string]*Command{}
	}
	return rep
}

// Daily calls write at every local midnight and once more when stop is
// closed, then returns.
func Daily(stop <-chan struct{}, write func()) {
	for {
		now := time.Now()
		y, m, d := now.Date()
		select {
		case <-time.After(time.Date(y, m, d+1, 0, 0, 0, 0, now.Location()).Sub(now)):
			write()
		case <-stop:
			write()
			return
		}
	}
}

// Append appends v to path as a line of JSON.
func Append(path string, v any) error {
	line, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(f, "%s\n", line)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
