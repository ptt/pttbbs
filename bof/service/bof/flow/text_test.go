// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

import (
	"strings"
	"testing"

	"bof/siteapi/test"
)

func TestWidth(t *testing.T) {
	s := "a測※○│α①…→★ＡアЖ"
	if w, b := width(s), len(sitetest.Big5{}.EncodeContent([]byte(s))); w != b || w != 1+2*12 {
		t.Errorf("width %d, %d bytes in Big5", w, b)
	}
}

func TestLimits(t *testing.T) {
	f, b, _ := setup()
	mod := Actor{Name: "mod"}
	fit, long := strings.Repeat("※", 20), strings.Repeat("※", 20)+"a"
	if _, err := f.Mute(mod, "Test", "abc", 1, long); err == nil || AsError(err).Message != "reason: 41 columns, at most 40" {
		t.Error(err)
	}
	if _, err := f.Mute(mod, "Test", "abc", 1, fit); err != nil {
		t.Error(err)
	}
	b.log = nil
	r := activity
	r.Topic = long
	if _, err := f.CreatePetition(mod, r); err == nil || AsError(err).Message != "topic: 41 columns, at most 40" || b.log != nil {
		t.Error(err, b.log)
	}
	p := NewPoll{Community: "Test", Title: "t", Options: []string{fit}, CloseAt: now() + 9}
	if _, err := f.CreatePoll(mod, p); err == nil || AsError(err).Message != "option: 40 columns, at most 39" || b.log != nil {
		t.Error(err, b.log)
	}
}
