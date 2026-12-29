// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package svcmain

import (
	"log"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestHomeOf(t *testing.T) {
	t.Setenv("TEST_SVC_HOME", "/env/home")

	cases := []struct {
		name string
		args []string
		want string
	}{
		{"flag separate", []string{"-x", "-homedir", "/arg/home"}, "/arg/home"},
		{"flag double dash", []string{"--homedir", "/arg/two"}, "/arg/two"},
		{"flag equals", []string{"-homedir=/arg/eq"}, "/arg/eq"},
		{"double equals", []string{"--homedir=/arg/deq"}, "/arg/deq"},
		{"env fallback", []string{"-other", "1"}, "/env/home"},
	}
	for _, tc := range cases {
		if got := HomeOf(tc.args, "homedir", "TEST_SVC_HOME", "/def"); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
	t.Setenv("TEST_SVC_HOME", "")
	if got := HomeOf(nil, "homedir", "TEST_SVC_HOME", "/def"); got != "/def" {
		t.Errorf("default fallback: got %q, want /def", got)
	}
	if got := HomeOf([]string{"-homedir", "/arg"}, "", "", "/def"); got != "/def" {
		t.Errorf("disabled flag/env: got %q, want /def", got)
	}
}

func TestStripDaemonFlags(t *testing.T) {
	in := []string{"-d", "-log", "/tmp/a", "-d=true", "--d", "--d=false", "-v"}
	want := []string{"-log", "/tmp/a", "-v", "-d=false"}
	if got := StripDaemonFlags(in); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestVerbose(t *testing.T) {
	var v Verbose
	if !v.IsBoolFlag() {
		t.Fatal("IsBoolFlag must be true")
	}
	for _, s := range []string{"true", "vv", "false"} {
		if err := v.Set(s); err != nil {
			t.Fatalf("Set(%q): %v", s, err)
		}
	}
	if int(v) != 3 || v.String() != "3" {
		t.Errorf("got %d (%q), want 3", v, v.String())
	}
	if err := v.Set("7"); err != nil || int(v) != 7 {
		t.Errorf("Set(7): v=%d err=%v", v, err)
	}
	if err := v.Set("vx"); err == nil {
		t.Error("Set(vx): expected error")
	}
}

func TestOpenLog(t *testing.T) {
	orig := log.Writer()
	defer log.SetOutput(orig)

	path := filepath.Join(t.TempDir(), "sub", "test.log")
	f, err := OpenLog(path)
	if err != nil {
		t.Fatalf("OpenLog: %v", err)
	}
	log.Print("hello-svcmain")
	f.Close()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !strings.Contains(string(data), "hello-svcmain") {
		t.Errorf("log content %q missing marker", string(data))
	}
}
