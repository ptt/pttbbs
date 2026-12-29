// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package homes is the mails in the homes of a BBS, for mailbox.svc: the
// records of .DIR, and the homes in plain Go for tests and tools.
package homes

import (
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sync"
	"time"

	"bof-site/fhdr"
	"bof/service/mailbox/store"
	"bof/siteapi"
)

// FileCache is a store.Cache under Root.
type FileCache struct {
	Root  string
	Codec siteapi.Codec

	mu     sync.Mutex
	alerts map[string]int
}

// NewFileCache makes a FileCache of the homes under root/home.
func NewFileCache(root string, c siteapi.Codec) *FileCache {
	return &FileCache{Root: root, Codec: c, alerts: map[string]int{}}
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

func (c *FileCache) Append(mailbox string, h *store.Record) error {
	if err := os.MkdirAll(c.home(mailbox), 0755); err != nil {
		return err
	}
	f, err := os.OpenFile(c.dir(mailbox), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	_, err = f.Write(RenderDIR([]store.Record{*h}, c.Codec))
	if err2 := f.Close(); err == nil {
		err = err2
	}
	return err
}

func (c *FileCache) Replace(mailbox string, h *store.Record) error {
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

func (c *FileCache) ReadDir(mailbox string) ([]store.Record, error) {
	b, err := os.ReadFile(c.dir(mailbox))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return ReadDIR(b, c.Codec), nil
}

func (c *FileCache) WriteDir(mailbox string, hs []store.Record) error {
	if err := os.MkdirAll(c.home(mailbox), 0755); err != nil {
		return err
	}
	return store.WriteFileAtomic(c.dir(mailbox), RenderDIR(hs, c.Codec))
}

func (c *FileCache) StatDir(mailbox string) (mtime, size int64, ok bool) {
	return store.StatFile(c.dir(mailbox))
}

func (c *FileCache) RecordSize() int { return fhdr.Size }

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
