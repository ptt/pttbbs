// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"slices"
	"testing"
)

func TestExtractMentions(t *testing.T) {
	got := extractMentions("hi @Alice and @bob, not foo@bar.com, dup @alice @carol @dave @eve @frank", 5)
	want := []string{"Alice", "bob", "carol", "dave", "eve"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestExtractFloorRefs(t *testing.T) {
	got := extractFloorRefs(">>2 同意 >>5 也對 >>2 >>99 >>0", 10, 5)
	want := []uint32{2, 5}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
