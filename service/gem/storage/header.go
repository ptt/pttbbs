// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"bytes"

	"pttbbs/fhdr"
)

// HeaderSize is sizeof(fileheader_t).
const HeaderSize = fhdr.Size

// Header is a fileheader_t as in .DIR and on the wire, in the memory
// encoding of the BBS; the database keeps Meta instead.
type Header = fhdr.Header

// Codec converts the texts of the wire, of files and of .DIR (the
// encodings of the BBS) from and to the UTF-8 kept.
type Codec = fhdr.Codec

// Filemode bits of the gem area.
const (
	FileHide = fhdr.FileHide // hidden
	FileBM   = fhdr.FileBM   // for moderators only
)

// MaxNameLen is the longest name: fileheader_t.filename holds it and its
// NUL.
const MaxNameLen = fhdr.FilenameLen - 1

// FitText cuts b to at most n bytes without splitting a character.
func FitText(b []byte, n int) []byte { return fhdr.FitText(b, n) }

// Text is a Big5 literal of the code (e.g. a title gem.svc makes) as kept.
func Text(big5 []byte) string { return fhdr.Codec{}.ImportText(big5) }

// Meta is what an entry keeps of its fileheader_t, as fields: texts are
// UTF-8 and not cut to the sizes of fileheader_t, which only Header (the
// wire and .DIR) has. Bytes after the NUL of a field and padding are not
// kept.
type Meta struct {
	Name     string // fileheader_t.filename (ASCII; a bad one as it was)
	Owner    string
	Title    string
	Date     string // "MM/DD" as listed, or spaces
	Filemode uint16
	Modified int64  // fileheader_t.modified
	Multi    uint32 // fileheader_t.multi (money, anon_uid), as it is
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
		return fhdr.ListDate(m.Published)
	}
	return m.Date
}

// importPublished is when an entry of a .DIR was made: the time in its
// name (stampfile), else its modified time, else 0.
func importPublished(h *Header) int64 {
	if t := fhdr.StampTime(h.Filename()); t > 0 {
		return t
	}
	if t := h.Modified(); t > 740000000 {
		return t
	}
	return 0
}

// Hidden tells whether the entry is hidden (FILE_HIDE).
func (m *Meta) Hidden() bool { return m.Filemode&FileHide != 0 }

// ModeratorOnly tells whether only moderators see the entry (FILE_BM).
func (m *Meta) ModeratorOnly() bool { return m.Filemode&FileBM != 0 }

// Marked tells whether the entry is marked (FILE_MARKED).
func (m *Meta) Marked() bool { return m.Filemode&fhdr.FileMarked != 0 }

// ImportMeta takes the fields of h, of a .DIR or old data; bytes that are
// not text are kept as escapes (Codec.EscapeText).
func ImportMeta(h *Header, c Codec) Meta {
	m := Meta{Name: h.Filename()}
	m.Owner, _ = c.EscapeText([]byte(h.Owner()))
	m.Title, _ = c.EscapeText(h.Title())
	m.Date, _ = c.EscapeText([]byte(h.Date()))
	m.setNumbers(h)
	m.Published = importPublished(h)
	return m
}

func (m *Meta) setNumbers(h *Header) {
	m.Filemode = h.Filemode()
	m.Modified = h.Modified()
	m.Multi = h.Multi()
	m.Upvote = h.Upvote()
	m.Downvote = h.Downvote()
	m.Comments = h.Comments()
}

// SetFromHeader takes what a client gives in h (all but an empty name);
// bytes that are not text are kept as escapes (escaped tells). A text it
// gives as Header renders it is kept, so that a title longer than
// fileheader_t (or with what Big5 lacks) is not cut by a change of
// another field.
func (m *Meta) SetFromHeader(h *Header, c Codec) (escaped bool) {
	out := *m
	if n := h.Filename(); n != "" {
		out.Name = n
	}
	for _, f := range []struct {
		s *string
		b []byte
		n int
	}{
		{&out.Owner, []byte(h.Owner()), fhdr.OwnerLen - 1},
		{&out.Title, h.Title(), fhdr.TitleLen - 1},
		{&out.Date, []byte(h.Date()), fhdr.DateLen - 1},
	} {
		if bytes.Equal(c.EncodeText(*f.s, f.n), f.b) {
			continue
		}
		s, e := c.EscapeText(f.b)
		*f.s, escaped = s, escaped || e
	}
	out.setNumbers(h)
	*m = out
	return escaped
}

// Header renders the fileheader_t of m in the memory encoding of c, as
// .DIR holds it.
func (m *Meta) Header(c Codec) Header {
	var h Header
	h.SetFilename(m.Name)
	h.SetOwner(string(c.EncodeText(m.Owner, fhdr.OwnerLen-1)))
	h.SetDate(string(c.EncodeText(m.ListDate(), fhdr.DateLen-1)))
	h.SetTitle(c.EncodeText(m.Title, fhdr.TitleLen-1))
	h.SetFilemode(m.Filemode)
	h.SetModified(m.Modified)
	h.SetMulti(m.Multi)
	h.SetUpvote(m.Upvote)
	h.SetDownvote(m.Downvote)
	h.SetComments(m.Comments)
	return h
}

// RenderDIR is the .DIR of entries: their fileheader_t in the memory
// encoding of c, in order.
func RenderDIR(entries []Entry, c Codec) []byte {
	b := make([]byte, 0, len(entries)*HeaderSize)
	for i := range entries {
		h := entries[i].Meta.Header(c)
		b = append(b, h[:]...)
	}
	return b
}
