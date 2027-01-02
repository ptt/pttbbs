// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bof/service/register/daemon"
)

func TestMailText(t *testing.T) {
	home := t.TempDir()
	text := mailText(home)
	os.MkdirAll(filepath.Join(home, "etc", "reg"), 0755)
	os.WriteFile(filepath.Join(home, "etc", "reg", "verification"), []byte("body\n"), 0644)
	os.WriteFile(filepath.Join(home, "etc", "reg", "recover"), nil, 0644)
	for p := range daemon.Purposes {
		if mailTexts[p] == "" {
			t.Errorf("no file for %s", p)
		}
	}
	for p, want := range map[string]string{"register": "body\n", "unlock": "body\n", "recover": ""} {
		if got := text(p); got == nil || string(got) != want {
			t.Errorf("%s = %q, want %q", p, got, want)
		}
	}
	if got := text("forgot_id"); got != nil {
		t.Errorf("forgot_id = %q without a file", got)
	}
}

// The samples can be mailed, and tell what they can have.
func TestSamples(t *testing.T) {
	texts := daemon.Texts(mailText("../../sample"))
	for p, f := range mailTexts {
		text, err := texts(p)
		if err != nil || strings.HasPrefix(string(text), "#") || len(text) == 0 {
			t.Errorf("%s: %v, %.20q", f, err, text)
		}
		if b, _ := os.ReadFile("../../sample/" + f); !strings.HasPrefix(string(b), "#") {
			t.Errorf("%s: no comments", f)
		}
	}
}
