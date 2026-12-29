// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"testing"

	"bof-site/big5uao"
)

func TestJoinSplitBig5(t *testing.T) {
	// "紅" with a color change between its two bytes, then "字"
	b := big5uao.Encode("紅字")
	split := append([]byte{b[0]}, []byte("\x1b[1;31m")...)
	split = append(split, b[1:]...)
	got := big5uao.Decode(joinSplitBig5(split))
	if got != "紅\x1b[1;31m字" {
		t.Errorf("joinSplitBig5 = %q", got)
	}
	c := text{storageBig5: true}
	if got := c.FromStorage(split); got != "紅\x1b[1;31m字" {
		t.Errorf("article = %q", got)
	}
	if got := big5uao.Decode(joinSplitBig5(big5uao.Encode("\x1b[m純中文"))); got != "\x1b[m純中文" {
		t.Errorf("unchanged text = %q", got)
	}
}

func TestTruncate(t *testing.T) {
	c := text{storageBig5: true, mbBig5: true}
	if got := c.truncateMB(big5uao.Encode("中文字"), 5); len(got) != 4 {
		t.Errorf("truncateMB cut a Big5 character: %q", got)
	}
	c = text{}
	if got := c.Truncate("中文字", 7); got != "中文" {
		t.Errorf("Truncate cut a UTF-8 character: %q", got)
	}
}
