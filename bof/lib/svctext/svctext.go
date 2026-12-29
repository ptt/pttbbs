// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package svctext is the text that the services keep: valid UTF-8, where a
// byte that was no text is an escape. It is a format of the databases and of
// the wire, whatever the encoding of the site (siteapi.Codec).
package svctext

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"bof/siteapi"
)

// ErrEncoding refuses text a client sends that is not UTF-8; the services
// reply its code.
var ErrEncoding = errors.New("bbs_invalid_encoding")

// escBase+b is the escape of byte b (>= 0x80): in the Supplementary Private
// Use Area-A, which no table of an encoding should map to.
const escBase = 0xF0000

// Escape is the escape of c, a byte that is no text (>= 0x80).
func Escape(c byte) rune { return escBase + rune(c) }

// Unescape is the byte that r is the escape of, if it is one.
func Unescape(r rune) (byte, bool) { return byte(r - escBase), isEscape(r) }

func isEscape(r rune) bool { return r >= escBase+0x80 && r <= escBase+0xFF }

// Escaped tells whether s keeps bytes that were not text.
func Escaped(s string) bool { return strings.ContainsFunc(s, isEscape) }

// Visible is s with the escapes of bytes that are not text as '?', for
// what shows UTF-8 (the web, Lemmy clients).
func Visible(s string) string {
	if !Escaped(s) {
		return s
	}
	return strings.Map(func(r rune) rune {
		if isEscape(r) {
			return '?'
		}
		return r
	}, s)
}

// EscapeUTF8 is b, which should be UTF-8, with its bytes that are not
// escaped, for text that must not be refused.
func EscapeUTF8(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	var sb strings.Builder
	for len(b) > 0 {
		r, n := utf8.DecodeRune(b)
		if r == utf8.RuneError && n == 1 {
			sb.WriteRune(Escape(b[0]))
		} else {
			sb.Write(b[:n])
		}
		b = b[n:]
	}
	return sb.String()
}

// Encode is s with its escapes as their bytes, and the text between them as
// encode makes it.
func Encode(s string, encode func(string) []byte) []byte {
	if !Escaped(s) {
		return encode(s)
	}
	var out []byte
	start := 0
	for i, r := range s {
		if c, ok := Unescape(r); ok {
			out = append(append(out, encode(s[start:i])...), c)
			start = i + utf8.RuneLen(r)
		}
	}
	return append(out, encode(s[start:])...)
}

// Fit cuts b, UTF-8, to at most n bytes without splitting a character.
func Fit(b []byte, n int) []byte {
	if len(b) <= n {
		return b
	}
	for n > 0 && !utf8.RuneStart(b[n]) {
		n--
	}
	return b[:n]
}

// UTF8 is the siteapi.Codec of a site (or a client) in UTF-8.
type UTF8 struct{}

func (UTF8) EscapeContent(b []byte) ([]byte, bool) { return []byte(EscapeUTF8(b)), !utf8.Valid(b) }
func (UTF8) EscapeText(b []byte) (string, bool)    { return EscapeUTF8(b), !utf8.Valid(b) }
func (UTF8) ImportContent(b []byte) []byte         { return []byte(EscapeUTF8(b)) }
func (UTF8) ImportText(b []byte) string            { return EscapeUTF8(b) }

func (UTF8) EncodeContent(b []byte) []byte {
	if !utf8.Valid(b) {
		return b
	}
	return Encode(string(b), bytesOf)
}

func (UTF8) EncodeText(s string, n int) []byte { return Fit(Encode(s, bytesOf), n) }
func (UTF8) Show(b []byte) string              { return Visible(EscapeUTF8(b)) }
func (UTF8) IsText(b []byte) bool              { return utf8.Valid(b) }

func bytesOf(s string) []byte { return []byte(s) }

// IsUTF8 tells whether files of c are in UTF-8.
func IsUTF8(c siteapi.Codec) bool { return string(c.EncodeContent([]byte("\u4e2d"))) == "\u4e2d" }

// ListDate is the date listed for time t ("MM/DD", local time): spaces for a
// time before 1993.
func ListDate(t int64) string {
	if t <= 740000000 {
		return "     "
	}
	tm := time.Unix(t, 0)
	return fmt.Sprintf("%2d/%02d", int(tm.Month())%100, tm.Day()%100)
}
