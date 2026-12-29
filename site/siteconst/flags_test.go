// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package siteconst

import (
	"testing"

	"bof/lib/flags"
)

// The bits of the records of the BBS go to BoF and back as they are, so they
// must be the same there.
func TestFlagsOfBoF(t *testing.T) {
	for _, c := range []struct {
		name     string
		bbs, bof uint32
	}{
		{"FILE_LOCAL", FILE_LOCAL, flags.PostLocalOnly},
		{"FILE_MARKED", FILE_MARKED, flags.PostBBSMarked},
		{"FILE_DIGEST", FILE_DIGEST, flags.PostBBSDigest},
		{"FILE_BOTTOM", FILE_BOTTOM, flags.PostFeatured},
		{"FILE_SOLVED", FILE_SOLVED, flags.PostSolved},
		{"FILE_HIDE", FILE_HIDE, flags.PostHidden},
		{"FILE_PETITION", FILE_PETITION, flags.PostBBSPetition},
		{"FILE_LEGACY_ANONYMOUS", FILE_LEGACY_ANONYMOUS, flags.PostBBSLegacyAnonymous},
		{"FILE_SUSPICIOUS", FILE_SUSPICIOUS, flags.PostBBSSuspicious},

		{"mail FILE_READ", FILE_READ, flags.PrivateMessageRead},
		{"mail FILE_MARKED", FILE_MARKED, flags.PrivateMessageBBSMarked},
		{"mail FILE_REPLIED", FILE_REPLIED, flags.PrivateMessageBBSReplied},
		{"mail FILE_MULTI", FILE_MULTI, flags.PrivateMessageBBSMulti},

		{"gem FILE_MARKED", FILE_MARKED, flags.BBSGemMarked},
		{"gem FILE_HIDE", FILE_HIDE, flags.BBSGemHidden},
		{"gem FILE_BM", FILE_BM, flags.BBSGemModeratorOnly},

		{"BRD_GROUPBOARD", BRD_GROUPBOARD, flags.CommunityBBSGroup},
		{"BRD_HIDE", BRD_HIDE, flags.CommunityHidden},
		{"BRD_ANONYMOUS", BRD_ANONYMOUS, flags.CommunityBBSAnonymous},
		{"BRD_NO_COMMENTS", BRD_NO_COMMENTS, flags.CommunityBBSCommentsDisabled},
		{"BRD_NO_DOWNVOTE", BRD_NO_DOWNVOTE, flags.CommunityBBSNoDownvotes},
		{"BRD_RESTRICTEDPOST", BRD_RESTRICTEDPOST, flags.CommunityBBSMembersPost},
		{"BRD_OVER18", BRD_OVER18, flags.CommunityNSFW},
		{"BRD_NOREPLY", BRD_NOREPLY, flags.CommunityBBSRepliesDisabled},

		{"PERM_BASIC", PERM_BASIC, flags.PersonNotBanned},
		{"PERM_POST", PERM_POST, flags.PersonCanCreatePost},
		{"PERM_ACCEPTED", PERM_ACCEPTED, flags.PersonAcceptedApplication},
		{"PERM_XEMPT", PERM_XEMPT, flags.PersonBBSNeverExpires},
		{"PERM_BM", PERM_BM, flags.PersonBBSModeratorAllowed},
		{"PERM_SYSOP", PERM_SYSOP, flags.PersonAdmin},
		{"PERM_VIOLATELAW", PERM_VIOLATELAW, flags.PersonSilenced},
		{"PERM_NEED_APPROVAL", PERM_NEED_APPROVAL, flags.PersonBBSNeedsApproval},
	} {
		if c.bbs != c.bof {
			t.Errorf("%s is %#x, %#x in BoF", c.name, c.bbs, c.bof)
		}
	}
}
