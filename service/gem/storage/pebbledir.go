// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/cockroachdb/pebble"
)

// openPebble opens a Pebble in dir. Pebble locks its directory even read
// only, so a backup or patch another process has open (e.g. convert-plan)
// is read from a copy made next to it: tables hard-linked, the other files
// (manifest, WAL, small) copied. done removes the copy after Close.
func openPebble(dir string, po *pebble.Options) (db *pebble.DB, done func(), err error) {
	db, err = pebble.Open(dir, po)
	if err == nil || !po.ReadOnly || !isLocked(err) {
		return db, func() {}, err
	}
	// The files may change while copied (a patch being written): again.
	for try := 0; try < 3; try++ {
		var tmp string
		if tmp, err = cloneDir(dir); err != nil {
			return nil, nil, err
		}
		if db, err = pebble.Open(tmp, po); err == nil {
			return db, func() { os.RemoveAll(tmp) }, nil
		}
		os.RemoveAll(tmp)
	}
	return nil, nil, fmt.Errorf("%s is in use, and a copy of it would not open: %w", dir, err)
}

func isLocked(err error) bool {
	return errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EWOULDBLOCK) ||
		strings.Contains(err.Error(), "resource temporarily unavailable")
}

// cloneDir copies dir into a new hidden directory next to it (on the same
// file system, for the hard links), but its LOCK.
func cloneDir(dir string) (string, error) {
	tmp, err := os.MkdirTemp(filepath.Dir(filepath.Clean(dir)), "."+filepath.Base(dir)+".ro-")
	if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		os.RemoveAll(tmp)
		return "", err
	}
	for _, e := range entries {
		name := e.Name()
		if name == "LOCK" || e.IsDir() {
			continue
		}
		from, to := filepath.Join(dir, name), filepath.Join(tmp, name)
		if strings.HasSuffix(name, ".sst") {
			err = os.Link(from, to)
		} else {
			err = copyFile(from, to)
		}
		// A table removed by a compaction meanwhile: the copy may still
		// open (the manifest copied after it does not need it), else again.
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			os.RemoveAll(tmp)
			return "", err
		}
	}
	return tmp, nil
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(to)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
