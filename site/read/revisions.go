// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package read

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"bof-site/big5uao"
)

const maxRevisionSize = 4 << 20

// Revision is a version of a post kept in the time capsule of its board
// (common/bof/files/timecap.c): from before nest.svc, or on a site without it.
type Revision struct {
	Number   int // from 1
	EditedAt int64
}

// capsule is where the versions of a file are, without their extension.
func (s *Reader) capsule(board, file string) (string, bool) {
	b, ok := s.shm.FindBoard(board)
	if !ok || file == "" || file[0] == '.' || strings.ContainsAny(file, "/\x00") {
		return "", false
	}
	return s.boardPath(b.Name(), filepath.Join(".timecap", file)), true
}

// Revisions lists the versions of a post, oldest first. It does not check
// who asks.
func (s *Reader) Revisions(board, file string) []Revision {
	base, ok := s.capsule(board, file)
	if !ok {
		return nil
	}
	return revisions(base)
}

func revisions(base string) []Revision {
	// Its size is how many there are.
	st, err := os.Stat(base + ".rev")
	if err != nil || st.Size() > 1<<16 {
		return nil
	}
	out := make([]Revision, st.Size())
	for i := range out {
		out[i].Number = i + 1
		if st, err := os.Stat(revisionFile(base, i+1)); err == nil {
			out[i].EditedAt = st.ModTime().Unix()
		}
	}
	return out
}

func revisionFile(base string, number int) string { return fmt.Sprintf("%s.%03d", base, number) }

// Revision is what a version of a post says.
func (s *Reader) Revision(board, file string, number int) (string, error) {
	base, ok := s.capsule(board, file)
	if !ok || number <= 0 {
		return "", errNoPost
	}
	data, err := os.ReadFile(revisionFile(base, number))
	if err != nil || len(data) > maxRevisionSize {
		return "", errNoPost
	}
	return big5uao.DecodeSGR66(data), nil
}

// RevisionHead reads up to maxBytes of a version of a post on a line boundary.
func (s *Reader) RevisionHead(board, file string, number int, maxBytes int64) (FileChunk, error) {
	base, ok := s.capsule(board, file)
	if !ok || number <= 0 {
		return FileChunk{}, errNoPost
	}
	p := revisionFile(base, number)
	if _, err := os.Stat(p); err != nil {
		return FileChunk{}, errNoPost
	}
	return readFileHead(p, maxBytes)
}
