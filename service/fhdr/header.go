// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package fhdr

import (
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Bits of fileheader_t.filemode (include/pttstruct.h); some mean one thing
// in mailboxes and another elsewhere.
const (
	FileLocal      = 0x0001 // non-mail
	FileRead       = 0x0001 // mail
	FileMarked     = 0x0002
	FileDigest     = 0x0004 // non-mail; no longer set
	FileReplied    = 0x0004 // mail
	FileBottom     = 0x0008 // non-mail
	FileMulti      = 0x0008 // mail: sent to many
	FileSolved     = 0x0010
	FileHide       = 0x0020 // gem: hidden; post: locked
	FileBM         = 0x0040 // gem: for moderators only
	FilePetition   = 0x0040 // post
	FileLegacyAnonymous = 0x0080 // deprecated: legacy anonymous file
	FileSuspicious = 0x0100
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

// Multi is fileheader_t.multi: money, or anon_uid with FileAnonymous.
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
		return fitUTF8(b, n)
	}
	return fitBig5(b, n)
}

func fitUTF8(b []byte, n int) []byte {
	if len(b) <= n {
		return b
	}
	for n > 0 && !utf8.RuneStart(b[n]) {
		n--
	}
	return b[:n]
}

func fitBig5(b []byte, n int) []byte {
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

// ListDate is the date of fileheader_t for time t ("MM/DD", local time),
// as fhdr_set_date() makes it: spaces for a time before 1993.
func ListDate(t int64) string {
	if t <= 740000000 {
		return "     "
	}
	tm := time.Unix(t, 0)
	return fmt.Sprintf("%2d/%02d", int(tm.Month())%100, tm.Day()%100)
}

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
