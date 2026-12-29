// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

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
)

// Cache is home/<c>/<id>/.DIR and its M.* files, which mailbox.svc alone
// writes. Mailboxes are userids as registered; headers are in the memory
// encoding (the implementation converts .DIR to and from storage).
type Cache interface {
	// Stamp makes a new empty M.* file in the home of mailbox, fills
	// the file name, date and modified time of h, and returns its path.
	Stamp(mailbox string, h *Header) (string, error)
	// Path is the path of the file of a mail.
	Path(mailbox, filename string) string
	// Append adds h at the end of .DIR.
	Append(mailbox string, h *Header) error
	// Replace replaces the record of .DIR with the file name of h.
	Replace(mailbox string, h *Header) error
	// Remove removes the records of .DIR with these file names.
	Remove(mailbox string, filenames []string) error
	// ReadDir reads the whole .DIR (none if it is missing).
	ReadDir(mailbox string) ([]Header, error)
	// WriteDir writes the whole .DIR at once.
	WriteDir(mailbox string, hs []Header) error
	// Alert tells the mailbox's owner, if online, of a new mail.
	Alert(mailbox string)
}

// FileCache is a Cache in plain Go under Root (tests and tools): .DIR
// keeps the headers as they are, with no conversion of the encoding.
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

func (c *FileCache) Stamp(mailbox string, h *Header) (string, error) {
	home := c.home(mailbox)
	if err := os.MkdirAll(home, 0755); err != nil {
		return "", err
	}
	t := time.Now().Unix()
	for {
		t++
		name := fmt.Sprintf("M.%d.A.%03X", t, rand.IntN(0x1000))
		path := filepath.Join(home, name)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		f.Close()
		*h = Header{}
		h.SetFilename(name)
		h.SetDate(listDate(t))
		h.SetModified(time.Now().Unix())
		return path, nil
	}
}

func (c *FileCache) Path(mailbox, filename string) string {
	return filepath.Join(c.home(mailbox), filename)
}

func (c *FileCache) Append(mailbox string, h *Header) error {
	if err := os.MkdirAll(c.home(mailbox), 0755); err != nil {
		return err
	}
	f, err := os.OpenFile(c.dir(mailbox), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	_, err = f.Write(h[:])
	if err2 := f.Close(); err == nil {
		err = err2
	}
	return err
}

func (c *FileCache) Replace(mailbox string, h *Header) error {
	hs, err := c.ReadDir(mailbox)
	if err != nil {
		return err
	}
	for i := range hs {
		if hs[i].Filename() == h.Filename() {
			hs[i] = *h
			return c.WriteDir(mailbox, hs)
		}
	}
	return fmt.Errorf("%s: no %s in .DIR", mailbox, h.Filename())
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
		if !drop[h.Filename()] {
			out = append(out, h)
		}
	}
	return c.WriteDir(mailbox, out)
}

func (c *FileCache) ReadDir(mailbox string) ([]Header, error) {
	b, err := os.ReadFile(c.dir(mailbox))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	hs := make([]Header, len(b)/HeaderSize)
	for i := range hs {
		copy(hs[i][:], b[i*HeaderSize:])
	}
	return hs, nil
}

func (c *FileCache) WriteDir(mailbox string, hs []Header) error {
	if err := os.MkdirAll(c.home(mailbox), 0755); err != nil {
		return err
	}
	b := make([]byte, 0, len(hs)*HeaderSize)
	for i := range hs {
		b = append(b, hs[i][:]...)
	}
	return WriteFileAtomic(c.dir(mailbox), b)
}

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

// WriteFileAtomic writes path through a temporary file and a rename, so a
// file shared by hard links is never changed in place.
func WriteFileAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if err2 := f.Close(); err == nil {
		err = err2
	}
	if err == nil {
		err = os.Chmod(tmp, 0644)
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// linkFile makes path a hard link of src (replacing path at once).
func linkFile(src, path string) error {
	tmp := fmt.Sprintf("%s/.tmp.%s.%d", filepath.Dir(path), filepath.Base(path), rand.Uint64())
	if err := os.Link(src, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// listDate is the date of .DIR of time t (fhdr.ListDate).
func listDate(t int64) string { return fhdr.ListDate(t) }
