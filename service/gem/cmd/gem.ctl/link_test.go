// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHomeRelative(t *testing.T) {
	home, _ := filepath.EvalSymlinks(t.TempDir())
	alias := filepath.Join(t.TempDir(), "bbs")
	os.Symlink(home, alias)
	wd, _ := os.Getwd()
	defer os.Chdir(wd)
	os.Chdir(home)
	for in, want := range map[string]string{
		"etc/Welcome":                 "etc/Welcome",
		"~/etc/Welcome":               "etc/Welcome",
		home + "/etc/Welcome":         "etc/Welcome",
		"/somewhere/else/etc/Welcome": "",
		"../x":                        "",
	} {
		got, err := homeRelative(alias, in)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("homeRelative(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}
