// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package svcmsg

import (
	"bufio"
	"io"
	"reflect"
	"strings"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	var m Msg
	m.Add("a", "x\ny 3\n")
	m.Add("a", "")
	m.AddBytes("bin", []byte{0, 0xff, '\n'})
	m.AddInt("n", -5)
	raw := Encode("CMD", m)
	if want := "CMD 33\na 6\nx\ny 3\n\na 0\n\nbin 3\n\x00\xff\n\nn 2\n-5\n"; string(raw) != want {
		t.Errorf("%q", raw)
	}
	r := bufio.NewReader(strings.NewReader(string(raw) + "NEXT 0\n"))
	head, got, err := Read(r, 100)
	if head != "CMD" || err != nil || !reflect.DeepEqual(got, m) {
		t.Errorf("%q %q %v", head, got, err)
	}
	if len(got.Texts("a")) != 2 || got.Text("bin") != "\x00?\n" || got.Text("none") != "" {
		t.Errorf("%q %q", got.Texts("a"), got.Text("bin"))
	}
	if head, got, err := Read(r, 100); head != "NEXT" || got != nil || err != nil {
		t.Errorf("%q %q %v", head, got, err)
	}
	if _, _, err := Read(r, 100); err != io.EOF {
		t.Error(err)
	}
}

func TestWrite(t *testing.T) {
	for _, m := range []Msg{nil, {{"a", nil}}, {{"a", make([]byte, 10)}},
		{{"x", []byte("1")}, {"a", make([]byte, large)}, {"b", make([]byte, large+7)}, {"c", []byte("2")}},
		{{"a", make([]byte, 123456)}}, {{"a", make([]byte, large-1)}, {"b", make([]byte, large-1)}}} {
		var b strings.Builder
		if err := Write(&b, "OK", m); err != nil || b.String() != string(Encode("OK", m)) {
			t.Errorf("%d fields: %v", len(m), err)
		}
	}
}

func TestBad(t *testing.T) {
	for in, want := range map[string]error{
		"X":                                    ErrFrame,
		"X\n":                                  ErrFrame,
		"X y\n":                                ErrFrame,
		"X -1\n":                               ErrFrame,
		"X 101\n":                              ErrFrame,
		"X 5\nab":                              ErrFrame,
		" 0\n":                                 ErrFrame,
		"X 1\na":                               ErrFields,
		"X 4\na 0\n":                           ErrFields, // no newline after the value
		"X 6\na 9\nb\n":                        ErrFields,
		"X 6\na 1\nbc":                         ErrFields,
		"X 7\na -1\nb\n":                       ErrFields,
		"X 28\na 99999999999999999999999\nb\n": ErrFields,
	} {
		if _, _, err := Read(bufio.NewReader(strings.NewReader(in)), 100); err != want {
			t.Errorf("%q: %v, want %v", in, err, want)
		}
	}
}

func FuzzRead(f *testing.F) {
	f.Add("CMD 12\na 6\nx\ny 3\n\n")
	f.Fuzz(func(t *testing.T, in string) {
		head, m, err := Read(bufio.NewReader(strings.NewReader(in)), 1000)
		if err != nil {
			return
		}
		h2, m2, err := Read(bufio.NewReader(strings.NewReader(string(Encode(head, m)))), 100000)
		if err != nil || h2 != head || !reflect.DeepEqual(m, m2) {
			t.Errorf("%q: %q %q %v", in, h2, m2, err)
		}
	})
}
