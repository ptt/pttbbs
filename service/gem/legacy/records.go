// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package legacy

import (
	"bof-site/fhdr"
	"bof/service/gem/storage"
	"bof/siteapi"
)

// The names that gem.svc takes fit in a fileheader_t.
const (
	_ = uint(fhdr.FilenameLen - 1 - storage.MaxNameLen)
	_ = uint(storage.MaxNameLen - (fhdr.FilenameLen - 1))
)

// Text is a Big5 literal of the code (e.g. a title mandex made) as kept.
func Text(big5 []byte) string { return fhdr.Codec{}.ImportText(big5) }

// importPublished is when an entry of a .DIR was made: the time in its
// name (stampfile), else its modified time, else 0.
func importPublished(h *fhdr.Header) int64 {
	if t := fhdr.StampTime(h.Filename()); t > 0 {
		return t
	}
	if t := h.Modified(); t > 740000000 {
		return t
	}
	return 0
}

// ImportMeta takes the fields of h, of a .DIR or old data; bytes that are
// not text are kept as escapes.
func ImportMeta(h *fhdr.Header, c siteapi.Codec) storage.Meta {
	m := storage.Meta{Name: h.Filename(), Filemode: h.Filemode(), Modified: h.Modified(), Multi: h.Multi(),
		Upvote: h.Upvote(), Downvote: h.Downvote(), Comments: h.Comments(), Published: importPublished(h)}
	m.Owner, _ = c.EscapeText([]byte(h.Owner()))
	m.Title, _ = c.EscapeText(h.Title())
	m.Date, _ = c.EscapeText([]byte(h.Date()))
	return m
}

// Header renders the fileheader_t of m in the memory encoding of c, as
// .DIR holds it.
func Header(m *storage.Meta, c siteapi.Codec) fhdr.Header {
	var h fhdr.Header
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

// RenderDIR is the .DIR of entries, in order.
func RenderDIR(entries []storage.Entry, c siteapi.Codec) []byte {
	b := make([]byte, 0, len(entries)*fhdr.Size)
	for i := range entries {
		h := Header(&entries[i].Meta, c)
		b = append(b, h[:]...)
	}
	return b
}

// Records is storage.OldRecords: fileheader_t.
type Records struct{}

func (Records) Size() int { return fhdr.Size }

func (Records) Meta(rec []byte, c siteapi.Codec) storage.Meta {
	return ImportMeta((*fhdr.Header)(rec), c)
}
