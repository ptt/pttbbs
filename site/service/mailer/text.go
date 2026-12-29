// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"strings"
	"unicode/utf8"

	"bof-site/big5uao"
)

// text is daemon.Text: each encoding is Big5 (UAO), or UTF-8 that needs no
// conversion.
type text struct {
	storageBig5 bool
	mbBig5      bool
}

// DecodeMail takes the Big5 of mails as the BBS has it. Text without a charset
// is taken so too, which is what local mails and old mail programs give.
func (text) DecodeMail(charset string, b []byte) (string, bool) {
	key := strings.ToLower(strings.NewReplacer("-", "", "_", "").Replace(strings.TrimSpace(charset)))
	switch key {
	case "", "big5", "cp950", "xxbig5", "big5uao", "big5hkscs":
		return big5uao.Decode(b), true
	}
	return "", false
}

func (t text) StorageCharset() string { return charsetName(t.storageBig5) }
func (t text) MemoryCharset() string  { return charsetName(t.mbBig5) }

func charsetName(big5 bool) string {
	if big5 {
		return "big5"
	}
	return "utf-8"
}

// ToStorage converts s to the encoding of files on disk.
func (t text) ToStorage(s string) []byte {
	if t.storageBig5 {
		return big5uao.Encode(s)
	}
	return []byte(s)
}

// FromStorage converts an article from the encoding of files on
// disk, keeping the characters with two colors.
func (t text) FromStorage(b []byte) string {
	if t.storageBig5 {
		return big5uao.Decode(joinSplitBig5(b))
	}
	return string(b)
}

// ToMemory converts s to the encoding of strings in memory.
func (t text) ToMemory(s string) []byte {
	if t.mbBig5 {
		return big5uao.Encode(s)
	}
	return []byte(s)
}

// fromMB converts b from the encoding of strings in memory.
func (t text) fromMB(b []byte) string {
	if t.mbBig5 {
		return big5uao.Decode(b)
	}
	return string(b)
}

// truncateMB cuts b (in the memory encoding) to at most n bytes without
// leaving half of a character.
func (t text) truncateMB(b []byte, n int) []byte {
	if len(b) <= n {
		return b
	}
	if !t.mbBig5 {
		for n > 0 && !utf8.RuneStart(b[n]) {
			n--
		}
		return b[:n]
	}
	i := 0
	for i < n {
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

// Truncate cuts s so it takes at most n bytes in the memory encoding.
func (t text) Truncate(s string, n int) string {
	return t.fromMB(t.truncateMB(t.ToMemory(s), n))
}

// joinSplitBig5 moves the escape sequences in the middle of Big5
// characters (for two colors in one character) to after them, so the
// characters can be decoded; such a character takes the first color.
func joinSplitBig5(b []byte) []byte {
	if !strings.Contains(string(b), "\x1b") {
		return b
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); {
		c := b[i]
		if c < 0x81 || c == 0xff {
			out = append(out, c)
			i++
			continue
		}
		// a lead byte: skip the escape sequences after it
		j := i + 1
		for j < len(b) && b[j] == 0x1b {
			k := j + 1
			if k < len(b) && b[k] == '[' {
				k++
				for k < len(b) && (b[k] < 0x40 || b[k] > 0x7e) {
					k++
				}
			}
			j = k + 1
		}
		if j > i+1 && j < len(b) && (b[j] >= 0x40 && b[j] != 0x7f) {
			out = append(out, c, b[j])
			out = append(out, b[i+1:j]...)
			i = j + 1
			continue
		}
		if i+1 < len(b) {
			out = append(out, c, b[i+1])
			i += 2
			continue
		}
		out = append(out, c)
		i++
	}
	return out
}
