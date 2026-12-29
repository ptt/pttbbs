// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// FileCache is a Cache under Root for the tests, whose .DIR is lines of JSON:
// bof does not know the records of a site.
type FileCache struct {
	Root string

	mu     sync.Mutex
	alerts map[string]int
}

// NewFileCache makes a FileCache of the homes under root/home.
func NewFileCache(root string) *FileCache {
	return &FileCache{Root: root, alerts: map[string]int{}}
}

func (c *FileCache) home(mailbox string) string {
	return filepath.Join(c.Root, "home", mailbox[:1], mailbox)
}

func (c *FileCache) dir(mailbox string) string { return filepath.Join(c.home(mailbox), ".DIR") }

func (c *FileCache) Stamp(mailbox string) (file, path string, err error) {
	home := c.home(mailbox)
	if err := os.MkdirAll(home, 0755); err != nil {
		return "", "", err
	}
	t := time.Now().Unix()
	for {
		t++
		name := fmt.Sprintf("M.%d.A.%03X", t, rand.IntN(0x1000))
		path = filepath.Join(home, name)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", "", err
		}
		f.Close()
		return name, path, nil
	}
}

func (c *FileCache) Path(mailbox, filename string) string {
	return filepath.Join(c.home(mailbox), filename)
}

func (c *FileCache) Append(mailbox string, h *Record) error {
	if err := os.MkdirAll(c.home(mailbox), 0755); err != nil {
		return err
	}
	f, err := os.OpenFile(c.dir(mailbox), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	_, err = f.Write(encodeRecord(h))
	if err2 := f.Close(); err == nil {
		err = err2
	}
	return err
}

func (c *FileCache) Replace(mailbox string, h *Record) error {
	hs, err := c.ReadDir(mailbox)
	if err != nil {
		return err
	}
	for i := range hs {
		if hs[i].File == h.File {
			hs[i] = *h
			return c.WriteDir(mailbox, hs)
		}
	}
	return fmt.Errorf("%s: no %s in .DIR", mailbox, h.File)
}

func (c *FileCache) Remove(mailbox string, filenames []string) error {
	hs, err := c.ReadDir(mailbox)
	if err != nil {
		return err
	}
	drop := map[string]bool{}
	for _, n := range filenames {
		drop[n] = true
	}
	out := hs[:0]
	for _, h := range hs {
		if !drop[h.File] {
			out = append(out, h)
		}
	}
	return c.WriteDir(mailbox, out)
}

func (c *FileCache) ReadDir(mailbox string) ([]Record, error) {
	b, err := os.ReadFile(c.dir(mailbox))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var hs []Record
	for _, line := range bytes.SplitAfter(b, []byte("\n")) {
		if len(line) == 0 {
			break
		}
		var h Record
		if err := json.Unmarshal(line, &h); err != nil {
			return nil, err
		}
		hs = append(hs, h)
	}
	return hs, nil
}

func (c *FileCache) WriteDir(mailbox string, hs []Record) error {
	if err := os.MkdirAll(c.home(mailbox), 0755); err != nil {
		return err
	}
	var b []byte
	for i := range hs {
		b = append(b, encodeRecord(&hs[i])...)
	}
	return WriteFileAtomic(c.dir(mailbox), b)
}

func (c *FileCache) StatDir(mailbox string) (mtime, size int64, ok bool) {
	return StatFile(c.dir(mailbox))
}

func (c *FileCache) RecordSize() int { return 100 }

func (c *FileCache) Alert(mailbox string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.alerts == nil {
		c.alerts = map[string]int{}
	}
	c.alerts[mailbox]++
}

// Alerts is how many times mailbox was alerted.
func (c *FileCache) Alerts(mailbox string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.alerts[mailbox]
}

func encodeRecord(r *Record) []byte {
	b, _ := json.Marshal(r)
	return append(b, '\n')
}
