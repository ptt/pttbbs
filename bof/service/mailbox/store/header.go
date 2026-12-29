// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package store

import (
	"bytes"
	"strconv"
	"strings"

	"bof-site/fhdr"
)

// HeaderSize is sizeof(fileheader_t).
const HeaderSize = fhdr.Size

// Header is a fileheader_t as in .DIR and on the wire, in the memory
// encoding.
type Header = fhdr.Header

// Filemode bits of mails.
const (
	FileRead    = fhdr.FileRead
	FileMarked  = fhdr.FileMarked
	FileReplied = fhdr.FileReplied
	FileMulti   = fhdr.FileMulti
)

func cstr(b []byte) []byte {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		return b[:i]
	}
	return b
}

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
	if name == "" || len(name) >= fhdr.FilenameLen || name[0] == '.' {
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
