// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package read

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"bof-site/big5uao"
	"bof-site/policy"
)

// TestBoardsLive compares what it reads of the boards with what libbof does,
// on the running BBS.
func TestBoardsLive(t *testing.T) {
	home := os.Getenv("BOF_LIVE")
	if home == "" {
		t.Skip("use make -C site/read test-live")
	}
	s, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	users, seen := []string{"", "SYSOP", "nobody-there"}, map[string]bool{}
	for i := 0; i < s.shm.BoardCount() && len(users) < 60; i++ {
		if b, ok := s.shm.Board(i + 1); ok {
			for _, m := range s.Moderators(b.Name()) {
				if !seen[m] {
					seen[m] = true
					users = append(users, m)
				}
			}
		}
	}
	all := map[string]bool{}
	for _, line := range strings.Split(asC(t, "", []string{"all"}, "boards")[0], "\x01") {
		all[line] = true
	}
	n := 0
	for _, user := range users {
		for _, c := range s.List(user) {
			b, _ := s.shm.Board(c.BoardID)
			flag := map[bool]int{true: 1}
			got := fmt.Sprintf("%d %d %s [%s] [%s] %x %d %d %d%s", c.BoardID, c.GroupID, c.Name,
				big5uao.Decode(b.Class()), big5uao.Decode(b.Title()), policy.BoardOf(b).Attr,
				c.Npolls, flag[c.Bnote], c.PostLimitLogins/10, strings.Join(append([]string{""}, c.Moderators...), " "))
			if n++; !all[got] {
				t.Errorf("%q: C does not have %s", user, got)
			}
		}
	}
	t.Logf("%d readers, %d boards read", len(users), n)
}

// BenchmarkAccessLive is a list of all boards for one person, on the running
// BBS.
func BenchmarkAccessLive(b *testing.B) {
	home, user := os.Getenv("BOF_LIVE"), os.Getenv("BOF_LIVE_USER")
	if home == "" || user == "" {
		b.Skip("needs BOF_LIVE and BOF_LIVE_USER")
	}
	s, err := Open(home)
	if err != nil {
		b.Fatal(err)
	}
	b.Run("person", func(b *testing.B) {
		for range b.N {
			if _, err := s.PolicyPerson(user); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("access", func(b *testing.B) {
		p, err := s.PolicyPerson(user)
		if err != nil {
			b.Fatal(err)
		}
		n := 0
		for range b.N {
			access, _ := s.Access(&p)
			n = len(access)
		}
		b.ReportMetric(float64(n), "boards")
	})
}
