// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package svcctl

import (
	"bytes"
	"flag"
	"strings"
	"testing"
)

func TestCheckCommands(t *testing.T) {
	noop := func(CommandContext, []string) int { return 0 }
	if err := CheckCommands([]string{"ping", "status"}, []Command{{Name: "import", Run: noop}}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := CheckCommands([]string{"ping", "status"}, []Command{{Name: "status", Run: noop}}); err == nil {
		t.Fatal("expected collision error with built-in command")
	}
	if err := CheckCommands([]string{"ping"}, []Command{{Name: "dup", Run: noop}, {Name: "dup", Run: noop}}); err == nil {
		t.Fatal("expected collision error for duplicate site command")
	}
	if err := CheckCommands([]string{"ping"}, []Command{{Name: "", Run: noop}}); err == nil {
		t.Fatal("expected error for empty command name")
	}
	if err := CheckCommands([]string{"ping"}, []Command{{Name: "nilrun"}}); err == nil {
		t.Fatal("expected error for nil Run")
	}
}

func TestOutputHook(t *testing.T) {
	var h *OutputHook
	out, err := h.Open(nil)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	_, _ = out.Write(&buf, "hello")
	if buf.String() != "hello" || out.Text([]byte("abc")) != "abc" {
		t.Fatalf("unexpected pass-through output: %q", buf.String())
	}

	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	hook := &OutputHook{
		FlagUsage: "enc",
		Prepare: func(enc string) (*Output, error) {
			return &Output{Encode: func(s string) []byte { return []byte("[" + enc + "]" + s) }}, nil
		},
	}
	enc := hook.RegisterFlag(fs)
	if err := fs.Parse([]string{"-encoding", "big5"}); err != nil {
		t.Fatal(err)
	}
	out, err = hook.Open(enc)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(out.Bytes("hi")); got != "[big5]hi" {
		t.Fatalf("got %q, want [big5]hi", got)
	}
}

// A character cut between two writes must not be encoded in halves.
func TestOutputWriter(t *testing.T) {
	o := &Output{
		Encode: func(s string) []byte { return []byte(strings.ReplaceAll(s, "廣", "[G]")) },
		Decode: func(b []byte) string { return strings.ReplaceAll(string(b), "[G]", "廣") },
	}
	text := "a廣b\n廣"
	for size := 1; size <= len(text); size++ {
		var out bytes.Buffer
		w := o.Writer(&out)
		for b := []byte(text); len(b) > 0; {
			n, err := w.Write(b[:min(size, len(b))])
			if err != nil {
				t.Fatal(err)
			}
			b = b[n:]
		}
		if got := out.String(); got != "a[G]b\n[G]" {
			t.Errorf("writes of %d: %q", size, got)
		}
	}
	if got := o.Args([]string{"x", "[G]"}); got[0] != "x" || got[1] != "廣" {
		t.Errorf("Args: %q", got)
	}
	var none *Output
	var out bytes.Buffer
	if none.Writer(&out) != &out || none.Args([]string{"廣"})[0] != "廣" {
		t.Error("without an encoding: changed")
	}
}
