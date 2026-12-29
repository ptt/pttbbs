// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package emaillist

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMatch(t *testing.T) {
	for _, c := range []struct {
		rule, email string
		want        bool
	}{
		{"Abad@x.com", "bad@x.com", true},
		{"Abad@x.com", "bad2@x.com", false},
		{"Sgmail.com", "a@gmail.com", true},
		{"Sgmail.com", "a@mail.gmail.com", false},
		{"Dedu.tw", "a@ntu.edu.tw", true},
		{"Dedu.tw", "a@edu.tw", true},
		{"Dedu.tw", "a@notedu.tw", false},
		{"D*.edu.tw", "a@ntu.edu.tw", true},
		{"P.bbs@", "x.bbs@ptt.cc", true},
		{"%", "any@where.org", true},
	} {
		if got := Match(c.rule, c.email); got != c.want {
			t.Errorf("%s %s: %v", c.rule, c.email, got)
		}
	}
}

func TestParse(t *testing.T) {
	l, err := Parse(strings.NewReader("# x\n[allowed]\nDedu.tw # schools\n%\n\n[Blocked]\nSgmail.com\n"))
	if err != nil || len(l.Allowed) != 2 || len(l.Blocked) != 1 {
		t.Fatalf("%+v %v", l, err)
	}
	if _, err := Parse(strings.NewReader("Sgmail.com\n")); err == nil {
		t.Fatal("a rule out of a section")
	}
	if _, err := Parse(strings.NewReader("[allowed]\ngmail.com\n")); err == nil {
		t.Fatal("not a rule")
	}
	if !l.Allows("a@ntu.edu.tw", false) || l.Allows("a@gmail.com", false) || !l.Allows("a@x.org", false) {
		t.Fatal("allows")
	}
	if (List{}).Allows("a@x.org", false) || !(List{}).Allows("a@x.org", true) {
		t.Fatal("no [allowed]")
	}
}

func TestPolicy(t *testing.T) {
	home := t.TempDir()
	if c, a := NewPolicy(home).Check("a@x.org"); !c || a {
		t.Fatal("no files: every contact email, no auto-approval")
	}
	os.MkdirAll(filepath.Dir(ContactPath(home)), 0755)
	// PTT2's lists: Gmail a contact email, not auto-approved.
	os.WriteFile(AutoApprovePath(home), []byte("[allowed]\nDedu.tw\n%\n[blocked]\nSgmail.com\n"), 0644)
	p := NewPolicy(home)
	if c, a := p.Check("a@ntu.edu.tw"); !c || !a {
		t.Fatal("edu")
	}
	if c, a := p.Check("a@gmail.com"); !c || a {
		t.Fatal("gmail")
	}
	os.WriteFile(ContactPath(home), []byte("[blocked]\nSgmail.com\n"), 0644)
	p = NewPolicy(home)
	if c, a := p.Check("a@gmail.com"); c || a {
		t.Fatal("gmail blocked as a contact email")
	}
}
