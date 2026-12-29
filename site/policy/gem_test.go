// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package policy

import (
	"testing"

	"bof-site/siteconst"
	"bof/siteapi"
)

// TestGemVisibilityExhaustiveParity compares legacy mbbsd/gem.c isvisible_man()
// against site/policy CanModerateCommunity and CanBBSSeeHiddenGem.
func TestGemVisibilityExhaustiveParity(t *testing.T) {
	bits := []uint32{
		siteconst.PERM_BASIC, siteconst.PERM_ACCEPTED, siteconst.PERM_NOCITIZEN,
		siteconst.PERM_SYSOP, siteconst.PERM_BOARDS, siteconst.PERM_BM,
	}
	var perms []uint32
	for mask := range 1 << len(bits) {
		var ps uint32
		for i, bit := range bits {
			if mask>>i&1 != 0 {
				ps |= bit
			}
		}
		perms = append(perms, ps)
	}
	boards := []*Board{
		moderatedBy(0, 0),
		moderatedBy(me, 0),
		moderatedBy(other, 0),
	}
	boards[0].NModerators = 0
	worlds := []world{
		{},
		{friend: true},
		{roles: GroupOp},
		{roles: GroupOp, friend: true},
	}

	for _, ps := range perms {
		for _, id := range []uint32{0, me} {
			p := who(ps)
			p.ID = id
			for _, b := range boards {
				for _, w := range worlds {
					canMod := Ask(w, &p, siteapi.CanModerateCommunity, Target{Board: b}).OK()
					canHidden := Ask(w, &p, siteapi.CanBBSSeeHiddenGem, Target{Board: b}).OK()
					// Legacy isvisible_man for board gem (currstat != ANNOUNCE):
					// - FILE_BM: level >= MANAGER (canMod)
					// - FILE_HIDE: level >= MANAGER || is_hidden_board_friend (id != 0 && friend)
					wantBM := canMod
					wantHide := canMod || (id != 0 && w.friend)
					if canMod != wantBM || canHidden != wantHide {
						t.Fatalf("gem visibility mismatch perms=0x%x id=%d friend=%v roles=%d: mod=%v/%v hide=%v/%v",
							ps, id, w.friend, w.roles, canMod, wantBM, canHidden, wantHide)
					}
				}
			}
		}
	}
}
