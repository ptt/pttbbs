// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"testing"

	"bof-site/big5uao"
)

func TestRecode(t *testing.T) {
	u := []byte("測試 mail")
	b := big5uao.Encode(string(u))
	for _, c := range []struct {
		in       []byte
		from, to bool
		want     []byte
	}{
		{u, false, false, u},
		{b, true, true, b},
		{b, true, false, u},
		{u, false, true, b},
	} {
		if got := recode(c.in, c.from, c.to); !bytes.Equal(got, c.want) {
			t.Errorf("recode(%q, %v, %v) = %q, want %q", c.in, c.from, c.to, got, c.want)
		}
	}
}
