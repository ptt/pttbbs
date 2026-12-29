// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
)

// Record is a mail as the list of a home has it. Texts are UTF-8
// (bof/lib/svctext), cut only by the site.
type Record struct {
	File     string // names the mail in its mailbox
	Owner    string
	Title    string
	Date     string // "MM/DD"
	Modified int64
	Money    uint32
	Filemode uint16
	// Escaped: ReadDir found bytes that are no text in Owner or Title.
	Escaped bool
}

// Cache is home/<c>/<id>/.DIR and its M.* files, which mailbox.svc alone
// writes. Mailboxes are userids as registered; the site has the records in
// its own form.
type Cache interface {
	// Stamp makes a new empty M.* file in the home of mailbox.
	Stamp(mailbox string) (file, path string, err error)
	// Path is the path of the file of a mail.
	Path(mailbox, filename string) string
	// Append adds r at the end of .DIR.
	Append(mailbox string, r *Record) error
	// Replace replaces the record of .DIR of the file of r.
	Replace(mailbox string, r *Record) error
	// Remove removes the records of .DIR with these file names.
	Remove(mailbox string, filenames []string) error
	// ReadDir reads the whole .DIR (none if it is missing).
	ReadDir(mailbox string) ([]Record, error)
	// WriteDir writes the whole .DIR at once.
	WriteDir(mailbox string, rs []Record) error
	// StatDir tells when .DIR changed (in ns) and its size; ok is false if
	// there is none.
	StatDir(mailbox string) (mtime, size int64, ok bool)
	// RecordSize is the bytes of a record of .DIR, for the statistics.
	RecordSize() int
	// Alert tells the mailbox's owner, if online, of a new mail.
	Alert(mailbox string)
}

// StatFile is StatDir of a list at path.
func StatFile(path string) (mtime, size int64, ok bool) {
	fi, err := os.Stat(path)
	if err != nil {
		return 0, 0, false
	}
	return fi.ModTime().UnixNano(), fi.Size(), true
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
