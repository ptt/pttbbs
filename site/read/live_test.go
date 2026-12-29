// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package read

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"bof-site/policy"
	"bof-site/big5uao"
)

// TestBoardsLive compares the boards that people may read with those of
// libbof, on the running BBS.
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
	n := 0
	for i, want := range asC(t, "", users, "boards") {
		p, err := s.reader(users[i])
		var got []string
		for _, c := range s.List(users[i]) {
			b, _ := s.shm.Board(c.BoardID)
			pb := policy.BoardOf(b)
			flag := map[bool]int{true: 1}
			got = append(got, fmt.Sprintf("%d %d %s [%s] [%s] %x %d %d %d %d%s", c.BoardID, c.GroupID, c.Name,
				big5uao.Decode(b.Class()), big5uao.Decode(b.Title()), pb.Attr, flag[s.mayModerate(&p, b, &pb)],
				c.Npolls, flag[c.Bnote], c.PostLimitLogins/10, strings.Join(append([]string{""}, c.Moderators...), " ")))
		}
		ws := strings.Split(strings.TrimSuffix(want, "\x01"), "\x01")
		if want == "" {
			ws = nil
		}
		n += len(ws)
		if len(got) != len(ws) {
			t.Errorf("%q: %d boards, C %d (%v)", users[i], len(got), len(ws), err)
			continue
		}
		for k := range got {
			if got[k] != ws[k] {
				t.Errorf("%q:\n go %s\n  C %s", users[i], got[k], ws[k])
				break
			}
		}
	}
	t.Logf("%d readers, %d boards read", len(users), n)
}
