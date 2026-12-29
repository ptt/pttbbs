// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package fhdr

import (
	"errors"
	"strings"
	"unicode/utf8"

	"bof-site/big5uao"
)

// ErrEncoding refuses text a client sends that is not of the encoding of
// the BBS (e.g. UTF-8 to a Big5 site); the services reply its code.
var ErrEncoding = errors.New("bbs_invalid_encoding")

// Codec converts between the UTF-8 the services keep and the encodings of
// the BBS: the storage encoding of the files (contents) and the memory
// encoding of fileheader_t (titles, owners). The zero value is Big5-UAO
// for both, as the BBS is built by default. What is kept is valid UTF-8:
// a byte that is not text is kept as an escape (see escBase), so that
// nothing is lost and the encodings of the BBS get it back as it was;
// Visible shows escapes as '?'.
//
// Decode* take what clients send, which must be of the encoding (else
// ErrEncoding); Import* take files and old data, best effort: UTF-8 is
// kept as it is (left there by mistake on a Big5 site), anything else is
// read as the encoding.
type Codec struct {
	StorageUTF8 bool // STORAGE_IS_BIG5 off
	MBUTF8      bool // MB_IS_BIG5 off
}

func isASCII(b []byte) bool {
	for _, c := range b {
		if c >= 0x80 {
			return false
		}
	}
	return true
}

// escBase+b is the escape of byte b (>= 0x80) that is not text: in the
// Supplementary Private Use Area-A, which no table of Big5 maps to.
const escBase = 0xF0000

func isEscape(r rune) bool { return r >= escBase+0x80 && r <= escBase+0xFF }

// decode reads b as the encoding (utf: UTF-8, else Big5-UAO with split
// characters as SGR 66) into valid UTF-8, bytes that are not text escaped.
func decode(b []byte, utf, sgr66 bool) string {
	if isASCII(b) {
		return string(b)
	}
	var sb strings.Builder
	esc := func(c byte) { sb.WriteRune(escBase + rune(c)) }
	if utf {
		for len(b) > 0 {
			r, n := utf8.DecodeRune(b)
			if r == utf8.RuneError && n == 1 {
				esc(b[0])
			} else {
				sb.Write(b[:n])
			}
			b = b[n:]
		}
		return sb.String()
	}
	big5uao.Split(b, func(t []byte) {
		if sgr66 {
			sb.WriteString(big5uao.DecodeSGR66(t))
		} else {
			sb.WriteString(big5uao.Decode(t))
		}
	}, esc)
	return sb.String()
}

// encode is s in the encoding (utf: UTF-8, else Big5-UAO, '?' for what it
// lacks), escapes back to their bytes.
func encode(s string, utf bool) []byte {
	if !strings.ContainsFunc(s, isEscape) {
		if utf {
			return []byte(s)
		}
		return big5uao.Encode(s)
	}
	var out []byte
	start := 0
	flush := func(end int) {
		if utf {
			out = append(out, s[start:end]...)
		} else {
			out = append(out, big5uao.Encode(s[start:end])...)
		}
	}
	for i, r := range s {
		if isEscape(r) {
			flush(i)
			out = append(out, byte(r-escBase))
			start = i + utf8.RuneLen(r)
		}
	}
	flush(len(s))
	return out
}

// EscapeUTF8 is b, which should be UTF-8, with its bytes that are not
// escaped (as Import* do), for text that must not be refused.
func EscapeUTF8(b []byte) string { return decode(b, true, false) }

// Visible is s with the escapes of bytes that are not text as '?', for
// what shows UTF-8 (the web, Lemmy clients).
func Visible(s string) string {
	if !strings.ContainsFunc(s, isEscape) {
		return s
	}
	return strings.Map(func(r rune) rune {
		if isEscape(r) {
			return '?'
		}
		return r
	}, s)
}

// Escaped tells whether s keeps bytes that were not text.
func Escaped(s string) bool { return strings.ContainsFunc(s, isEscape) }

func valid(b []byte, utf bool) bool {
	if utf {
		return utf8.Valid(b)
	}
	return big5uao.Valid(b)
}

// DecodeContent is a content a client sent (storage encoding) as kept.
func (c Codec) DecodeContent(b []byte) ([]byte, error) {
	if !valid(b, c.StorageUTF8) {
		return nil, ErrEncoding
	}
	return []byte(decode(b, c.StorageUTF8, true)), nil
}

// ImportContent is a content of a file or of old data as kept.
func (c Codec) ImportContent(b []byte) []byte {
	return []byte(decode(b, c.StorageUTF8 || utf8.Valid(b), true))
}

// EscapeContent is a content in the storage encoding in UTF-8, without
// guessing: bytes that are not text are kept as escapes (escaped is true).
func (c Codec) EscapeContent(b []byte) (out []byte, escaped bool) {
	return []byte(decode(b, c.StorageUTF8, true)), !valid(b, c.StorageUTF8)
}

// EncodeContent is a content kept in the storage encoding ('?' for what
// Big5-UAO lacks, escapes as their bytes).
func (c Codec) EncodeContent(b []byte) []byte {
	if isASCII(b) || !utf8.Valid(b) {
		return b
	}
	return encode(string(b), c.StorageUTF8)
}

// DecodeText is a field of fileheader_t a client sent (memory encoding) in
// UTF-8.
func (c Codec) DecodeText(b []byte) (string, error) {
	if !valid(b, c.MBUTF8) {
		return "", ErrEncoding
	}
	return decode(b, c.MBUTF8, false), nil
}

// ImportText is a field of fileheader_t of a file or of old data in UTF-8;
// a Big5 lead byte left at the end by a cut in the middle of a character
// is dropped.
func (c Codec) ImportText(b []byte) string {
	utf := c.MBUTF8 || utf8.Valid(b)
	if !utf {
		b = trimDanglingLead(b)
	}
	return decode(b, utf, false)
}

// EscapeText is EscapeContent for a field of fileheader_t (memory
// encoding).
func (c Codec) EscapeText(b []byte) (out string, escaped bool) {
	return decode(b, c.MBUTF8, false), !valid(b, c.MBUTF8)
}

// trimDanglingLead drops a Big5 lead byte without its trail byte at the
// end of b, stepping over the characters as the decoder does.
func trimDanglingLead(b []byte) []byte {
	for i := 0; i < len(b); {
		switch {
		case b[i] < 0x80:
			i++
		case i+1 == len(b):
			return b[:i]
		case b[i+1] >= 0x40:
			i += 2
		default:
			i++
		}
	}
	return b
}

// EncodeText is s in the memory encoding, cut to at most n bytes without
// splitting a character.
func (c Codec) EncodeText(s string, n int) []byte {
	if c.MBUTF8 || isASCII([]byte(s)) {
		return fitUTF8(encode(s, true), n)
	}
	return fitBig5(encode(s, false), n)
}
