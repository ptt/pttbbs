// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package fhdr is fileheader_t (site/include/struct.h) for Go: the records of
// .DIR, IDLEN (the longest userid, which its owner holds), and the encodings
// of the BBS as bof asks for them (Codec, Legacy). A change of the struct is
// made here only; cbbs.CheckFileheader compares it with the C headers (the
// services call it on start, and its test).
//
// Pure Go: the stores and their tests build without cgo.
package fhdr

import "bytes"

// IDLen is IDLEN: the longest userid.
const IDLen = 12

// Size is sizeof(fileheader_t).
const Size = 128

// Offsets and sizes of the fields; a string field holds its NUL.
const (
	FilenameOff = 0
	FilenameLen = 22 // FNSIZE; then 4 reserved bytes (0)
	DownvoteOff = 26 // int16
	ModifiedOff = 28 // time4_t
	UpvoteOff   = 32 // int16; old records: the net score
	OwnerOff    = 34
	OwnerLen    = IDLen + 2 // a userid, '.' (not local) and NUL
	DateOff     = 48
	DateLen     = 6 // "MM/DD" or spaces
	TitleOff    = 54
	TitleLen    = 65  // TTLEN + 1; then pad2
	MultiOff    = 120 // uint32 union: money
	FilemodeOff = 124 // uint16
	CommentsOff = 126 // uint16
)

// Field is the string field of rec at off (n bytes), up to its NUL.
func Field(rec []byte, off, n int) []byte {
	b := rec[off : off+n]
	if i := bytes.IndexByte(b, 0); i >= 0 {
		return b[:i]
	}
	return b
}
