// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package legacy

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"pttbbs/gem/storage"
)

// DigestDir and digest titles match GEM_DIGEST_DIR / GEM_DIGEST_TITLE in
// include/common.h and digest_item() in common/bbs/gem_digest.c (Big5;
// storage.Store.Text).
const DigestDir = "DIGEST"

var (
	digestDirTitle    = []byte("\xa1\xbb [\xa4\xe5\xbaK]")
	digestTitlePrefix = []byte("\xa1\xba ")
)

// ImportDigestOptions controls ImportDigest.
type ImportDigestOptions struct {
	BBSHome string
	Board   string // board name (without "board:" prefix)
	Dir     string // board directory (default $BBSHOME/boards/<c>/<Board>)
	Workers int
	Logf    func(format string, args ...any)
	Stop    <-chan struct{}
}

// DigestStats counts the outcome of ImportDigest.
type DigestStats struct {
	Total    int
	Added    int
	Existing int
	Missing  int
	Errors   int
	Bytes    int64
}

func (s DigestStats) String() string {
	return fmt.Sprintf("total=%d added=%d existing=%d missing=%d errors=%d bytes=%d",
		s.Total, s.Added, s.Existing, s.Missing, s.Errors, s.Bytes)
}

func digestBoardDir(bbsHome, board string) string {
	if board == "" {
		return ""
	}
	return filepath.Join(bbsHome, "boards", board[:1], board)
}

func digestItemHeader(st *storage.Store, post *storage.Header, name string) storage.Header {
	var h storage.Header
	h.SetName(name)
	h.SetOwner(post.Owner())
	h.SetDate(post.Date())
	prefix := st.Text(digestTitlePrefix)
	title := make([]byte, 0, len(prefix)+len(post.Title()))
	title = append(title, prefix...)
	title = append(title, post.Title()...)
	h.SetTitle(title)
	return h
}

func digestDirHeader(st *storage.Store, now time.Time) storage.Header {
	var h storage.Header
	h.SetName(DigestDir)
	h.SetOwner("SYSOP")
	h.SetTitle(st.Text(digestDirTitle))
	h.SetDate(fmt.Sprintf("%2d/%02d", int(now.Month()), now.Day()))
	return h
}

// ImportDigest imports a board's legacy digest (.Names and its G.*/M.* files)
// into the DIGEST directory of board:<Board> in batches, avoiding O(N^2)
// listing rewrites and skipping entries already in DIGEST without reading them.
func ImportDigest(st *storage.Store, opts ImportDigestOptions) (DigestStats, error) {
	if opts.Board == "" {
		return DigestStats{}, fmt.Errorf("empty board name")
	}
	root := "board:" + opts.Board
	if !storage.ValidRoot(root) {
		return DigestStats{}, fmt.Errorf("invalid board %q", opts.Board)
	}
	dir := opts.Dir
	if dir == "" {
		dir = digestBoardDir(opts.BBSHome, opts.Board)
	}
	workers := opts.Workers
	if workers <= 0 {
		workers = 8
	}

	headers, err := readDIR(filepath.Join(dir, ".Names"))
	if err != nil {
		return DigestStats{}, err
	}
	if len(headers) == 0 {
		return DigestStats{}, nil
	}

	seen := map[string]bool{}
	if l, err := st.List(root, []string{DigestDir}); err == nil {
		for i := range l.Entries {
			seen[l.Entries[i].Name()] = true
		}
	}

	type job struct {
		path  string
		size  int64
		mtime int64
		hdr   storage.Header
		data  []byte
		hash  storage.BlobID
		err   error
	}

	var stats DigestStats
	stats.Total = len(headers)
	var jobs []*job

	for i := range headers {
		orig := headers[i].Name()
		if orig == "" {
			continue
		}
		fpath := filepath.Join(dir, orig)
		fi, err := os.Stat(fpath)
		if err != nil || !fi.Mode().IsRegular() {
			stats.Missing++
			continue
		}
		name := orig
		if name[0] == 'G' || name[0] == 'L' {
			name = "M" + name[1:]
		}
		if !storage.ValidName(name) {
			stats.Errors++
			continue
		}
		if seen[name] {
			stats.Existing++
			continue
		}
		seen[name] = true
		jobs = append(jobs, &job{
			path:  fpath,
			size:  fi.Size(),
			mtime: fi.ModTime().Unix(),
			hdr:   digestItemHeader(st, &headers[i], name),
		})
	}
	if len(jobs) == 0 {
		return stats, nil
	}

	dirHdr := digestDirHeader(st, time.Now())
	for start := 0; start < len(jobs); {
		select {
		case <-opts.Stop:
			return stats, ErrStopped
		default:
		}
		end := start
		var batchBytes int64
		for end < len(jobs) && (end == start || batchBytes < flushBytes) {
			batchBytes += jobs[end].size
			end++
		}
		group := jobs[start:end]

		var wg sync.WaitGroup
		sem := make(chan struct{}, workers)
		for _, j := range group {
			wg.Add(1)
			sem <- struct{}{}
			go func(j *job) {
				defer func() { <-sem; wg.Done() }()
				b, err := os.ReadFile(j.path)
				if err != nil {
					j.err = err
					return
				}
				j.data = b
				j.hash = storage.HashContent(b)
			}(j)
		}
		wg.Wait()

		var entries []storage.Entry
		var hashes []storage.BlobID
		var datas [][]byte
		for _, j := range group {
			if j.err != nil {
				stats.Errors++
				if opts.Logf != nil {
					opts.Logf("read %s: %v", j.path, j.err)
				}
				continue
			}
			entries = append(entries, storage.Entry{Header: j.hdr, Kind: storage.KindFile, Mtime: j.mtime})
			hashes = append(hashes, j.hash)
			datas = append(datas, j.data)
			stats.Bytes += int64(len(j.data))
		}
		if len(entries) > 0 {
			staged, err := st.StageBlobs(hashes, datas)
			if err != nil {
				return stats, err
			}
			added, existing, err := st.AppendStagedFiles(root, DigestDir, dirHdr, entries, staged, datas)
			if err != nil {
				return stats, err
			}
			stats.Added += added
			stats.Existing += existing
		}
		for _, j := range group {
			j.data = nil
		}
		start = end
	}
	return stats, nil
}
