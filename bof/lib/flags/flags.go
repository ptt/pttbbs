// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package flags has the bits that the services keep in their databases and
// send: the storage format of BoF, so their values never change. A site whose
// records have bits of its own maps them; its tests check those that are the
// same (site/siteconst). In C, those of posts and private
// messages are in bof_const.h.
//
// Names are Lemmy's, or else Discourse's; BBS is for what neither has.
package flags

// Of a post (bbs_modes; filemode in nest.db).
const (
	PostLocalOnly          = 0x0001 // not sent to other sites
	PostBBSMarked          = 0x0002 // kept
	PostBBSDigest          = 0x0004 // old ones only
	PostFeatured           = 0x0008 // Lemmy's featured_community
	PostSolved             = 0x0010
	PostHidden             = 0x0020 // nest.svc keeps it as Post.Hidden instead
	PostBBSPetition        = 0x0040
	PostBBSLegacyAnonymous = 0x0080 // old ones only
	PostBBSSuspicious      = 0x0100
)

// Of a private message.
const (
	PrivateMessageRead       = 0x0001
	PrivateMessageBBSMarked  = 0x0002
	PrivateMessageBBSReplied = 0x0004
	PrivateMessageBBSMulti   = 0x0008 // to many
)

// Of an entry of the gem area.
const (
	BBSGemMarked        = 0x0002
	BBSGemHidden        = 0x0020
	BBSGemModeratorOnly = 0x0040
)

// Of a community (bbs_attr; flags in nest.db). Those that no service looks at
// are not here.
const (
	CommunityBBSGroup            = 0x00000008 // of communities
	CommunityHidden              = 0x00000010
	CommunityBBSAnonymous        = 0x00000040
	CommunityBBSCommentsDisabled = 0x00001000
	CommunityBBSNoDownvotes      = 0x00010000
	CommunityBBSMembersPost      = 0x00040000 // nobody else may
	CommunityNSFW                = 0x01000000
	CommunityBBSRepliesDisabled  = 0x02000000
)

// Of a person (bbs_userlevel).
const (
	PersonNotBanned           = 0x00000001
	PersonCanCreatePost       = 0x00000008
	PersonAcceptedApplication = 0x00000010
	PersonBBSNeverExpires     = 0x00000100
	PersonBBSModeratorAllowed = 0x00000400 // may be made one
	PersonAdmin               = 0x00004000
	PersonSilenced            = 0x00020000
	PersonBBSNeedsApproval    = 0x00080000 // accepted by hand only
)
