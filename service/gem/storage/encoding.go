// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"bytes"
	"fmt"
	"unicode/utf8"

	"pttbbs/big5uao"
)

// EncodingConverter converts the text of a database between Big5-UAO and
// UTF-8 for Convert, as upgrade/convert_utf8 converts the files: only text
// that is valid in the encoding converted from (else it is kept as it is),
// characters split by colors as SGR 66. It counts what it could not keep.
type EncodingConverter struct {
	To        string // EncodingUTF8 or EncodingBig5
	Lossy     uint64 // texts with characters Big5-UAO lacks (now '?')
	LostChars uint64 // those characters
	Cut       uint64 // header fields cut to fit fileheader_t
}

func (ec *EncodingConverter) String() string {
	return fmt.Sprintf("to=%s lossy=%d lost_chars=%d cut=%d", ec.To, ec.Lossy, ec.LostChars, ec.Cut)
}

func isASCII(b []byte) bool {
	for _, c := range b {
		if c >= 0x80 {
			return false
		}
	}
	return true
}

// text converts b, telling whether it changed.
func (ec *EncodingConverter) text(b []byte) ([]byte, bool) {
	if ec.To == EncodingUTF8 {
		if !big5uao.IsBig5UAO(b) {
			return b, false
		}
		return []byte(big5uao.DecodeSGR66(b)), true
	}
	if isASCII(b) || !utf8.Valid(b) {
		return b, false
	}
	out, lost := big5uao.EncodeLossy(string(b))
	if lost > 0 {
		ec.Lossy++
		ec.LostChars += uint64(lost)
	}
	return out, true
}

// field converts a field of fileheader_t of n bytes (with its NUL) and
// sets it with set.
func (ec *EncodingConverter) field(b []byte, n int, set func([]byte)) bool {
	out, ok := ec.text(b)
	if !ok {
		return false
	}
	if fit := FitText(out, n-1); len(fit) < len(out) {
		ec.Cut++
		out = fit
	}
	set(out)
	return true
}

// Converter is what Convert takes.
func (ec *EncodingConverter) Converter() (Converter, error) {
	if ec.To != EncodingUTF8 && ec.To != EncodingBig5 {
		return Converter{}, fmt.Errorf("storage: unknown encoding %q", ec.To)
	}
	return Converter{
		Content: ec.text,
		Header: func(h *Header) bool {
			changed := ec.field(h.Title(), hdrTitleLen, h.SetTitle)
			if ec.field([]byte(h.Owner()), hdrOwnerLen, func(b []byte) { h.SetOwner(string(b)) }) {
				changed = true
			}
			if ec.field([]byte(h.Date()), hdrDateLen, func(b []byte) { h.SetDate(string(b)) }) {
				changed = true
			}
			return changed
		},
		Text: func(s string) string {
			out, _ := ec.text([]byte(s))
			return string(out)
		},
	}, nil
}

// MergeSGR66 is the Converter that keeps Big5 and rewrites the characters
// split by colors as SGR 66.
func MergeSGR66() Converter {
	return Converter{Content: big5uao.MergeSGR66}
}

// NULStripper drops the NUL bytes of the contents before a Converter, for
// files of old disk damage (blocks zeroed, ESC of colors turned NUL). Only
// text is touched: what is valid Big5-UAO or UTF-8 once without NUL.
type NULStripper struct {
	Files uint64 // contents stripped
	Bytes uint64 // NUL bytes dropped
}

func (ns *NULStripper) String() string {
	return fmt.Sprintf("files=%d bytes=%d", ns.Files, ns.Bytes)
}

// Wrap returns c with the contents stripped first.
func (ns *NULStripper) Wrap(c Converter) Converter {
	inner := c.Content
	c.Content = func(data []byte) ([]byte, bool) {
		changed := false
		if n := bytes.Count(data, []byte{0}); n > 0 {
			if out := bytes.ReplaceAll(data, []byte{0}, nil); utf8.Valid(out) || big5uao.IsBig5UAO(out) {
				ns.Files++
				ns.Bytes += uint64(n)
				data, changed = out, true
			}
		}
		if inner == nil {
			return data, changed
		}
		out, ok := inner(data)
		return out, ok || changed
	}
	return c
}
