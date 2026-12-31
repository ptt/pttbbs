// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"strings"
	"testing"
)

func TestMethods(t *testing.T) {
	for list, want := range map[string]string{"": "", "email, manual": "email manual", "sms,,sms\tmanual": "sms manual"} {
		if got, err := ParseMethods(list); err != nil || strings.Join(got, " ") != want {
			t.Errorf("%q: %q %v", list, got, err)
		}
	}
	if _, err := ParseMethods("manual, prg_sms"); err == nil {
		t.Error("an unknown method was taken")
	}

	s, _, _, _ := smsServer(t)
	s.Methods = []string{"sms", "manual"}
	open := func(noSMS bool, want string) {
		t.Helper()
		if got := strings.Join(s.OpenMethods(noSMS), " "); got != want {
			t.Errorf("open %q, want %q", got, want)
		}
	}
	open(false, "manual") // no terms
	s.SMS.Terms = func() bool { return true }
	open(false, "sms manual")
	s.SMS.Insert = nil
	open(false, "manual")
	open(true, "sms manual")
}
