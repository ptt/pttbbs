// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"bytes"
	"encoding/binary"
	"strconv"
	"strings"

	"pttbbs/fhdr"
)

// HeaderSize is sizeof(fileheader_t).
const HeaderSize = fhdr.Size

// Offsets in fileheader_t (package fhdr).
const (
	hdrFilenameLen = fhdr.FilenameLen
	hdrModifiedOff = fhdr.ModifiedOff
	hdrOwnerOff    = fhdr.OwnerOff
	hdrOwnerLen    = fhdr.OwnerLen
	hdrDateOff     = fhdr.DateOff
	hdrDateLen     = fhdr.DateLen
	hdrTitleOff    = fhdr.TitleOff
	hdrTitleLen    = fhdr.TitleLen
	hdrMultiOff    = fhdr.MultiOff
	hdrFilemodeOff = fhdr.FilemodeOff
)

// Filemode bits of mails.
const (
	FileRead    = 0x0001 // FILE_READ
	FileMarked  = 0x0002 // FILE_MARKED
	FileReplied = 0x0004 // FILE_REPLIED
	FileMulti   = 0x0008 // FILE_MULTI
)

// Header is a fileheader_t as in .DIR, in the memory encoding.
type Header [HeaderSize]byte

func cstr(b []byte) []byte {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		return b[:i]
	}
	return b
}

func setCStr(dst []byte, s []byte) {
	clear(dst)
	copy(dst[:len(dst)-1], s)
}

// Filename is the M.* file name.
func (h *Header) Filename() string { return string(cstr(h[:hdrFilenameLen])) }

// SetFilename sets the file name.
func (h *Header) SetFilename(name string) { setCStr(h[:hdrFilenameLen], []byte(name)) }

// Owner is the sender as shown in the listing.
func (h *Header) Owner() string { return string(cstr(h[hdrOwnerOff : hdrOwnerOff+hdrOwnerLen])) }

// SetOwner sets the owner.
func (h *Header) SetOwner(owner string) {
	setCStr(h[hdrOwnerOff:hdrOwnerOff+hdrOwnerLen], []byte(owner))
}

// Title is the title, in the memory encoding.
func (h *Header) Title() []byte { return cstr(h[hdrTitleOff : hdrTitleOff+hdrTitleLen]) }

// SetTitle sets the title.
func (h *Header) SetTitle(title []byte) { setCStr(h[hdrTitleOff:hdrTitleOff+hdrTitleLen], title) }

// Date is the date shown in the listing ("MM/DD").
func (h *Header) Date() string { return string(cstr(h[hdrDateOff : hdrDateOff+hdrDateLen])) }

// SetDate sets the date.
func (h *Header) SetDate(d string) { setCStr(h[hdrDateOff:hdrDateOff+hdrDateLen], []byte(d)) }

// Modified is the time4_t of the last change.
func (h *Header) Modified() int64 {
	return int64(binary.LittleEndian.Uint32(h[hdrModifiedOff:]))
}

// SetModified sets the modified time.
func (h *Header) SetModified(t int64) {
	binary.LittleEndian.PutUint32(h[hdrModifiedOff:], uint32(t))
}

// Multi is fileheader_t.multi (a union; money for mails).
func (h *Header) Multi() uint32 { return binary.LittleEndian.Uint32(h[hdrMultiOff:]) }

// SetMulti sets fileheader_t.multi.
func (h *Header) SetMulti(v uint32) { binary.LittleEndian.PutUint32(h[hdrMultiOff:], v) }

// Filemode is fileheader_t.filemode.
func (h *Header) Filemode() uint16 { return binary.LittleEndian.Uint16(h[hdrFilemodeOff:]) }

// SetFilemode sets the filemode.
func (h *Header) SetFilemode(m uint16) { binary.LittleEndian.PutUint16(h[hdrFilemodeOff:], m) }

// ValidMailbox tells whether name is a BBS userid (is_validuserid()).
func ValidMailbox(name string) bool {
	if len(name) < 2 || len(name) > fhdr.IDLen || !isAlpha(name[0]) {
		return false
	}
	for i := 1; i < len(name); i++ {
		if !isAlpha(name[i]) && (name[i] < '0' || name[i] > '9') {
			return false
		}
	}
	return true
}

func isAlpha(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// ValidFilename tells whether name may name a mail file in a home.
func ValidFilename(name string) bool {
	if name == "" || len(name) >= hdrFilenameLen || name[0] == '.' {
		return false
	}
	for i := 0; i < len(name); i++ {
		if c := name[i]; c <= ' ' || c == '/' || c >= 0x7f {
			return false
		}
	}
	return true
}

// fileTime is the time in a name like M.1120582370.A.1EA, or 0.
func fileTime(name string) int64 {
	rest, ok := strings.CutPrefix(name, "M.")
	if !ok {
		return 0
	}
	digits, _, _ := strings.Cut(rest, ".")
	t, err := strconv.ParseInt(digits, 10, 64)
	if err != nil || t <= 0 {
		return 0
	}
	return t
}
