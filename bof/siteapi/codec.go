// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package siteapi

// Codec turns contents (files; two colors in a character are SGR 66) and texts
// (fields of records) into the UTF-8 kept (bof/lib/svctext), and back.
type Codec interface {
	// EscapeContent and EscapeText read b as the encoding, and tell whether
	// there were bytes to escape.
	EscapeContent(b []byte) (out []byte, escaped bool)
	EscapeText(b []byte) (out string, escaped bool)
	// ImportContent and ImportText read old data, best effort: what is
	// UTF-8 already stays, and a text cut in a character loses the half.
	ImportContent(b []byte) []byte
	ImportText(b []byte) string
	// EncodeContent has '?' for what the encoding lacks.
	EncodeContent(b []byte) []byte
	// EncodeText cuts at n bytes, not in a character.
	EncodeText(s string, n int) []byte
}

// LegacyText is the encoding of the site before the services kept UTF-8, which
// its records and old databases are in, whatever its settings are now.
type LegacyText interface {
	Codec
	// Show reads b for people: '?' for what is no text.
	Show(b []byte) string
	// IsText tells whether b is wholly text of the encoding.
	IsText(b []byte) bool
}

// Legacy is set by main before anything else starts. Without it, reading old
// text panics, so that a program that forgets does not go unnoticed.
var Legacy LegacyText = unsetText{}

type unsetText struct{}

func (unsetText) fail() { panic("siteapi.Legacy is not set: the site must tell its encoding") }

func (u unsetText) EscapeContent([]byte) ([]byte, bool) { u.fail(); return nil, false }
func (u unsetText) EscapeText([]byte) (string, bool)    { u.fail(); return "", false }
func (u unsetText) ImportContent([]byte) []byte         { u.fail(); return nil }
func (u unsetText) ImportText([]byte) string            { u.fail(); return "" }
func (u unsetText) EncodeContent([]byte) []byte         { u.fail(); return nil }
func (u unsetText) EncodeText(string, int) []byte       { u.fail(); return nil }
func (u unsetText) Show([]byte) string                  { u.fail(); return "" }
func (u unsetText) IsText([]byte) bool                  { u.fail(); return false }
