// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"strings"

	"bof/lib/svctext"
	"bof/siteapi/test"
)

// testText is of a BBS in Big5, or in UTF-8.
type testText struct{ utf8 bool }

var testMails = mailDecoder{testText{}}

func big5(s string) []byte { return sitetest.Big5{}.EncodeContent([]byte(s)) }

func (testText) DecodeMail(charset string, b []byte) (string, bool) {
	if charset != "" && !strings.EqualFold(charset, "big5") {
		return "", false
	}
	return sitetest.Big5{}.Show(b), true
}

func (t testText) ToMemory(s string) []byte {
	if t.utf8 {
		return []byte(s)
	}
	return big5(s)
}

func (t testText) FromStorage(b []byte) string {
	if t.utf8 {
		return string(b)
	}
	return sitetest.Big5{}.Show(b)
}

func (t testText) Truncate(s string, n int) string {
	if t.utf8 {
		return string(svctext.Fit([]byte(s), n))
	}
	return sitetest.Big5{}.Show(sitetest.Big5{}.EncodeText(s, n))
}

func (t testText) ToStorage(s string) []byte { return t.ToMemory(s) }

func (t testText) MemoryCharset() string {
	if t.utf8 {
		return "utf-8"
	}
	return "big5"
}

func (t testText) StorageCharset() string { return t.MemoryCharset() }
