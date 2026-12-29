// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package sitetest is a site for the tests of bof, with an encoding that is
// not UTF-8: the Big5 of the WHATWG, without characters in two colors. Tests
// of how a BBS reads its own data are in site.
package sitetest

import (
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/traditionalchinese"

	"bof/lib/svctext"
)

// Big5 is a siteapi.LegacyText.
type Big5 struct{}

func decode(b []byte) string {
	var sb strings.Builder
	for len(b) > 0 {
		n := 1
		if b[0] >= 0x80 && len(b) > 1 {
			n = 2
		}
		s, _ := traditionalchinese.Big5.NewDecoder().Bytes(b[:n])
		switch {
		case b[0] < 0x80:
			sb.WriteByte(b[0])
		case n == 1 || strings.ContainsRune(string(s), utf8.RuneError):
			n = 1
			sb.WriteRune(svctext.Escape(b[0]))
		default:
			sb.Write(s)
		}
		b = b[n:]
	}
	return sb.String()
}

func encode(s string) []byte {
	var out []byte
	for _, r := range s {
		b, err := traditionalchinese.Big5.NewEncoder().Bytes([]byte(string(r)))
		if err != nil {
			b = []byte("?")
		}
		out = append(out, b...)
	}
	return out
}

func (Big5) EscapeText(b []byte) (string, bool) {
	s := decode(b)
	return s, svctext.Escaped(s)
}

func (c Big5) EscapeContent(b []byte) ([]byte, bool) {
	s, escaped := c.EscapeText(b)
	return []byte(s), escaped
}

func (Big5) ImportText(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	return decode(b)
}

func (c Big5) ImportContent(b []byte) []byte { return []byte(c.ImportText(b)) }

func (Big5) EncodeContent(b []byte) []byte { return svctext.Encode(string(b), encode) }

func (Big5) EncodeText(s string, n int) []byte {
	var out []byte
	for _, r := range s {
		b := svctext.Encode(string(r), encode)
		if len(out)+len(b) > n {
			break
		}
		out = append(out, b...)
	}
	return out
}

func (Big5) Show(b []byte) string { return svctext.Visible(decode(b)) }
func (Big5) IsText(b []byte) bool { return !svctext.Escaped(decode(b)) }
