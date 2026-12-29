// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package fhdrtest makes old data for tests: texts as the files of the BBS
// have them (its encoding, UTF-8 left by mistake, characters split by colors,
// bytes that are no text), always the same ones, and a sum of what became of
// them. The sums in the tests were taken before the code that reads the texts
// was moved: a change of one is a change of how old data is read.
package fhdrtest

import (
	"crypto/sha256"
	"fmt"
	"hash"
	"math/rand/v2"
	"testing"
)

var words = []string{"\xa4\xa4\xa4\xe5", "\xbc\xd0\xc3D", "\xa1i\xa4\xbd\xa7i\xa1j", "\xa1\xb0 \xb5o\xabH\xaf\xb8", "\xb1\xc0",
	"中文", "標題", "∮", "\U0001F600", "ascii text", " ", "\x1b[1;31m", "\x1b[m", "\xa4\x1b[1;33m\xa4", "\x1b[32m\xa4\x1b[1m\x1b[44m\xe5",
	"\xa4", "\xff", "\x80\x81", "\xf9\xfe", "\x81\x40", "\xa4 ", "\xa4|", "\xf3\xb0\x82\x80", "\xe4\xb8"}

// Texts is n texts, of one line each.
func Texts(n int) [][]byte {
	r := rand.New(rand.NewPCG(1, 2))
	out := make([][]byte, n)
	for i := range out {
		var b []byte
		kind := r.IntN(5)
		for range r.IntN(20) {
			switch kind {
			case 0: // of the encoding, the codes it lacks too
				lo := 0x40 + r.IntN(157)
				if lo > 0x7e {
					lo += 0xa1 - 0x7f
				}
				b = append(b, byte(0x81+r.IntN(126)), byte(lo))
			case 1:
				b = append(b, string(rune(0x4e00+r.IntN(0x5000)))...)
			case 2:
				if c := byte(1 + r.IntN(255)); c != '\n' && c != '\r' {
					b = append(b, c)
				}
			default:
				b = append(b, words[r.IntN(len(words))]...)
			}
		}
		out[i] = b
	}
	return out
}

// Sum is a digest of values, each with its length.
type Sum struct{ h hash.Hash }

func NewSum() *Sum { return &Sum{sha256.New()} }

func (s *Sum) Add(values ...any) {
	for _, v := range values {
		b, ok := v.([]byte)
		if !ok {
			b = []byte(fmt.Sprint(v))
		}
		fmt.Fprintf(s.h, "%d:%s,", len(b), b)
	}
}

func (s *Sum) Check(t *testing.T, want string) {
	t.Helper()
	if got := fmt.Sprintf("%x", s.h.Sum(nil))[:32]; got != want {
		t.Errorf("old data is read as %s, not %s", got, want)
	}
}
