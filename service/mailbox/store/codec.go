// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package store

import (
	"unicode/utf8"

	"pttbbs/big5uao"
)

// Codec converts between the UTF-8 the database keeps and the encodings of
// the BBS: the storage encoding of the files (contents) and the memory
// encoding of fileheader_t (titles, owners). The zero value is Big5-UAO
// for both, as the BBS is built by default.
type Codec struct {
	StorageUTF8 bool // STORAGE_IS_BIG5 off
	MBUTF8      bool // MB_IS_BIG5 off
}

// ContentIn is a content of the storage encoding in UTF-8; a character
// split by an ANSI color (two colors) becomes SGR 66, as nest.svc keeps it.
func (c Codec) ContentIn(b []byte) []byte {
	if c.StorageUTF8 {
		return append([]byte{}, b...)
	}
	return []byte(big5uao.DecodeSGR66(b))
}

// ContentOut is a UTF-8 content in the storage encoding ('?' for what
// Big5-UAO lacks).
func (c Codec) ContentOut(b []byte) []byte {
	if c.StorageUTF8 {
		return append([]byte{}, b...)
	}
	return big5uao.Encode(string(b))
}

// TextIn is a field of fileheader_t (memory encoding) in UTF-8.
func (c Codec) TextIn(b []byte) string {
	if c.MBUTF8 {
		return string(b)
	}
	return big5uao.Decode(b)
}

// TextOut is s in the memory encoding, cut to at most n bytes without
// splitting a character.
func (c Codec) TextOut(s string, n int) []byte {
	if c.MBUTF8 {
		for len(s) > n {
			_, size := utf8.DecodeLastRuneInString(s)
			s = s[:len(s)-size]
		}
		return []byte(s)
	}
	b := big5uao.Encode(s)
	i := 0
	for i < len(b) {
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
