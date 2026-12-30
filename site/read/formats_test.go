// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package read

import (
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"bof-site/big5uao"
)

// asC gives what gen/formats says of each line.
func asC(t *testing.T, dir string, lines []string, args ...string) []string {
	if _, err := os.Stat("gen/formats"); err != nil {
		t.Skip("gen/formats is not built: use make -C site/read test")
	}
	prog, err := filepath.Abs("gen/formats")
	if err != nil {
		t.Fatal(err)
	}
	c := exec.Command(prog, args...)
	c.Dir = dir
	c.Stdin = strings.NewReader(strings.Join(lines, "\n") + "\n")
	out, err := c.Output()
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(got) != len(lines) {
		t.Fatalf("%d lines from C, want %d", len(got), len(lines))
	}
	return got
}

func TestBansSameAsC(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	ip := func() string {
		// Few of them, so that ranges meet.
		return fmt.Sprintf("10.%d.%d.%d", rnd.Intn(3), rnd.Intn(4), rnd.Intn(256))
	}
	var conf strings.Builder
	conf.WriteString("# 10.9.9.9\nno address yet\n")
	for i := 0; i < 60; i++ {
		switch i % 10 {
		case 0:
			fmt.Fprintf(&conf, "%s/%d\n", ip(), 26+rnd.Intn(7))
		case 1:
			fmt.Fprintf(&conf, "%s-%d # why\n", ip(), rnd.Intn(300))
		case 2:
			a := ip()
			fmt.Fprintf(&conf, "%s-%s\n", a, a[:strings.LastIndex(a, ".")]+".77")
		case 3:
			fmt.Fprintf(&conf, " \t%s %s\r\n", ip(), ip())
		case 4:
			fmt.Fprintf(&conf, "%s is not a line of addresses\n\n", ip())
		case 5:
			conf.WriteString([]string{"10.2.3.*\n", "11.0.*.*\n", "10.0.0.04\n", "12.1.1.1/33\n", "::1\n", "12.1.1.9/31x\n"}[i/10])
		default:
			fmt.Fprintf(&conf, "%s\n", ip())
		}
	}
	conf.WriteString("255.255.255.255\n0.0.0.0/31\nyou are banned\n")
	file := filepath.Join(t.TempDir(), "banip.conf")
	if err := os.WriteFile(file, []byte(conf.String()), 0644); err != nil {
		t.Fatal(err)
	}
	ips := []string{"255.255.255.255", "255.255.255.254", "0.0.0.0", "0.0.0.1", "0.0.0.2", "10.9.9.9",
		"11.0.255.255", "11.1.0.0", "12.1.1.1", "12.1.1.8", "12.1.1.9", "12.1.1.10", "::1", "x", ""}
	for a := 0; a < 3; a++ {
		for b := 0; b < 4; b++ {
			for c := 0; c < 256; c++ {
				ips = append(ips, fmt.Sprintf("10.%d.%d.%d", a, b, c))
			}
		}
	}
	rs, banned := parseBans(conf.String()), 0
	for i, want := range asC(t, "", ips, "banip", file) {
		v, ok := parseIPv4(ips[i])
		if got := ok && inRanges(rs, v); got != (want == "1") {
			t.Errorf("%q: %v, C %s", ips[i], got, want)
		} else if got {
			banned++
		}
	}
	if banned < 100 || banned > len(ips)-100 {
		t.Errorf("%d of %d banned: this tests little", banned, len(ips))
	}
}

func TestSuspectBans(t *testing.T) {
	got := SuspectBans("# 1.2.3\n1.2.3.4 1.2.3.0/24\n1.2.3\nyou are banned\n\n1.2.3.4 why\n1.2.3.4 # why\n")
	if !slices.Equal(got, []int{3, 6}) {
		t.Errorf("%v", got)
	}
}

func TestUsersSameAsC(t *testing.T) {
	lines := []string{"abc", "  abc note here", "abc#1700000000", "abc#1700000000 \xa4\xa4", "abc#", "abc#12x",
		"abc# 12", "abc#+5 x", "abc#99999999999999999999 x", "", "   ", "averyveryverylonguserid x",
		"twelve_chars", "thirteen_char", "a\tb  c", "#5", "abc#5\tx", "abc note # 5", "abc\r"}
	for i, want := range asC(t, "", lines, "users") {
		got := "-"
		if u, ok := parseListed([]byte(lines[i])); ok {
			got = u.UserID + "\t" + u.Note
		}
		if want = big5uao.Decode([]byte(want)); strings.TrimRight(got, "\r") != strings.TrimRight(want, "\r") {
			t.Errorf("%q: %q, C %q", lines[i], got, want)
		}
	}
}

func TestMutedSameAsC(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home", "a", "abc", "muted")
	if err := os.MkdirAll(home, 0755); err != nil {
		t.Fatal(err)
	}
	// Past 2038 and 2106 too.
	var names, texts []string
	for i, text := range []string{"4102444800\nwhy\n", " 9999999999 x", "4102444800", "-5", "", "x", "5000000000z\n"} {
		names, texts = append(names, fmt.Sprint("B", i)), append(texts, text)
		if err := os.WriteFile(filepath.Join(home, "b_"+names[i]), []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for i, want := range asC(t, dir, names, "muted") {
		if got := fmt.Sprint(parseMuted([]byte(texts[i]))); got != want {
			t.Errorf("%q: %s, C %s", texts[i], got, want)
		}
	}
}
