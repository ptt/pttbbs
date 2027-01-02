// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package term

import "testing"

func TestTermIsBig5(t *testing.T) {
	for _, tc := range []struct {
		enc, lcAll, lang string
		kept             bool
		want             bool
	}{
		{"auto", "", "zh_TW.UTF-8", true, false},
		{"auto", "", "zh_TW.Big5", false, true},
		{"auto", "", "", true, false},
		{"auto", "", "C", true, false},
		{"auto", "C.utf8", "zh_TW.Big5", false, false},
		{"auto", "zh_TW.BIG5", "en_US.UTF-8", false, true},
		{"utf-8", "", "zh_TW.Big5", true, false},
		{"big5", "", "zh_TW.UTF-8", false, true},
		{"raw", "", "zh_TW.UTF-8", true, true},
		{"raw", "", "zh_TW.Big5", false, false},
	} {
		t.Setenv("LC_ALL", tc.lcAll)
		t.Setenv("LC_CTYPE", "")
		t.Setenv("LANG", tc.lang)
		if got, err := TermIsBig5(tc.enc, tc.kept); err != nil || got != tc.want {
			t.Errorf("TermIsBig5(%q, %v) with LC_ALL=%q LANG=%q = %v, %v; want %v",
				tc.enc, tc.kept, tc.lcAll, tc.lang, got, err, tc.want)
		}
	}
	if _, err := TermIsBig5("latin1", false); err == nil {
		t.Error("TermIsBig5(latin1) accepted")
	}
}

// What is typed is Big5 only if it is not UTF-8; what is printed is always
// for the terminal.
func TestOutputHook(t *testing.T) {
	out, err := OutputHook(false, "").Prepare("big5")
	if err != nil {
		t.Fatal(err)
	}
	big5 := "\xbc\x73\xa7\x69" // 廣告
	if got := out.Args([]string{big5, "廣告", "abc"}); got[0] != "廣告" || got[1] != "廣告" || got[2] != "abc" {
		t.Errorf("Args = %q", got)
	}
	if got := string(out.Bytes("廣告")); got != big5 {
		t.Errorf("Bytes = %q", got)
	}
}
