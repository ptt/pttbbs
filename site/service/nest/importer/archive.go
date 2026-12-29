// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package importer

import (
	"bytes"
	"cmp"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"bof-site/fhdr"
	"bof/lib/flags"
	"bof/service/nest/model"
	"bof/service/nest/storage"
)

// The archived posts of a board, by year: .DIR.a<year> next to .DIR, in the
// order of time, with the marked and pinned posts of that time too, which are
// in .DIR as well. A record stays where it is: of a post that was deleted,
// one of a deleted post (.d<stamp>...) takes its place.
const archivePrefix = ".DIR.a"

func archivePath(boardDir, postFile string, created int64) string {
	if ts := stampTime(postFile); ts != 0 {
		created = ts
	}
	return filepath.Join(boardDir, fmt.Sprint(archivePrefix, time.Unix(created, 0).Year()))
}

// addArchived writes the records recs, in the order of time, to the list of a
// year: over what they left there, after the others if they are newer (as
// they mostly are), or else into a new list.
func addArchived(path string, perm os.FileMode, recs [][]byte) error {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, perm)
	if err != nil {
		return err
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		return err
	}
	data = data[:len(data)/FileHeaderSize*FileHeaderSize]
	key := func(rec []byte) string {
		k, _ := IsSafeDeletedFilename(header(rec).Filename())
		return k
	}
	at := make(map[string]int, len(data)/FileHeaderSize)
	var newest int64
	for off := 0; off < len(data); off += FileHeaderSize {
		k := key(data[off:])
		at[k] = off
		newest = max(newest, stampTime(k))
	}
	var added []byte
	inOrder := true
	for _, rec := range recs {
		k := key(rec)
		if off, ok := at[k]; ok {
			if bytes.Equal(data[off:off+FileHeaderSize], rec) {
				continue
			}
			if _, err := f.WriteAt(rec, int64(off)); err != nil {
				return err
			}
			copy(data[off:], rec)
			continue
		}
		inOrder = inOrder && stampTime(k) >= newest
		added = append(added, rec...)
	}
	if inOrder {
		if _, err := f.WriteAt(added, int64(len(data))); err != nil {
			return err
		}
		return f.Sync()
	}
	entries := func(data []byte) (out []dirEntry) {
		for off := 0; off < len(data); off += FileHeaderSize {
			rec := data[off : off+FileHeaderSize]
			out = append(out, dirEntry{rec: rec, ts: stampTime(key(rec))})
		}
		return out
	}
	return writeList(path, perm, listOf(mergeByTime(entries(data), entries(added))))
}

func listOf(entries []dirEntry) []byte {
	data := make([]byte, 0, len(entries)*FileHeaderSize)
	for _, e := range entries {
		data = append(data, e.rec...)
	}
	return data
}

// writeList replaces the list at path.
func writeList(path string, perm os.FileMode, data []byte) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// rebuildArchive writes the lists of the archive of a board again, from
// posts, all it has in the order of their IDs.
func rebuildArchive(boardDir string, perm os.FileMode, posts []*model.Post, c fhdr.Codec) error {
	years := map[string][]dirEntry{}
	var newest int64
	for _, p := range posts {
		if p.Archived() {
			newest = max(newest, p.CreatedAt)
		}
	}
	for _, p := range posts {
		if p.Archived() || !p.DeletedOrRemoved() && p.Filemode&staysListed != 0 && p.CreatedAt <= newest {
			path := archivePath(boardDir, p.PostFile, p.CreatedAt)
			years[path] = append(years[path], dirEntry{rec: newRecord(p, c), ts: cmp.Or(stampTime(p.PostFile), p.CreatedAt)})
		}
	}
	for path, entries := range years {
		sort.SliceStable(entries, func(i, j int) bool { return entries[i].ts < entries[j].ts })
		if err := writeList(path, perm, listOf(entries)); err != nil {
			return err
		}
	}
	for y := 1970; y <= time.Now().Year(); y++ {
		path := filepath.Join(boardDir, fmt.Sprint(archivePrefix, y))
		if _, ok := years[path]; !ok {
			os.Remove(path)
		}
	}
	return nil
}

// staysListed: archived posts do not have them (storage.ArchivePosts).
const staysListed = flags.PostBBSMarked | flags.PostFeatured

// MoveArchived moves the records of the archived posts of a board from its
// .DIR to the lists of their years, first there, so that a run that was
// stopped can be run again; marked and pinned ones among them are copied;
// those of the deleted posts among them (which
// nothing else takes out) just leave .DIR. It returns how many did. Their
// articles stay. The board may be in use: it holds the lock of the list as
// bof_files_prune() does, and takes over the posts appended meanwhile, which
// only lock .DIR itself.
func MoveArchived(st storage.Storage, bbsHome, board string) (int, error) {
	id, ok := st.Communities().Lookup(board)
	if !ok {
		return 0, fmt.Errorf("%w: %s", ErrUnknownCommunity, board)
	}
	files, err := st.ArchivedFiles(id)
	if err != nil || len(files) == 0 {
		return 0, err
	}
	dir, err := LocateBoardDir(bbsHome, board)
	if err != nil {
		return 0, nil // the site keeps no files of the board
	}
	path := filepath.Join(dir, ".DIR")
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return 0, nil
	}
	lock, err := os.OpenFile(path+".lock", os.O_RDWR|os.O_CREATE|os.O_APPEND, 0644)
	if err != nil {
		return 0, err
	}
	defer lock.Close()
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX); err != nil {
		return 0, err
	}
	fi, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	old, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer old.Close()
	data, err := io.ReadAll(old)
	if err != nil {
		return 0, err
	}
	if len(data)%FileHeaderSize != 0 {
		return 0, fmt.Errorf(".DIR size %d is not a multiple of %d", len(data), FileHeaderSize)
	}
	last := -1 // the newest archived
	for off := 0; off < len(data); off += FileHeaderSize {
		if files[header(data[off:]).Filename()] {
			last = off
		}
	}
	years := map[string][][]byte{}
	kept, n := make([]byte, 0, len(data)), 0
	for off := 0; off < len(data); off += FileHeaderSize {
		rec := data[off : off+FileHeaderSize]
		fn := header(rec).Filename()
		if files[fn] || off < last && strings.HasPrefix(fn, safeDelPrefix) {
			if files[fn] {
				y := archivePath(dir, fn, 0)
				years[y] = append(years[y], rec)
			}
			n++
			continue
		}
		if off < last && header(rec).Filemode()&staysListed != 0 {
			y := archivePath(dir, fn, 0)
			years[y] = append(years[y], rec)
		}
		kept = append(kept, rec...)
	}
	if n == 0 {
		return 0, nil
	}
	for y, recs := range years {
		if err := addArchived(y, fi.Mode().Perm(), recs); err != nil {
			return 0, err
		}
	}
	if err := writeList(path, fi.Mode().Perm(), kept); err != nil {
		return 0, err
	}
	return n, appendLate(old, path)
}

// lateWait is how long a post being appended to the .DIR just replaced has to
// be written.
const lateWait = 200 * time.Millisecond

// appendLate appends to path what old, the file it replaced, got since it was
// read.
func appendLate(old *os.File, path string) error {
	time.Sleep(lateWait)
	late, err := io.ReadAll(old)
	if late = late[:len(late)/FileHeaderSize*FileHeaderSize]; err != nil || len(late) == 0 {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != nil {
		return err
	}
	_, err = f.Write(late)
	return err
}
