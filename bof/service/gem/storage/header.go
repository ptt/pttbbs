// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"bytes"

	"bof/lib/flags"
	"bof/lib/svctext"
	"bof/siteapi"
)

// MaxNameLen is the longest name, as the records of the BBS have room for.
const MaxNameLen = 21

// Meta is what an entry keeps of its record, as fields: texts are UTF-8
// (bof/lib/svctext) and not cut to the sizes of the records of the BBS.
type Meta struct {
	Name     string // ASCII; a bad one as it was
	Owner    string
	Title    string
	Date     string // "MM/DD" as listed, or spaces
	Filemode uint16
	Modified int64  // last change
	Multi    uint32 // money, as it is
	// Of a post copied in, as they were.
	Upvote, Downvote int16
	Comments         uint16
	// Published is when the entry was made (collected), as Lemmy's
	// published: the date listed is of it. 0: unknown (Date is listed).
	Published int64
}

// ListDate is the date listed: of Published, else Date as it was kept.
func (m *Meta) ListDate() string {
	if m.Published > 0 {
		return svctext.ListDate(m.Published)
	}
	return m.Date
}

// Hidden tells whether the entry is hidden (FILE_HIDE).
func (m *Meta) Hidden() bool { return m.Filemode&flags.BBSGemHidden != 0 }

// ModeratorOnly tells whether only moderators see the entry (FILE_BM).
func (m *Meta) ModeratorOnly() bool { return m.Filemode&flags.BBSGemModeratorOnly != 0 }

// Marked tells whether the entry is marked (FILE_MARKED).
func (m *Meta) Marked() bool { return m.Filemode&flags.BBSGemMarked != 0 }

// SetFrom takes what a client gives in sent (all but an empty name). A
// text that is the kept one as a record of the BBS has it is kept, so that
// what a record has no room for is not cut by a change of another field.
func (m *Meta) SetFrom(sent *Meta, c siteapi.Codec) {
	out := *sent
	out.Published = m.Published // not the client's
	if out.Name == "" {
		out.Name = m.Name
	}
	for _, f := range []struct {
		kept, sent *string
		n          int
	}{
		{&m.Owner, &out.Owner, siteapi.SiteLimits.ActorNameMaxLength + 1}, // "." of who is not local
		{&m.Title, &out.Title, siteapi.SiteLimits.MaxPostTitleLength},
		{&m.Date, &out.Date, len("MM/DD")},
	} {
		if *f.sent != *f.kept && bytes.Equal(c.EncodeText(*f.kept, f.n), c.EncodeText(*f.sent, f.n)) {
			*f.sent = *f.kept
		}
	}
	*m = out
}
