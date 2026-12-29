// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package recenc

import (
	"encoding/binary"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	b := binary.AppendUvarint(nil, 300)
	b = binary.AppendVarint(b, -2)
	b = AppendString(b, "中文")
	b = AppendBool(b, true)
	b = AppendString(b, "")
	for _, d := range []*Decoder{New(b), Shared(b)} {
		if d.Uvarint() != 300 || d.Varint() != -2 || d.String() != "中文" || !d.Bool() || d.String() != "" || d.Err != nil || len(d.Rest()) != 0 {
			t.Fatalf("decoded wrong: %v", d.Err)
		}
		if d.Uvarint(); d.Err != ErrShort {
			t.Fatalf("past the end: %v", d.Err)
		}
	}
	d := New(AppendString(nil, "abc")[:2])
	if d.String() != "" || d.Err != ErrShort {
		t.Fatal("short string")
	}
}
