// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"testing"
	"time"

	"bof/lib/svcmsg"
	"bof/lib/svcrpc"
	"bof/lib/wire"
	"bof/service/nest/protocol"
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

// Scripts read the lines of -tsv: a field with a tab or a line break must
// stay one.
func TestTSV(t *testing.T) {
	fakeDaemon(t, func(cmd string, r *svcrpc.Request) (m svcmsg.Msg, _ error) {
		switch cmd {
		case "BBS_SEARCH_POSTS":
			if r.Text("q") != "a b" || r.Int("bbs_since") != 1700000000 || r.Int("limit") != 50 {
				t.Errorf("fields %v", r.Msg)
			}
			wire.Add(&m, protocol.Post{ID: 7, Community: "B", File: "M.1.A.001", Creator: "u", PublishedAt: 5, Upvotes: 1, Downvotes: 3, Name: "x\ty\\"})
			wire.Add(&m, protocol.Post{ID: 8, Community: "B", File: "M.2.A.001", Creator: "u", PublishedAt: 6, Comments: 2, Removed: true, Deleted: true})
		case "BBS_SEARCH_COMMENTS":
			wire.Add(&m, protocol.Comment{ID: 9, PostID: 7, Floor: 1, Creator: "u", PublishedAt: 5, Deleted: true, Content: "l1\nl2", Community: "B", File: "M.1.A.001"})
		case "QUERY_SQL":
			m = svcmsg.Fields("truncated", false, "column", []string{"id", "name"}, "value", []string{"1", "a\nb", "2", ""})
		}
		return m, nil
	})
	for _, c := range []struct {
		run  func(out *bytes.Buffer) int
		want string
	}{
		{func(out *bytes.Buffer) int {
			return runSearchPosts([]string{"-tsv", "-since", "1700000000", "a", "b"}, out, time.Now())
		}, "7\tB\tM.1.A.001\tu\t5\t-\t-2\t0\tx\\ty\\\\\n8\tB\tM.2.A.001\tu\t6\tremoved\t0\t2\t\n"},
		{func(out *bytes.Buffer) int {
			return runSearchPosts([]string{"-ids", "-since", "1700000000", "a", "b"}, out, time.Now())
		}, "7\n8\n"},
		{func(out *bytes.Buffer) int { return runSearchComments([]string{"-tsv"}, out, time.Now()) },
			"9\tB\tM.1.A.001\t1\tu\t5\tdeleted\t-\t0\tl1\\nl2\n"},
		{func(out *bytes.Buffer) int { return runQuerySQL([]string{"-tsv", "SELECT"}, nil, out) }, "id\tname\n1\ta\\nb\n2\t\n"},
	} {
		var out bytes.Buffer
		if rc := c.run(&out); rc != 0 || out.String() != c.want {
			t.Errorf("rc %d, got %q, want %q", rc, out.String(), c.want)
		}
	}
}
