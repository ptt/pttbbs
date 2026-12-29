// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package read

import (
	"testing"

	"bof/siteapi"
)

// What is not of a board is refused before anything is read.
func TestFieldsOfBoards(t *testing.T) {
	texts, users := 0, 0
	for _, name := range []siteapi.Field{"", "notes", "visible", "../x", siteapi.PostTagTopicTemplate, siteapi.SiteReservedUsernames, siteapi.SiteRegistrationMode} {
		if _, err := (&Reader{}).File("", "Test", name); err != errInvalid {
			t.Errorf("File(%q): %v", name, err)
		}
		if _, err := (&Reader{}).Users("", "Test", name); err != errInvalid {
			t.Errorf("Users(%q): %v", name, err)
		}
	}
	for _, f := range siteapi.Fields {
		switch f.Name.TypeIn(siteapi.ScopeCommunity) {
		case siteapi.FieldText, siteapi.FieldList:
			texts++
		case siteapi.FieldUsers:
			users++
			if _, err := (&Reader{}).File("", "Test", f.Name); err != errInvalid {
				t.Errorf("File(%q): %v", f.Name, err)
			}
		}
	}
	if texts != 4 || users != 2 {
		t.Errorf("%d texts and %d lists of users", texts, users)
	}
}

func TestParseListed(t *testing.T) {
	for in, want := range map[string]ListedUser{
		"abc":                       {"abc", ""},
		"  abc note here\r":         {"abc", "note here"},
		"abc#1700000000":            {"abc", ""},
		"abc#1700000000 \xa4\xa4":   {"abc", "中"},
		"abc#":                      {},
		"abc#12x":                   {},
		"":                          {},
		"   ":                       {},
		"averyveryverylonguserid x": {},
	} {
		got, ok := parseListed([]byte(in))
		if got != want || ok != (want.UserID != "") {
			t.Errorf("parseListed(%q) = %+v, %v; want %+v", in, got, ok, want)
		}
	}
}

func TestValidUserID(t *testing.T) {
	for in, want := range map[string]bool{
		"ab": true, "SYSOP": true, "a1": true,
		"": false, "a": false, "1a": false, "a/b": false, "..": false, "a_b": false,
		"abcdefghijkl": true, "abcdefghijklm": false,
	} {
		if validUserID(in) != want {
			t.Errorf("validUserID(%q) = %v", in, !want)
		}
	}
}
