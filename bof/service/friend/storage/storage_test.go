// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"slices"
	"strings"
	"testing"
)

func TestUserIDs(t *testing.T) {
	// Descriptions in another encoding, after a space or right after the name.
	text := "target1\ntarget2\nTARGET1\n" +
		"alice        \xa7\xbc\xb7\xf0\xb7\xf0\n" +
		"user12345678 \xc2\x85\xa4\x40\n" +
		"bob\xa6\x6e\xa4\xcd\n\n"
	got, err := UserIDs([]byte(text))
	if want := []string{"target1", "target2", "alice", "user12345678", "bob"}; err != nil || !slices.Equal(got, want) {
		t.Fatalf("UserIDs = %q, %v; want %q", got, err, want)
	}
	// A line too long is an error, after what comes before it.
	got, err = UserIDs([]byte("alice\n" + strings.Repeat("x", 1<<17)))
	if err == nil || !slices.Equal(got, []string{"alice"}) {
		t.Fatalf("UserIDs = %q, %v", got, err)
	}
}

func TestFirstLoginEntries(t *testing.T) {
	for line, want := range map[string]uint32{
		"alice#1712345678 \xa6n\xa4\xcd": 1712345678,
		"alice#1712345678":               1712345678,
		"alice        \xa6n\xa4\xcd":     0,
		"alice        #1234 desc":        0, // a description, not a firstlogin
		"alice":                          0,
	} {
		if got := parseFirstLogin([]byte(line)); got != want {
			t.Errorf("parseFirstLogin(%q) = %d, want %d", line, got, want)
		}
	}

	AccountCheck = func(id string, fl uint32) bool { return id != "bob" }
	defer func() { AccountCheck = nil }()
	got, err := ParseList([]byte("alice#100\nbob#200 friend\ncarol        #1234\n"))
	if err != nil || len(got) != 1 || got[0] != (Entry{"alice", 100}) {
		t.Errorf("ParseList = %v, %v; want alice", got, err)
	}
}
