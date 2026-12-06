// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package importer

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"pttbbs/big5uao"
	"pttbbs/nest/model"
	"pttbbs/nest/storage"
)

// Layout of fileheader_t (include/pttstruct.h).
const (
	fhdrOffFilename = 0
	fhdrLenFilename = 22 // FNSIZE; then 4 reserved bytes and downvote
	fhdrOffDownvote = 26
	fhdrOffModified = 28
	fhdrOffUpvote   = 32
	fhdrOffOwner    = 34
	fhdrLenOwner    = 14 // IDLEN + 2
	fhdrOffDate     = 48
	fhdrLenDate     = 6
	fhdrOffTitle    = 54
	fhdrLenTitle    = 65 // TTLEN + 1
	fhdrOffMulti    = 120
	fhdrOffFilemode = 124
	fhdrOffComments = 126
)

// What mbbsd writes to .DIR when it safe-deletes a post (set_safedel_fhdr
// in mbbsd/record.c, FN_SAFEDEL, STR_SAFEDEL_TITLE and STR_SAFEREMOVE_TITLE
// in include/common.h): deleted by the author, or removed by others.
const (
	safeDelPrefix   = ".d"
	safeDelTitle    = "(本文已被刪除)"
	safeRemoveTitle = "(本文已被移除)"
	safeDelOwner    = "-"
)

// internalDeleteReasons are the reasons that mbbsd and utilities send to
// nest.svc which are codes rather than the title a moderator entered.
var internalDeleteReasons = map[string]bool{
	"expire":        true,
	"tag_delete":    true,
	"crosspost_del": true,
	"del_range":     true,
}

var stampFilenameRegex = regexp.MustCompile(`^[MG]\.(\d+)\.`)

// ErrUnknownCommunity is returned by SyncDir for a board that nest.svc has
// no (active) community for, whose .DIR it must not touch.
var ErrUnknownCommunity = errors.New("unknown community")

// SyncDirOptions specifies what SyncDir writes.
type SyncDirOptions struct {
	BBSHome string
	Board   string
	IsBig5  bool // .DIR stores Big5-UAO titles
	DryRun  bool

	// Full rewrites every field of the records of the posts that nest.svc
	// knows, instead of only votes and comments. Deleted posts are written
	// the way mbbsd safe-deletes them.
	Full bool
	// Prune removes deleted entries: safe-deleted records, and records of
	// posts deleted in nest.svc.
	Prune bool
	// AddMissing adds records for the (not deleted) posts that nest.svc has
	// but .DIR does not, ordered by the time in their file names.
	AddMissing bool
	// Rebuild writes .DIR purely from nest.svc, as .DIR and the article
	// files are only caches of it: the old records are dropped, every post
	// gets a record (deleted ones safe-deleted, unless Prune) ordered by
	// the time in their file names, and the article files that are
	// missing in the board directory are rendered. Old records of posts
	// that nest.svc does not have yet (legacy posts never imported) are
	// imported first, as ImportBoard would; those that cannot be are kept
	// as they are, so that a rebuild never drops a post from .DIR.
	Rebuild bool
	// Discard drops the old records in a Rebuild instead of importing or
	// keeping them (restore-community: their posts were replaced).
	Discard bool
	// PruneMissing removes the records of posts that nest.svc does not
	// have and whose article file is gone: they can never be imported, and
	// nest.svc can neither show nor delete them. Deleted ones are Prune's.
	PruneMissing bool
	// AllPost names the board (BN_ALLPOST) whose records may have no file
	// of their own, as they show the post on the board of origin (at the
	// end of the title): PruneMissing drops them only if that is gone too.
	AllPost string
	// Users resolves the authors of the posts that Rebuild imports.
	Users UserResolver
}

// SyncDirStats reports what SyncDir did (or, in a dry run, would do).
type SyncDirStats struct {
	Records     int // records in .DIR
	Matched     int // records of posts known by nest.svc
	Updated     int // records changed
	Pruned      int // records removed
	Added       int // records added
	AddedNoFile int // records added whose article file is not on the board
	Rendered    int // article files rendered (Rebuild)
	Imported    int // posts imported from old records (Rebuild)
	Kept        int // old records kept as they are, as they could not be imported (Rebuild)
	// The records removed by PruneMissing.
	PrunedMissing []PrunedRecord
}

// PrunedRecord is a record removed by PruneMissing; owner and title in UTF-8.
type PrunedRecord struct {
	File, Owner, Title string
}

// VotesFromCount converts nest.svc's number of upvotes or downvotes to
// fileheader_t.upvote or downvote, clamped to fit in its int16.
func VotesFromCount(v int) int16 {
	if v > math.MaxInt16 {
		return math.MaxInt16
	}
	if v < math.MinInt16 {
		return math.MinInt16
	}
	return int16(v)
}

// CommentsFromCount converts nest.svc's number of comments to
// fileheader_t.comments, clamped to fit in its uint16.
func CommentsFromCount(n int) uint16 {
	if n > math.MaxUint16 {
		return math.MaxUint16
	}
	if n < 0 {
		return 0
	}
	return uint16(n)
}

// IsSafeDeletedFilename reports whether fn is the file name of a deleted
// post's record as sync-dir writes it (".d<stamp>..."), and returns the
// original file name of the post.
func IsSafeDeletedFilename(fn string) (string, bool) {
	// Only ".d<stamp>...", as sync-dir writes them: the tombstones of mbbsd
	// (FN_SAFEDEL, ".deleted") have lost the name of their post.
	if len(fn) > len(safeDelPrefix) && fn[:len(safeDelPrefix)] == safeDelPrefix &&
		fn[len(safeDelPrefix)] >= '0' && fn[len(safeDelPrefix)] <= '9' {
		return "M." + fn[len(safeDelPrefix):], true
	}
	return fn, false
}

// DeletedTitle returns the title that mbbsd gives a post when it is deleted.
func DeletedTitle(p *model.Post) string {
	if p.Removed && p.Reason != "" && !internalDeleteReasons[p.Reason] {
		// A title entered by the moderator who removed it.
		return p.Reason
	}
	title := safeDelTitle
	if p.Removed {
		title = safeRemoveTitle
	}
	if p.Filemode&model.FileAnonymous != 0 || p.CreatorName == "" || p.CreatorName == safeDelOwner {
		return title
	}
	if p.Deleted {
		return fmt.Sprintf("%s [%s]", title, p.CreatorName)
	}
	return fmt.Sprintf("%s <%s>", title, p.CreatorName)
}

// stampTime returns the creation time in the file name of a post, or 0.
func stampTime(fn string) int64 {
	m := stampFilenameRegex.FindStringSubmatch(fn)
	if len(m) < 2 {
		return 0
	}
	v, _ := strconv.ParseInt(m[1], 10, 64)
	return v
}

// fhdrDate formats the date field the way fhdr_set_date() in
// include/cmbbs.h does.
func fhdrDate(ts int64) string {
	if ts <= 740000000 {
		return "     "
	}
	t := time.Unix(ts, 0).In(time.Local)
	return fmt.Sprintf("%2d/%02d", int(t.Month())%100, t.Day()%100)
}

// truncateStorage cuts s to at most n bytes without splitting a character.
func truncateStorage(b []byte, n int, isBig5 bool) []byte {
	if len(b) <= n {
		return b
	}
	if isBig5 {
		i := 0
		for i < n {
			step := 1
			if b[i] >= 0x80 {
				step = 2
			}
			if i+step > n {
				break
			}
			i += step
		}
		return b[:i]
	}
	i := n
	for i > 0 && !utf8.RuneStart(b[i]) {
		i--
	}
	return b[:i]
}

// setString sets a NUL-terminated string field of size n, unless it already
// holds the same string (whatever follows its NUL).
func setString(rec []byte, off, n int, val []byte) {
	if len(val) > n-1 {
		val = val[:n-1]
	}
	if bytes.Equal([]byte(cString(rec[off:off+n])), val) {
		return
	}
	field := rec[off : off+n]
	for i := range field {
		field[i] = 0
	}
	copy(field, val)
}

// boardFileName returns the name of the board file of p: X.<stamp> while it
// is hidden.
func boardFileName(p *model.Post) string {
	if p.Hidden {
		return model.LockedFileName(p.PostFile)
	}
	return p.PostFile
}

func setCounts(rec []byte, p *model.Post) {
	binary.LittleEndian.PutUint16(rec[fhdrOffUpvote:], uint16(VotesFromCount(p.Upvotes)))
	binary.LittleEndian.PutUint16(rec[fhdrOffDownvote:], uint16(VotesFromCount(p.Downvotes)))
	binary.LittleEndian.PutUint16(rec[fhdrOffComments:], CommentsFromCount(p.NumComments))
}

// fillRecord writes every field of p into the fileheader_t rec. Bytes that
// nest.svc does not know (pad2) are kept.
func fillRecord(rec []byte, p *model.Post, isBig5 bool) {
	filename, owner, title, modified := p.PostFile, p.CreatorName, p.Title, p.Modified
	filemode := p.Filemode &^ model.FileHide
	if p.Hidden {
		filemode |= model.FileHide
	}
	if p.DeletedOrRemoved() {
		filename = safeDelPrefix + p.PostFile[min(2, len(p.PostFile)):]
		owner = safeDelOwner
		title = DeletedTitle(p)
		if p.DeletedAt > 0 {
			modified = p.DeletedAt
		}
	}
	var titleBytes, ownerBytes []byte
	if isBig5 {
		titleBytes = big5uao.Encode(title)
		ownerBytes = big5uao.Encode(owner)
	} else {
		titleBytes = []byte(title)
		ownerBytes = []byte(owner)
	}
	created := stampTime(p.PostFile)
	if created == 0 {
		created = p.CreatedAt
	}

	setString(rec, fhdrOffFilename, fhdrLenFilename, []byte(filename))
	binary.LittleEndian.PutUint32(rec[fhdrOffModified:], uint32(modified))
	setString(rec, fhdrOffOwner, fhdrLenOwner, truncateStorage(ownerBytes, fhdrLenOwner-1, isBig5))
	setString(rec, fhdrOffDate, fhdrLenDate, []byte(fhdrDate(created)))
	setString(rec, fhdrOffTitle, fhdrLenTitle, truncateStorage(titleBytes, fhdrLenTitle-1, isBig5))
	binary.LittleEndian.PutUint32(rec[fhdrOffMulti:], p.PackMulti())
	binary.LittleEndian.PutUint16(rec[fhdrOffFilemode:], uint16(filemode))
	setCounts(rec, p)
}

type dirEntry struct {
	rec     []byte
	ts      int64
	changed bool
}

// SyncDir writes what nest.svc knows about the posts of a board back to the
// board's .DIR, so that mbbsd and search.svc (which read .DIR) agree with
// nest.svc.
//
// By default only votes and comments are written, in place. Full rewrites
// whole records, still in place. Prune and AddMissing change the number of
// records, so .DIR is then rewritten to a new file that replaces it, keeping
// the old one as .DIR.bak-<time>; this must run while mbbsd is not using
// the board. With AddMissing, a missing .DIR is rebuilt from nest.svc.
func SyncDir(st storage.Storage, opts SyncDirOptions) (*SyncDirStats, error) {
	// Without a community, nest.svc knows nothing about the board (it was
	// never imported), and its .DIR is all there is.
	if _, ok := st.Communities().Lookup(opts.Board); !ok {
		return nil, fmt.Errorf("%w: %s", ErrUnknownCommunity, opts.Board)
	}
	boardDir, err := LocateBoardDir(opts.BBSHome, opts.Board)
	if err != nil {
		return nil, err
	}
	posts, err := st.ListPostMeta(opts.Board)
	if err != nil {
		return nil, fmt.Errorf("list posts: %w", err)
	}
	byFile := make(map[string]*model.Post, len(posts))
	for _, p := range posts {
		byFile[p.PostFile] = p
	}

	dirPath := filepath.Join(boardDir, ".DIR")
	var data []byte
	perm := os.FileMode(0644)
	fi, err := os.Stat(dirPath)
	switch {
	case err == nil:
		perm = fi.Mode().Perm()
		if data, err = os.ReadFile(dirPath); err != nil {
			return nil, fmt.Errorf("read .DIR failed: %w", err)
		}
	case os.IsNotExist(err) && (opts.AddMissing || opts.Rebuild):
		// No .DIR: rebuild it from nest.svc alone.
	default:
		return nil, fmt.Errorf("stat .DIR failed: %w", err)
	}
	if len(data)%FileHeaderSize != 0 {
		return nil, fmt.Errorf(".DIR size %d is not a multiple of %d", len(data), FileHeaderSize)
	}

	if opts.Rebuild {
		var kept []dirEntry
		var prunedMissing []PrunedRecord
		imported := 0
		if !opts.Discard {
			if kept, prunedMissing, imported, err = importUnknownRecords(st, opts, boardDir, data, byFile); err != nil {
				return nil, err
			}
		}
		if imported > 0 {
			if posts, err = st.ListPostMeta(opts.Board); err != nil {
				return nil, fmt.Errorf("list posts: %w", err)
			}
		}
		stats, err := rebuildDir(st, opts, boardDir, dirPath, perm, data, posts, kept)
		if stats != nil {
			stats.Imported = imported
			stats.PrunedMissing = prunedMissing
		}
		return stats, err
	}

	stats := &SyncDirStats{}
	seen := make(map[string]bool)
	var entries []dirEntry
	for off := 0; off < len(data); off += FileHeaderSize {
		stats.Records++
		old := data[off : off+FileHeaderSize]
		key, safeDeleted := IsSafeDeletedFilename(cString(old[fhdrOffFilename : fhdrOffFilename+fhdrLenFilename]))
		key = model.CanonicalPostFile(key)
		seen[key] = true
		p := byFile[key]

		rec := append([]byte(nil), old...)
		if p != nil {
			stats.Matched++
			if opts.Full {
				fillRecord(rec, p, opts.IsBig5)
			} else {
				setCounts(rec, p)
			}
		}
		if opts.Prune && (safeDeleted || (p != nil && p.DeletedOrRemoved())) {
			stats.Pruned++
			continue
		}
		if p == nil && opts.PruneMissing {
			if r, ok := missingRecord(st, opts, old, boardDir); ok {
				stats.PrunedMissing = append(stats.PrunedMissing, r)
				continue
			}
		}
		e := dirEntry{rec: rec, ts: stampTime(key), changed: !bytes.Equal(rec, old)}
		if e.changed {
			stats.Updated++
		}
		entries = append(entries, e)
	}

	if opts.AddMissing {
		var missing []dirEntry
		var missingPosts []*model.Post
		for _, p := range posts {
			if seen[p.PostFile] || p.DeletedOrRemoved() {
				continue
			}
			missingPosts = append(missingPosts, p)
		}
		for _, p := range missingPosts {
			rec := make([]byte, FileHeaderSize)
			fillRecord(rec, p, opts.IsBig5)
			ts := stampTime(p.PostFile)
			if ts == 0 {
				ts = p.CreatedAt
			}
			missing = append(missing, dirEntry{rec: rec, ts: ts, changed: true})
			stats.Added++
			if _, err := os.Stat(filepath.Join(boardDir, boardFileName(p))); err != nil {
				stats.AddedNoFile++
			}
		}
		sort.SliceStable(missing, func(i, j int) bool { return missing[i].ts < missing[j].ts })
		entries = mergeByTime(entries, missing)
	}

	if opts.DryRun || stats.Updated+stats.Pruned+stats.Added+len(stats.PrunedMissing) == 0 {
		return stats, nil
	}
	if !opts.Prune && !opts.AddMissing && len(stats.PrunedMissing) == 0 {
		return stats, writeInPlace(dirPath, entries)
	}
	return stats, replaceDir(dirPath, perm, entries)
}

// mergeByTime inserts each of missing (sorted by time) before the first
// record of entries that is newer, keeping the order of entries.
func mergeByTime(entries, missing []dirEntry) []dirEntry {
	out := make([]dirEntry, 0, len(entries)+len(missing))
	m := 0
	for _, e := range entries {
		for e.ts > 0 && m < len(missing) && missing[m].ts < e.ts {
			out = append(out, missing[m])
			m++
		}
		out = append(out, e)
	}
	return append(out, missing[m:]...)
}

// TouchDirRecord sets the modified time of the record of postFile in the
// .DIR of board, in place.
func TouchDirRecord(bbsHome, board, postFile string, modified int64) error {
	boardDir, err := LocateBoardDir(bbsHome, board)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(boardDir, ".DIR"), os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("open .DIR failed: %w", err)
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		return fmt.Errorf("read .DIR failed: %w", err)
	}
	for off := 0; off+FileHeaderSize <= len(data); off += FileHeaderSize {
		if cString(data[off+fhdrOffFilename:off+fhdrOffFilename+fhdrLenFilename]) != postFile {
			continue
		}
		var b [4]byte
		binary.LittleEndian.PutUint32(b[:], uint32(modified))
		if _, err := f.WriteAt(b[:], int64(off+fhdrOffModified)); err != nil {
			return fmt.Errorf("write .DIR failed: %w", err)
		}
		return f.Close()
	}
	return fmt.Errorf("%s not in the .DIR of %s", postFile, board)
}

// writeInPlace writes the changed records back to where they are, which is
// possible as long as no record was removed or added.
func writeInPlace(dirPath string, entries []dirEntry) error {
	f, err := os.OpenFile(dirPath, os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("open .DIR failed: %w", err)
	}
	defer f.Close()
	for i, e := range entries {
		if !e.changed {
			continue
		}
		if _, err := f.WriteAt(e.rec, int64(i)*FileHeaderSize); err != nil {
			return fmt.Errorf("write .DIR record %d: %w", i, err)
		}
	}
	return f.Close()
}

// replaceDir writes entries to a new file and puts it in place of .DIR,
// keeping the old .DIR as .DIR.bak-<time>.
func replaceDir(dirPath string, perm os.FileMode, entries []dirEntry) error {
	tmpPath := dirPath + ".syncdir.tmp"
	f, err := os.OpenFile(tmpPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return fmt.Errorf("create %s failed: %w", tmpPath, err)
	}
	buf := make([]byte, 0, len(entries)*FileHeaderSize)
	for _, e := range entries {
		buf = append(buf, e.rec...)
	}
	if _, err := f.Write(buf); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("write %s failed: %w", tmpPath, err)
	}

	if _, err := os.Stat(dirPath); err == nil {
		bakPath := fmt.Sprintf("%s.bak-%d", dirPath, time.Now().Unix())
		// Another sync may have backed up .DIR within the same second.
		for i := 1; ; i++ {
			if _, err := os.Lstat(bakPath); os.IsNotExist(err) {
				break
			}
			bakPath = fmt.Sprintf("%s.bak-%d.%d", dirPath, time.Now().Unix(), i)
		}
		if err := os.Link(dirPath, bakPath); err != nil {
			os.Remove(tmpPath)
			return fmt.Errorf("back up .DIR to %s failed: %w", bakPath, err)
		}
	}
	if err := os.Rename(tmpPath, dirPath); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("replace .DIR failed: %w", err)
	}
	return nil
}

// importUnknownRecords imports the posts of the records in data (the old
// .DIR) that nest.svc does not have (byFile), as ImportBoard would, and
// returns the records that could not be imported, to be kept as they are
// (in a dry run, every such record). The records of the same post after
// the first are dropped, as ImportBoard skips them too.
func importUnknownRecords(st storage.Storage, opts SyncDirOptions, boardDir string, data []byte, byFile map[string]*model.Post) (kept []dirEntry, prunedMissing []PrunedRecord, imported int, err error) {
	importOpts := ImportBoardOptions{
		BBSHome: opts.BBSHome,
		Board:   opts.Board,
		IsBig5:  opts.IsBig5,
		Users:   opts.Users,
	}
	users := NewCachedResolver(opts.Users)
	seen := make(map[string]bool)
	type pending struct {
		data  *storage.ImportedPostData
		entry dirEntry
	}
	var batch []pending
	flush := func() {
		if len(batch) == 0 {
			return
		}
		items := make([]*storage.ImportedPostData, len(batch))
		for i, b := range batch {
			items[i] = b.data
		}
		if err := st.ImportPostBatch(items, ""); err != nil {
			// Keep their records rather than lose them.
			for _, b := range batch {
				kept = append(kept, b.entry)
			}
		} else {
			imported += len(batch)
		}
		batch = batch[:0]
	}
	for off := 0; off+FileHeaderSize <= len(data); off += FileHeaderSize {
		rec := data[off : off+FileHeaderSize]
		name := cString(rec[fhdrOffFilename : fhdrOffFilename+fhdrLenFilename])
		key, _ := IsSafeDeletedFilename(name)
		key = model.CanonicalPostFile(key)
		if byFile[key] != nil || seen[key] {
			continue
		}
		seen[key] = true
		if opts.PruneMissing {
			if r, ok := missingRecord(st, opts, rec, boardDir); ok {
				prunedMissing = append(prunedMissing, r)
				continue
			}
		}
		ts := stampTime(key)
		if ts == 0 {
			ts = int64(binary.LittleEndian.Uint32(rec[fhdrOffModified:]))
		}
		entry := dirEntry{rec: append([]byte(nil), rec...), ts: ts, changed: true}
		if opts.DryRun {
			kept = append(kept, entry)
			continue
		}
		job, ok := prepareRecord(rec, boardDir)
		if !ok {
			kept = append(kept, entry)
			continue
		}
		d, _, err := buildRecord(st, importOpts, users, nil, job)
		if err != nil || d == nil {
			kept = append(kept, entry)
			continue
		}
		batch = append(batch, pending{data: d, entry: entry})
		if len(batch) >= 2000 {
			flush()
		}
	}
	flush()
	return kept, prunedMissing, imported, nil
}

// missingRecord returns the .DIR record rec if it is of a post (not marked
// deleted) whose article file is not in boardDir (see PruneMissing). A
// hidden post (FILE_HIDE, or L.* of an older lock) is looked for as X.* and
// L.*, as prepareRecord does.
func missingRecord(st storage.Storage, opts SyncDirOptions, rec []byte, boardDir string) (PrunedRecord, bool) {
	job, ok := prepareRecord(rec, boardDir)
	if !ok || job.deleted {
		return PrunedRecord{}, false
	}
	decodeRecord(job.fhdr, opts.IsBig5)
	if isDeletedTitle(job.fhdr.Title) {
		return PrunedRecord{}, false
	}
	if _, err := os.Stat(job.articlePath); !os.IsNotExist(err) {
		return PrunedRecord{}, false
	}
	if opts.AllPost != "" && strings.EqualFold(opts.Board, opts.AllPost) &&
		originExists(st, opts.BBSHome, crosspostOrigin(job.fhdr.Title), job.fhdr.Filename) {
		return PrunedRecord{}, false
	}
	// The name in .DIR (e.g. L.* of a locked post), as listed.
	name := cString(rec[fhdrOffFilename : fhdrOffFilename+fhdrLenFilename])
	return PrunedRecord{File: name, Owner: job.fhdr.Owner, Title: job.fhdr.Title}, true
}

// crosspostOrigin returns the board at the end of the title of a record of
// ALLPOST ("... (board)"), or "" (as bof_bbs_crosspost_origin()).
func crosspostOrigin(title string) string {
	if !strings.HasSuffix(title, ")") {
		return ""
	}
	i := strings.LastIndexByte(title, '(')
	if i < 0 {
		return ""
	}
	board := title[i+1 : len(title)-1]
	if board == "" || len(board) > 12 || strings.ContainsAny(board, "/. ") {
		return ""
	}
	return board
}

// originExists tells if the post of file name file still is on board, in
// nest.svc (not deleted) or as a file.
func originExists(st storage.Storage, bbsHome, board, file string) bool {
	if board == "" {
		return false
	}
	if p, err := st.GetPostByCommunityFile(board, file); err == nil && p != nil {
		return !p.DeletedOrRemoved()
	}
	dir, err := LocateBoardDir(bbsHome, board)
	if err != nil {
		return false
	}
	for _, name := range []string{file, model.LockedFileName(file), model.LockedListName(file)} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return true
		}
	}
	return false
}

// rebuildDir writes .DIR from posts (see SyncDirOptions.Rebuild), plus the
// old records kept, which nest.svc does not have. data is the old .DIR,
// only used for the statistics.
func rebuildDir(st storage.Storage, opts SyncDirOptions, boardDir, dirPath string, perm os.FileMode, data []byte, posts []*model.Post, kept []dirEntry) (*SyncDirStats, error) {
	stats := &SyncDirStats{}
	old := make(map[string]bool)
	for off := 0; off < len(data); off += FileHeaderSize {
		stats.Records++
		key, _ := IsSafeDeletedFilename(cString(data[off+fhdrOffFilename : off+fhdrOffFilename+fhdrLenFilename]))
		old[model.CanonicalPostFile(key)] = true
	}

	var entries []dirEntry
	for _, p := range posts {
		if old[p.PostFile] {
			stats.Matched++
		}
		if opts.Prune && p.DeletedOrRemoved() {
			continue
		}
		if !old[p.PostFile] {
			stats.Added++
		}
		rec := make([]byte, FileHeaderSize)
		fillRecord(rec, p, opts.IsBig5)
		ts := stampTime(p.PostFile)
		if ts == 0 {
			ts = p.CreatedAt
		}
		entries = append(entries, dirEntry{rec: rec, ts: ts, changed: true})

		if p.DeletedOrRemoved() {
			continue
		}
		path := filepath.Join(boardDir, boardFileName(p))
		if _, err := os.Stat(path); err == nil {
			continue
		}
		if opts.DryRun {
			stats.Rendered++
			continue
		}
		if err := renderArticle(st, p, path, opts.IsBig5); err != nil {
			stats.AddedNoFile++
			continue
		}
		stats.Rendered++
	}
	for _, e := range kept {
		_, safeDeleted := IsSafeDeletedFilename(cString(e.rec[fhdrOffFilename : fhdrOffFilename+fhdrLenFilename]))
		if opts.Prune && safeDeleted {
			stats.Pruned++
			continue
		}
		stats.Kept++
		entries = append(entries, e)
	}
	// Posts list in ID order; ties in time keep it.
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].ts < entries[j].ts })
	stats.Updated = len(entries)

	if opts.DryRun {
		return stats, nil
	}
	return stats, replaceDir(dirPath, perm, entries)
}

// renderArticle writes the article file of p (with its comments) as
// nest.svc renders it.
func renderArticle(st storage.Storage, p *model.Post, path string, isBig5 bool) error {
	rendered, err := st.RenderFullPostText(p.ID, isBig5)
	if err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.tmp.%d", path, os.Getpid())
	if err := os.WriteFile(tmp, rendered, 0644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}
