// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package fhdr

import (
	"strings"
	"unicode/utf8"

	"bof-site/big5uao"
	"bof/lib/svctext"
)

// Codec is the siteapi.Codec of the BBS: the storage encoding of the files
// (contents) and the memory encoding of fileheader_t (titles, owners). The
// zero value is Big5-UAO for both, as the BBS is built by default.
type Codec struct {
	StorageUTF8 bool // STORAGE_IS_BIG5 off
	MBUTF8      bool // MB_IS_BIG5 off
}

// Legacy is the siteapi.LegacyText of the BBS: Big5-UAO.
type Legacy struct{ Codec }

func NewLegacy() Legacy { return Legacy{} }

func (Legacy) Show(b []byte) string { return show(b) }
func (Legacy) IsText(b []byte) bool { return big5uao.IsBig5UAO(b) }

var (
	utf  svctext.UTF8
	show = big5uao.DecodeSGR66
)

func encode(s string) []byte { return svctext.Encode(s, big5uao.Encode) }

func isText(b []byte) bool { return big5uao.Valid(b) }

func isASCII(b []byte) bool {
	for _, c := range b {
		if c >= 0x80 {
			return false
		}
	}
	return true
}

// decode reads Big5-UAO by text (show: characters in two colors as SGR 66),
// what is no text as escapes.
func decode(b []byte, text func([]byte) string) string {
	if isASCII(b) {
		return string(b)
	}
	var sb strings.Builder
	big5uao.Split(b, func(t []byte) { sb.WriteString(text(t)) },
		func(c byte) { sb.WriteRune(svctext.Escape(c)) })
	return sb.String()
}

func decodeText(b []byte) string { return decode(b, big5uao.Decode) }

func (c Codec) EscapeContent(b []byte) (out []byte, escaped bool) {
	if c.StorageUTF8 {
		return utf.EscapeContent(b)
	}
	return []byte(decode(b, show)), !isText(b)
}

func (c Codec) EscapeText(b []byte) (out string, escaped bool) {
	if c.MBUTF8 {
		return utf.EscapeText(b)
	}
	return decodeText(b), !isText(b)
}

func (c Codec) ImportContent(b []byte) []byte {
	if c.StorageUTF8 || utf8.Valid(b) {
		return utf.ImportContent(b)
	}
	return []byte(decode(b, show))
}

func (c Codec) ImportText(b []byte) string {
	if c.MBUTF8 || utf8.Valid(b) {
		return utf.ImportText(b)
	}
	return decodeText(trimDanglingLead(b))
}

func (c Codec) EncodeContent(b []byte) []byte {
	if c.StorageUTF8 {
		return utf.EncodeContent(b)
	}
	if isASCII(b) || !utf8.Valid(b) {
		return b
	}
	return encode(string(b))
}

func (c Codec) EncodeText(s string, n int) []byte {
	if c.MBUTF8 {
		return utf.EncodeText(s, n)
	}
	return fitDBCS(encode(s), n)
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
