// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package convspec

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"slices"
	"testing"
)

// TestHelperFilter is the filter TestFilter runs (this test binary again):
// XX becomes -.
func TestHelperFilter(t *testing.T) {
	if os.Getenv("GEM_TEST_FILTER") != "1" {
		t.Skip("run by TestFilter")
	}
	r, w := bufio.NewReader(os.Stdin), bufio.NewWriter(os.Stdout)
	var n [4]byte
	for {
		if _, err := io.ReadFull(r, n[:]); err != nil {
			os.Exit(0)
		}
		data := make([]byte, binary.BigEndian.Uint32(n[:]))
		io.ReadFull(r, data)
		if !bytes.Contains(data, []byte("XX")) {
			w.WriteByte(0)
		} else {
			data = bytes.ReplaceAll(data, []byte("XX"), []byte("-"))
			w.WriteByte(1)
			binary.BigEndian.PutUint32(n[:], uint32(len(data)))
			w.Write(n[:])
			w.Write(data)
		}
		w.Flush()
	}
}

func TestFilter(t *testing.T) {
	f, err := StartFilter("GEM_TEST_FILTER=1 exec "+os.Args[0]+" -test.run=TestHelperFilter", "big5")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		in, want string
		changed  bool
	}{
		{"a XX b", "a - b", true},
		{"plain", "plain", false},
		{"", "", false},
		{string(bytes.Repeat([]byte("XX"), 1<<20)), string(bytes.Repeat([]byte("-"), 1<<20)), true},
	} {
		out, ok, err := f.Call([]byte(c.in))
		if err != nil || ok != c.changed || string(out) != c.want {
			t.Errorf("%.20q -> %.20q %v %v", c.in, out, ok, err)
		}
	}
	if err := f.Close(); err != nil {
		t.Error(err)
	}
}

func TestSpecArgs(t *testing.T) {
	c := &Spec{sgr66: true, stripNUL: true, filter: "f x", match: "a.b", roots: "A,user:b", minSize: 3, maxSize: 9}
	back, err := Parse(c.Args())
	if err != nil || !slices.Equal(back.Args(), c.Args()) {
		t.Fatalf("%q -> %+v %v", c.Args(), back, err)
	}
}
