// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package read

import (
	"os"
	"path/filepath"
	"strings"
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

func TestParseMuted(t *testing.T) {
	for in, want := range map[string]int64{
		"":                0,
		"  \t\r\n":        0,
		"4102444800\nwhy": 4102444800,
		" 9999999999 x":   9999999999,
		"4102444800":      4102444800,
		"0":               -1,
		"-5":              -1,
		"x":               -1,
		"5000000000z\n":   -1,
	} {
		if got := parseMuted([]byte(in)); got != want {
			t.Errorf("parseMuted(%q) = %d; want %d", in, got, want)
		}
	}
}

func TestReadFileHeadAndTail(t *testing.T) {
	dir := t.TempDir()
	// Big5 lines with Chinese text ("\xa4\xa4" = 中) and SGR colors.
	lines := []string{
		"line1 \xa4\xa4\n",
		"line2 \x1b[32m\xa4\xa4\x1b[m\n",
		"line3 hello world\n",
		"line4 last",
	}
	raw := strings.Join(lines, "")
	p := filepath.Join(dir, "modlog")
	if err := os.WriteFile(p, []byte(raw), 0644); err != nil {
		t.Fatal(err)
	}

	// Head smaller than file cuts cleanly at line boundary.
	h, err := readFileHead(p, 20)
	if err != nil {
		t.Fatal(err)
	}
	if !h.Truncated || h.TotalBytes != int64(len(raw)) || h.Text != "line1 中\n" {
		t.Fatalf("readFileHead = %+v", h)
	}

	// Full head is not truncated.
	hf, err := readFileHead(p, 1024)
	if err != nil || hf.Truncated || hf.Text != "line1 中\nline2 \x1b[32m中\x1b[m\nline3 hello world\nline4 last" {
		t.Fatalf("full readFileHead = %+v, %v", hf, err)
	}

	// Tail reverse-paging reconstructs the whole file without losing or splitting lines.
	var got []string
	var end int64
	for {
		c, err := readFileTail(p, end, 22)
		if err != nil {
			t.Fatal(err)
		}
		got = append([]string{c.Text}, got...)
		if !c.Truncated {
			break
		}
		end = c.StartByte
	}
	if joined := strings.Join(got, ""); joined != hf.Text {
		t.Fatalf("tail joined = %q; want %q", joined, hf.Text)
	}

	// Missing file returns empty chunk without error.
	miss, err := readFileTail(filepath.Join(dir, "missing"), 0, 100)
	if err != nil || miss.Text != "" || miss.Truncated {
		t.Fatalf("missing = %+v, %v", miss, err)
	}
}
