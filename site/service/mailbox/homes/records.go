// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package homes

import (
	"bof-site/fhdr"
	"bof/service/mailbox/store"
	"bof/siteapi"
)

// The names that mailbox.svc takes fit in a fileheader_t.
const (
	_ = uint(fhdr.FilenameLen - 1 - store.MaxFilenameLen)
	_ = uint(store.MaxFilenameLen - (fhdr.FilenameLen - 1))
)

// Header is the fileheader_t of r, in the memory encoding of c.
func Header(r *store.Record, c siteapi.Codec) fhdr.Header {
	var h fhdr.Header
	h.SetFilename(r.File)
	h.SetOwner(string(c.EncodeText(r.Owner, fhdr.OwnerLen-1)))
	h.SetTitle(c.EncodeText(r.Title, fhdr.TitleLen-1))
	h.SetDate(r.Date)
	h.SetModified(r.Modified)
	h.SetMulti(r.Money)
	h.SetFilemode(r.Filemode)
	return h
}

// Record takes the fields of h; bytes that are not text are escapes.
func Record(h *fhdr.Header, c siteapi.Codec) store.Record {
	r := store.Record{File: h.Filename(), Modified: h.Modified(), Money: h.Multi(), Filemode: h.Filemode()}
	var e1, e2 bool
	r.Owner, e1 = c.EscapeText([]byte(h.Owner()))
	r.Title, e2 = c.EscapeText(h.Title())
	r.Date, _ = c.EscapeText([]byte(h.Date()))
	r.Escaped = e1 || e2
	return r
}

// ReadDIR is the records of a .DIR.
func ReadDIR(b []byte, c siteapi.Codec) []store.Record {
	rs := make([]store.Record, len(b)/fhdr.Size)
	for i := range rs {
		rs[i] = Record((*fhdr.Header)(b[i*fhdr.Size:]), c)
	}
	return rs
}

// RenderDIR is the .DIR of rs.
func RenderDIR(rs []store.Record, c siteapi.Codec) []byte {
	b := make([]byte, 0, len(rs)*fhdr.Size)
	for i := range rs {
		h := Header(&rs[i], c)
		b = append(b, h[:]...)
	}
	return b
}
