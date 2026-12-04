// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package convspec

import (
	"slices"
	"testing"
)

func TestSpecArgs(t *testing.T) {
	c := &Spec{sgr66: true, stripNUL: true, filter: "f x", match: "a.b", roots: "A,user:b", minSize: 3, maxSize: 9}
	back, err := Parse(c.Args())
	if err != nil || !slices.Equal(back.Args(), c.Args()) {
		t.Fatalf("%q -> %+v %v", c.Args(), back, err)
	}
}
