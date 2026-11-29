// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package main

import (
	"testing"
	"time"
)

func TestParseWhen(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 11, 29, 17, 30, 0, 0, loc)
	day := time.Date(2026, 11, 29, 0, 0, 0, 0, loc).Unix()
	for in, want := range map[string]int64{
		"":                 0,
		"now":              now.Unix(),
		"today":            day,
		"yesterday":        day - 86400,
		"2d":               now.Unix() - 2*86400,
		"90m":              now.Unix() - 90*60,
		"1795942590":       1795942590,
		"2026-11-29":       day,
		"2026/11/29 08:30": day + 8*3600 + 30*60,
		"2026-11-29T08:30": day + 8*3600 + 30*60,
	} {
		if got, err := parseWhen(in, now); err != nil || got != want {
			t.Errorf("parseWhen(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"tomorrow", "11/29", "123"} {
		if _, err := parseWhen(in, now); err == nil {
			t.Errorf("parseWhen(%q) accepted", in)
		}
	}
}
