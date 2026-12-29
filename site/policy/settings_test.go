// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package policy

import (
	"testing"

	"bof-site/siteconst"
	"bof/siteapi"
)

// legacyPsbCheckPerm mirrors mbbsd/psb.c psb_check_perm() + mbbsd/board.c
// bconfig_items[] perm macros before migration to site/policy.
func legacyPsbCheckPerm(p *Person, b *Board, w world, perm uint32) bool {
	if perm == 0 {
		return true
	}
	isBoardAdmin := p.isSysop(siteconst.PERM_BOARDS)
	// Existing policy.CanModerateCommunity denies PERM_BOARDS+PERM_NOCITIZEN,
	// whereas legacy CBRD_IS_BM() ORs IS_BOARD_ADMIN() without checking NOCITIZEN.
	var f Facts
	f.Set(FactGroupRoles, int64(w.roles))
	cbrdIsBM := mayModerate(p, b, &f)
	cbrdIsGroupOp := runsGroup(p, b, GroupOp, &f) || isBoardAdmin
	cbrdIsGroupLead := runsGroup(p, b, GroupLead, &f) || isBoardAdmin

	if perm&siteconst.PERM_BM != 0 && cbrdIsBM {
		return true
	}
	if perm&siteconst.PERM_GROUP_OP != 0 && cbrdIsGroupOp {
		return true
	}
	if perm&siteconst.PERM_GROUP_LEAD != 0 && cbrdIsGroupLead {
		return true
	}
	rem := perm &^ (siteconst.PERM_BM | siteconst.PERM_GROUP_OP | siteconst.PERM_GROUP_LEAD)
	if rem == 0 {
		return false
	}
	return p.has(siteconst.PERM_BASIC) && p.has(rem)
}

// TestCommunitySettingsExhaustiveParity compares legacy mbbsd/board.c
// bconfig_items[] perm checks against site/policy across all permission
// combinations, board roles, and settings.
func TestCommunitySettingsExhaustiveParity(t *testing.T) {
	const (
		permSysGroupOp = siteconst.PERM_SYSOP | siteconst.PERM_GROUP_LEAD
		permPoliceOp   = siteconst.PERM_SYSOP | siteconst.PERM_POLICE | siteconst.PERM_GROUP_LEAD
		permPostLimit  = siteconst.PERM_BOARDS | permSysGroupOp
	)
	permSelfDel := uint32(permSysGroupOp)
	if siteconst.ALLOW_BM_SET_NOSELFDELPOST {
		permSelfDel |= siteconst.PERM_BM
	}
	legacyPerm := map[string]uint32{
		"title":                      siteconst.PERM_BM,
		"hidden":                     siteconst.PERM_BM,
		"nsfw":                       siteconst.PERM_BM,
		"bbs_bmcount":                siteconst.PERM_BM,
		"bbs_comments_enabled":       siteconst.PERM_BM,
		"bbs_comment_edit_enabled":   siteconst.PERM_BM,
		"bbs_rating_enabled":         siteconst.PERM_BM,
		"bbs_downvote_enabled":       siteconst.PERM_BM,
		"bbs_bnote":                  siteconst.PERM_BM,
		"bbs_petition_limit_logins":  siteconst.PERM_BM,
		"bbs_petition_limit_badpost": siteconst.PERM_BM,
		"bbs_fast_comment_pause":     siteconst.PERM_BM,
		"bbs_comment_show_ip":        siteconst.PERM_BM,
		"bbs_aligned_comment":        siteconst.PERM_BM,
		"bbs_cplog":                  siteconst.PERM_BM,
		"bbs_restricted_post":        siteconst.PERM_SYSOP | siteconst.PERM_BOARDS,
		"bbs_no_reply":               permSysGroupOp,
		"bbs_no_self_del":            permSelfDel,
		"bbs_bm_mask_content":        permSysGroupOp,
		"bbs_cooldown":               permPoliceOp,
		"bbs_post_limit_logins":      permPostLimit,
		"bbs_post_limit_badpost":     permPostLimit,
	}

	// All combinations of relevant permission bits.
	bits := []uint32{
		siteconst.PERM_BASIC, siteconst.PERM_ACCEPTED, siteconst.PERM_NOCITIZEN,
		siteconst.PERM_SYSOP, siteconst.PERM_BOARDS, siteconst.PERM_POLICE,
		siteconst.PERM_POLICE_MAN, siteconst.PERM_BM, siteconst.PERM_GROUP_OP,
		siteconst.PERM_GROUP_LEAD,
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
		moderatedBy(0, 0),     // no moderators
		moderatedBy(me, 0),    // user is moderator
		moderatedBy(other, 0), // someone else is moderator
	}
	boards[0].NModerators = 0
	worlds := []world{
		{},
		{roles: GroupOp},
		{roles: GroupLead},
		{roles: GroupOp | GroupLead},
	}

	checked := 0
	for _, ps := range perms {
		p := who(ps)
		for _, b := range boards {
			for _, w := range worlds {
				for _, s := range CommunitySettings {
					want := legacyPsbCheckPerm(&p, b, w, legacyPerm[s.Key])
					got := CanEditSetting(w, &p, b, s.Key).OK()
					if got != want {
						t.Fatalf("mismatch key=%s perms=0x%x nmod=%d mod0=%d roles=%d: got=%v want=%v",
							s.Key, ps, b.NModerators, b.Moderators[0], w.roles, got, want)
					}
					checked++
				}
				// Also verify PERM_MODLOG_AUDIT == CanEditCommunity || CanSetCommunitySlowMode.
				const permModlogAudit = siteconst.PERM_BM | permPoliceOp | siteconst.PERM_BOARDS | siteconst.PERM_GROUP_OP
				wantAudit := legacyPsbCheckPerm(&p, b, w, permModlogAudit)
				gotAudit := Ask(w, &p, siteapi.CanEditCommunity, Target{Board: b}).OK() ||
					Ask(w, &p, siteapi.CanSetCommunitySlowMode, Target{Board: b}).OK()
				if gotAudit != wantAudit {
					t.Fatalf("mismatch modlog_audit perms=0x%x nmod=%d mod0=%d roles=%d: got=%v want=%v",
						ps, b.NModerators, b.Moderators[0], w.roles, gotAudit, wantAudit)
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("no combinations checked")
	}
}

// TestPoliceSlowModeBugConfirmation confirms that a non-moderator police user
// is denied by CanEditCommunity (the root cause of the cooldown save bug)
// while allowed by CanSetCommunitySlowMode.
func TestPoliceSlowModeBugConfirmation(t *testing.T) {
	police := who(user | siteconst.PERM_POLICE)
	b := moderatedBy(other, 0)
	if v := Ask(world{}, &police, siteapi.CanEditCommunity, Target{Board: b}); v.OK() {
		t.Fatalf("expected non-mod police to be denied by CanEditCommunity")
	}
	if v := Ask(world{}, &police, siteapi.CanSetCommunitySlowMode, Target{Board: b}); !v.OK() {
		t.Fatalf("expected police to be allowed by CanSetCommunitySlowMode, got %v", v)
	}
	if bad, v := CheckCommunitySettings(world{}, &police, b, []string{"bbs_cooldown"}); !v.OK() {
		t.Fatalf("expected police to edit bbs_cooldown, got bad=%s err=%v", bad, v)
	}
	if bad, v := CheckCommunitySettings(world{}, &police, b, []string{"bbs_cooldown", "title"}); v.OK() || bad != "title" {
		t.Fatalf("expected mixed edit to fail on title, got bad=%s err=%v", bad, v)
	}
}
