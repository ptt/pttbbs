// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package big5uao

import (
	"bytes"
	"testing"
)

func TestMergeSGR66(t *testing.T) {
	// "\xa4\xa4" is a Big5 character; "\xff\xff" is not one.
	for _, c := range []struct {
		in, want string
		changed  bool
	}{
		{"\xa4\x1b[31m\xa4", "\x1b[66;31m\xa4\xa4", true},
		{"\x1b[1;33m\xa4\x1b[31m\x1b[44m\xa4x", "\x1b[1;33;66;31;44m\xa4\xa4x", true},
		{"a\xa4\xa4\x1b[m\xa4\x1b[0;32m\xa4", "a\xa4\xa4\x1b[;66;0;32m\xa4\xa4", true}, // as convert_sgr_66
		{"\xa4\xa4\x1b[31m\xa4\xa4", "", false},                                        // nothing split
		{"\xa4\x1b[31m\xa4\xff\xff", "", false},                                        // not Big5-UAO
		{"\xa4\x1b[31m", "", false},                                                    // cut short
		{"plain", "", false},
	} {
		got, changed := MergeSGR66([]byte(c.in))
		if changed != c.changed {
			t.Errorf("MergeSGR66(%q) changed=%v, want %v", c.in, changed, c.changed)
			continue
		}
		if !changed {
			if string(got) != c.in {
				t.Errorf("MergeSGR66(%q) = %q, want it unchanged", c.in, got)
			}
			continue
		}
		if string(got) != c.want {
			t.Errorf("MergeSGR66(%q) = %q, want %q", c.in, got, c.want)
		}
		// Same as what DecodeSGR66 makes in UTF-8.
		if Decode(got) != DecodeSGR66([]byte(c.in)) {
			t.Errorf("MergeSGR66(%q) decodes to %q, DecodeSGR66 gives %q", c.in, Decode(got), DecodeSGR66([]byte(c.in)))
		}
		if again, ch := MergeSGR66(got); ch || string(again) != string(got) {
			t.Errorf("MergeSGR66(%q) again changed it to %q", got, again)
		}
	}
}

// As big5_sgr66_to_utf8_n().
func TestDecodeSGR66Bad(t *testing.T) {
	for in, want := range map[string]string{
		"\xa4\nb":           "?\nb",
		"\xd0;\xa4\xa4":     "?;中",
		"\xa4\x1b[31m;":     "?\x1b[31m;",
		"\x1b[1m\xa4\x1b[K": "\x1b[1m?\x1b[K",
		"a\xa4":             "a",
		"a\xa4\x1b[m":       "a",
	} {
		if got := DecodeSGR66([]byte(in)); got != want {
			t.Errorf("DecodeSGR66(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIsBig5UAOAndEncodeLossy(t *testing.T) {
	for in, want := range map[string]bool{
		"\xa4\xa4":          true,
		"a\xa4\x1b[31m\xa4": true,
		"plain":             false,
		"\xe4\xb8\xad":      false, // UTF-8
		"\xa4\xa4\xff\xff":  false,
		"\xa4":              false,
	} {
		if got := IsBig5UAO([]byte(in)); got != want {
			t.Errorf("IsBig5UAO(%q) = %v", in, got)
		}
	}
	if out, lost := EncodeLossy("中\U0001F600?x\x00\xff"); string(out) != "\xa4\xa4??x\x00?" || lost != 2 {
		t.Errorf("EncodeLossy = %q, %d", out, lost)
	}
}

func benchContents() [][]byte {
	plain := bytes.Repeat([]byte("\x1b[1;33m\xa4\xa4\xa4\xe5\x1b[m text\n"), 2000)
	split := append(append([]byte{}, plain...), "\xa4\x1b[31m\xa4"...)
	noesc := bytes.Repeat([]byte("\xa4\xa4\xa4\xe5 text\n"), 3000)
	return [][]byte{plain, split, noesc}
}

func BenchmarkMergeSGR66(b *testing.B) {
	cs := benchContents()
	for i := 0; i < b.N; i++ {
		for _, c := range cs {
			MergeSGR66(c)
		}
	}
}

func TestMaySplit(t *testing.T) {
	for in, want := range map[string]bool{
		"\xa4\x1b[31m\xa4":       true,
		"\xa4\xa4\x1b[m":         false, // a whole character before ESC
		"\xa4@\xa4\x1b[31m\xa4":  true,  // '@' is a trail byte
		"\xa4\xa4\xa4\x1b[m\xa4": true,
		"plain \x1b[1m text":     false,
		"\x1b[m\xa4\xa4":         false,
	} {
		if got := maySplit([]byte(in)); got != want {
			t.Errorf("maySplit(%q) = %v", in, got)
		}
	}
}
