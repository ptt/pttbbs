// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package profile

import (
	"errors"
	"strings"
	"testing"
)

func none(string) string { return "" }

func TestCheck(t *testing.T) {
	const addr = "台北市大安區羅斯福路四段1號"
	for _, c := range []struct {
		name  string
		field Field
		value string
		ok    bool
	}{
		{"name", Realname, "王小明", true},
		{"one character", Realname, "王", false},
		{"spaces do not count", Realname, "王　 　", false},
		{"longest name", Realname, strings.Repeat("王", 9), true},
		{"long name", Realname, strings.Repeat("王", 10), false},
		{"career", Career, "台大資工系", true},
		{"short career", Career, "台大", false},
		{"address", Address, addr, true},
		{"no city", Address, "大安區羅斯福路四段1號", false},
		{"no number", Address, "台北市大安區羅斯福路四段", false},
		{"overseas", Address, "1600 Amphitheatre Pkwy, Mountain View", false},
		{"P.O. box", Address, "台北市大安區郵政信箱123號", false},
		{"long address", Address, addr + addr, false},
		{"other field", "bbs_phone", "0912345678", false},
	} {
		if err := Check(c.field, c.value, Account, none); (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	if err := Check(Address, addr+addr, Form, none); err != nil {
		t.Errorf("forms hold more: %v", err)
	}
}

func TestRejects(t *testing.T) {
	read := func(name string) string {
		if name == "reg_reject_str.name" {
			return "# words\nabc\n\nTest\n"
		}
		return ""
	}
	p := Profile{"我是 TEST", "台大資工系", "台北市大安區羅斯福路四段1號"}
	var e *Error
	if err := p.Check(Account, read); !errors.As(err, &e) || e.Name != "bbs_invalid_realname" || e.Message == "" {
		t.Fatalf("rejected word: %v", err)
	}
	p.Realname = "王小明"
	if err := p.Check(Account, read); err != nil {
		t.Fatal(err)
	}
}
