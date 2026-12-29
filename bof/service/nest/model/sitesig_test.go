// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package model

import "testing"

const (
	testOrigin = "※ 發信站: 批踢踢實業坊(ptt.cc), 來自: 1.2.3.4 (臺灣)\n"
	testURL    = "※ 文章網址: https://www.ptt.cc/bbs/Test/M.1796052008.A.CF7.html\n"
	testEdit   = "※ 編輯: alice (5.6.7.8 臺灣), 11/30/2026 22:53:26\n"
)

func TestSplitSiteSig(t *testing.T) {
	const head = "作者: alice (A) 看板: Test\n標題: hi\n\nbody\n\n--\nmy sig\n"
	for _, tc := range []struct{ name, in, body, sig string }{
		{"new", head + "\n--\n" + testOrigin + testURL, head, testOrigin + testURL},
		{"edited twice", head + "\n--\n" + testOrigin + testURL + testEdit + testEdit,
			head, testOrigin + testURL + testEdit + testEdit},
		{"no blank line", "body\n--\n" + testOrigin, "body", testOrigin},
		{"old From", "body\n--\n※ 發信站: 批踢踢實業坊(ptt.cc)\n◆ From: 1.2.3.4\n",
			"body", "※ 發信站: 批踢踢實業坊(ptt.cc)\n◆ From: 1.2.3.4\n"},
		{"PTT2", "body\n\n--\n※  發信站: 批踢踢兔(ptt2.cc), 來自: 104.28.232.15 (臺灣)\n",
			"body\n", "※  發信站: 批踢踢兔(ptt2.cc), 來自: 104.28.232.15 (臺灣)\n"},
		{"copy", "copy\n--\n" + testOrigin + "※ 轉錄者: bob (1.1.1.1), 11/30/2026 23:00:00\n",
			"copy", testOrigin + "※ 轉錄者: bob (1.1.1.1), 11/30/2026 23:00:00\n"},
	} {
		body, sig, ok := SplitSiteSig(tc.in)
		if !ok || body != tc.body || sig != tc.sig {
			t.Errorf("%s: got %q %q %v", tc.name, body, sig, ok)
		}
		if got := PostText(body, sig, ""); got != tc.in {
			t.Errorf("%s: rendered back:\n%s", tc.name, got)
		}
	}
	for _, in := range []string{
		"body only\n",
		head,                   // the signature file is no site signature
		"body\n--\n" + testURL, // no origin first
		"body\n--\n" + testOrigin + "推 bob: hi 11/30 23:00\n",
	} {
		if body, _, ok := SplitSiteSig(in); ok || body != in {
			t.Errorf("split %q", in)
		}
	}
}

func TestTakeEditMarks(t *testing.T) {
	last := "※  編輯: alice (9.9.9.9 臺灣), 12/01/2026 00:00:00"
	for _, tc := range []struct{ sig, last string }{
		{testOrigin + testURL, ""},
		{testOrigin + testURL + testEdit, testEdit[:len(testEdit)-1]},
		{testOrigin + testEdit + testURL + "\x1b[1m" + last + "\n", "\x1b[1m" + last},
	} {
		if rest, got := TakeEditMarks(tc.sig); rest != testOrigin+testURL || got != tc.last {
			t.Errorf("TakeEditMarks(%q) = %q %q", tc.sig, rest, got)
		}
	}
	if got := PostText("body\n", testOrigin, last); got != "body\n\n--\n"+testOrigin+last+"\n" {
		t.Errorf("PostText: %q", got)
	}
	// A post that has no site signature.
	if got := PostText("body", "", last); got != "body\n"+last+"\n" {
		t.Errorf("PostText: %q", got)
	}
}

func TestSiteSigRFC822(t *testing.T) {
	p := &Post{Title: "t", Content: "x", BBSSiteSig: testOrigin + "\x1b[m" + testURL}
	got := DecodeRFC822PostMeta(EncodeRFC822PostMeta(p))
	if _, sig, mark := SiteSigFromRFC822(got); sig != p.BBSSiteSig || mark != "" {
		t.Errorf("round trip: %q %q", sig, mark)
	}
	p = &Post{Title: "t", BBSOrigin: BBSOrigin{BBSFrom: "1.2.3.4 (臺灣 \"x\")", BBSURL: "https://x/y: z"}}
	got = DecodeRFC822PostMeta(EncodeRFC822PostMeta(p))
	if o, sig, _ := SiteSigFromRFC822(got); o != p.BBSOrigin || sig != "" {
		t.Errorf("round trip: %+v %q", o, sig)
	}
}
