// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package fhdr

import (
	"encoding/binary"
	"strconv"
	"strings"
	"unicode/utf8"

	"bof/lib/svctext"
)

// Header is a fileheader_t as in .DIR and on the wire, its texts in the
// memory encoding of the BBS.
type Header [Size]byte

var le = binary.LittleEndian

func setField(dst, s []byte) {
	clear(dst)
	copy(dst, FitText(s, len(dst)-1))
}

// Filename is fileheader_t.filename.
func (h *Header) Filename() string { return string(Field(h[:], FilenameOff, FilenameLen)) }

// SetFilename sets fileheader_t.filename (cut to FilenameLen-1 bytes).
func (h *Header) SetFilename(name string) {
	clear(h[FilenameOff : FilenameOff+FilenameLen])
	copy(h[FilenameOff:FilenameOff+FilenameLen-1], name)
}

// Owner is fileheader_t.owner.
func (h *Header) Owner() string { return string(Field(h[:], OwnerOff, OwnerLen)) }

// SetOwner sets fileheader_t.owner (cut, see FitText).
func (h *Header) SetOwner(owner string) { setField(h[OwnerOff:OwnerOff+OwnerLen], []byte(owner)) }

// Title is fileheader_t.title.
func (h *Header) Title() []byte { return Field(h[:], TitleOff, TitleLen) }

// SetTitle sets fileheader_t.title (cut, see FitText).
func (h *Header) SetTitle(title []byte) { setField(h[TitleOff:TitleOff+TitleLen], title) }

// Date is fileheader_t.date ("MM/DD" or spaces).
func (h *Header) Date() string { return string(Field(h[:], DateOff, DateLen)) }

// SetDate sets fileheader_t.date.
func (h *Header) SetDate(date string) { setField(h[DateOff:DateOff+DateLen], []byte(date)) }

// Modified is fileheader_t.modified, a time4_t (unsigned: past 2038).
func (h *Header) Modified() int64 { return int64(le.Uint32(h[ModifiedOff:])) }

// SetModified sets fileheader_t.modified (time_to_time4).
func (h *Header) SetModified(t int64) { le.PutUint32(h[ModifiedOff:], uint32(t)) }

// Upvote is fileheader_t.upvote; old records: the net score.
func (h *Header) Upvote() int16 { return int16(le.Uint16(h[UpvoteOff:])) }

// SetUpvote sets fileheader_t.upvote.
func (h *Header) SetUpvote(v int16) { le.PutUint16(h[UpvoteOff:], uint16(v)) }

// Downvote is fileheader_t.downvote.
func (h *Header) Downvote() int16 { return int16(le.Uint16(h[DownvoteOff:])) }

// SetDownvote sets fileheader_t.downvote.
func (h *Header) SetDownvote(v int16) { le.PutUint16(h[DownvoteOff:], uint16(v)) }

// Multi is fileheader_t.multi: money.
func (h *Header) Multi() uint32 { return le.Uint32(h[MultiOff:]) }

// SetMulti sets fileheader_t.multi.
func (h *Header) SetMulti(v uint32) { le.PutUint32(h[MultiOff:], v) }

// Filemode is fileheader_t.filemode.
func (h *Header) Filemode() uint16 { return le.Uint16(h[FilemodeOff:]) }

// SetFilemode sets fileheader_t.filemode.
func (h *Header) SetFilemode(m uint16) { le.PutUint16(h[FilemodeOff:], m) }

// Comments is fileheader_t.comments.
func (h *Header) Comments() uint16 { return le.Uint16(h[CommentsOff:]) }

// SetComments sets fileheader_t.comments.
func (h *Header) SetComments(n uint16) { le.PutUint16(h[CommentsOff:], n) }

// FitText cuts b to at most n bytes without splitting a character (of
// UTF-8 when b is UTF-8, else of Big5).
func FitText(b []byte, n int) []byte {
	if utf8.Valid(b) {
		return svctext.Fit(b, n)
	}
	return fitDBCS(b, n)
}

func fitDBCS(b []byte, n int) []byte {
	if len(b) <= n {
		return b
	}
	i := 0
	for i < n {
		w := 1
		if b[i] >= 0x80 {
			w = 2
		}
		if i+w > n {
			break
		}
		i += w
	}
	return b[:i]
}

// ListDate is the date of fileheader_t for time t, as fhdr_set_date() makes it.
func ListDate(t int64) string { return svctext.ListDate(t) }

// StampTime is the time in a file name made by stampfile() ("M.<time>.A..."),
// or 0 (none, or before 1993: not a time).
func StampTime(name string) int64 {
	rest, ok := strings.CutPrefix(name, "M.")
	if !ok {
		return 0
	}
	digits, _, _ := strings.Cut(rest, ".")
	t, err := strconv.ParseInt(digits, 10, 64)
	if err != nil || t <= 740000000 {
		return 0
	}
	return t
}
