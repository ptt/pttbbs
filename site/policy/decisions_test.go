// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Summarizes permission decisions across account, board, and scenario
// combinations to catch unintended rule changes.

package policy

import (
	"cmp"
	"flag"
	"fmt"
	"hash/fnv"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"bof-site/siteconst"
	"bof/siteapi"
)

var update = flag.Bool("update", false, "write testdata/decisions.txt")

const decisionsFile = "testdata/decisions.txt"

// everyPerms are mixes of the bits that rules look at, and each bit with those
// of a user, for bits that none should.
func everyPerms() (out []uint32) {
	bits := []uint32{basic, post, accepted, sysop, boards, nocitizen, unpaid}
	for set := range 1 << len(bits) {
		var p uint32
		for i, b := range bits {
			if set>>i&1 != 0 {
				p |= b
			}
		}
		out = append(out, p)
	}
	for i := range 32 {
		out = append(out, 1<<i, user|1<<i)
	}
	return out
}

// everyTarget are boards, with a post and a person, and nothing.
func everyTarget() []Target {
	out := []Target{{}, {Person: &Person{ID: me, Perms: user}}, {Person: &Person{ID: other}}}
	attrs := []uint32{
		0, siteconst.BRD_HIDE, siteconst.BRD_HIDE | siteconst.BRD_POSTMASK, siteconst.BRD_POSTMASK,
		siteconst.BRD_OVER18, siteconst.BRD_NOREG_CAN_POST, siteconst.BRD_RESTRICTEDPOST,
		siteconst.BRD_NO_COMMENTS, siteconst.BRD_GROUPBOARD,
	}
	levels := []uint32{0, post, bm, unpaid, sysop, bm | unpaid}
	posts := []*Post{
		nil, {Creator: "Me", MadeAt: now}, {Creator: "me", MadeAt: madeAt - 1}, {Creator: "other", MadeAt: now},
		{Creator: "other", Hidden: true}, {Creator: "other", Locked: true}, {Creator: "-", Deleted: true},
	}
	for i, attr := range attrs {
		for j, level := range levels {
			for k, moderator := range []uint32{0, me, other} {
				b := moderatedBy(moderator, attr)
				b.Level = level
				if moderator == 0 {
					b.NModerators = 0
				}
				// Not every mix: each of them with some of the rest.
				n := i + j + k
				b.ReadOnly, b.ForSysops = n%11 == 10, n%7 == 6
				b.PostLimitLogins, b.PetitionLimitLogins = n%3*5, n%4*5
				b.PostLimitBadpost, b.PetitionLimitBadpost = n%5*60, n%2*250
				out = append(out, Target{Board: b, Post: posts[n%len(posts)]})
			}
		}
	}
	return out
}

func everyWorld() []world {
	return []world{
		{}, {friend: true}, {muted: now + 1}, {muted: -1}, {now: madeAt + 1},
		{roles: GroupOp}, {roles: GroupOp | GroupLead}, {here: GroupLead},
	}
}

// settings are those of pttbbs.conf that rules look at.
func settings() string {
	return fmt.Sprintf("assess=%v violatelaw_nomail=%v mail_days=%d register_days=%d\n", siteconst.CONFIG_ASSESS,
		siteconst.CONFIG_VIOLATELAW_NOMAIL, siteconst.MAIL_MIN_ACCOUNT_DAYS, siteconst.REGISTER_MIN_ACCOUNT_DAYS)
}

func decisions() string {
	perms, targets, worlds := everyPerms(), everyTarget(), everyWorld()
	var b strings.Builder
	b.WriteString(settings())
	for _, a := range siteapi.Abilities {
		h, results := fnv.New64a(), map[string]int{}
		for i, ps := range perms {
			p := who(ps)
			p.ShowNSFW, p.NumLoginDays, p.Badpost = i%2 != 0, i%3*50, i%4*2
			if i%13 == 12 {
				p.ID, p.Name = 0, ""
			}
			for _, t := range targets {
				for _, w := range worlds {
					v := Ask(w, &p, a, t)
					r := cmp.Or(string(v.Err), "ok") + "/" + string(v.Why)
					results[r]++
					h.Write([]byte(r))
				}
			}
		}
		fmt.Fprintf(&b, "%s %016x", a, h.Sum64())
		for _, r := range slices.Sorted(maps.Keys(results)) {
			fmt.Fprintf(&b, " %s=%d", r, results[r])
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// TestDecisions fails when what any rule says changes. If that is on purpose, add
// it to the tables, and use -update.
func TestDecisions(t *testing.T) {
	got := decisions()
	if *update {
		if err := os.WriteFile(decisionsFile, []byte(got), 0644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(decisionsFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(want), settings()) {
		t.Skip("testdata/decisions.txt is of other settings than: ", settings())
	}
	was := strings.Split(string(want), "\n")
	for i, line := range strings.Split(got, "\n") {
		if i >= len(was) || was[i] != line {
			t.Errorf("got  %s\nwant %s", line, append(was, "nothing")[min(i, len(was))])
		}
	}
}
