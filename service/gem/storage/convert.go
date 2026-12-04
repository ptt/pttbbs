// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

// Converting the contents of a database in place. Contents are many (PTT2:
// 45 million) and few change (4% for SGR 66), so it may take two steps:
//
//   - PlanConvert reads a backup while the site runs and keeps only what
//     changes, keyed by the hash of the old content, in a Patch; it may be
//     run again on a newer backup to add the contents made since.
//   - ApplyPatchByRoot, through a running gem.svc or on a database nobody
//     else has open, writes those contents into the database, converts the
//     ones made after the plan, and rewrites the listings that refer to
//     them, unit by unit (byroot.go). Listings keep their IDs, so trees
//     shared by copies stay shared; only the files and byte totals above
//     them change.
//
// A direct patch (Patch.SetDirect) has nothing planned: ApplyPatchByRoot
// then reads and converts every content itself.
//
// Contents are keyed by their hash, so a patch made from a backup is right
// for the database however it changed since: a content changed since has
// another hash.

import (
	"fmt"
)

// ConvertStats tells what PlanConvert or ApplyPatchByRoot did.
type ConvertStats struct {
	Blobs    uint64 // contents read
	Changed  uint64 // contents that change
	Merged   uint64 // changed into a content stored already
	BytesIn  uint64 // of the contents read
	BytesOut uint64 // of the contents written
	Listings uint64 // listings read
	Updated  uint64 // listings rewritten
	Missing  uint64 // contents not whole: in the backup (left to apply), or in the database (left as they are)
}

func (s ConvertStats) String() string {
	out := fmt.Sprintf("contents=%d changed=%d merged=%d bytes=%d->%d listings=%d updated=%d",
		s.Blobs, s.Changed, s.Merged, s.BytesIn, s.BytesOut, s.Listings, s.Updated)
	if s.Missing > 0 {
		out += fmt.Sprintf(" missing=%d", s.Missing)
	}
	return out
}

// convertBatchSize is when a batch of a conversion is committed.
const convertBatchSize = 64 << 20

// newBlob is what an old content became.
type newBlob struct {
	hash BlobID
	size uint64
}

func sayer(progress func(string)) func(string, ...any) {
	return func(format string, args ...any) {
		if progress != nil {
			progress(fmt.Sprintf(format, args...))
		}
	}
}
