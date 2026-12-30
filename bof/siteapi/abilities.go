// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package siteapi

// Ability is what bof asks a site before it does something for a person. Its
// text is what services send: it never changes. Those of C are the same
// (BOF_ABILITIES in bof.h); a test of the site compares them.
type Ability string

const (
	CanSeeCommunity                   Ability = "see_community"
	CanCreatePost                     Ability = "create_post"
	CanEditPost                       Ability = "edit_post"
	CanDeletePost                     Ability = "delete_post" // its creator
	CanCreateComment                  Ability = "create_comment"
	CanCreatePostLike                 Ability = "create_post_like"
	CanModerateCommunity              Ability = "moderate_community"
	CanEditCommunity                  Ability = "edit_community"
	CanCreateCommunity                Ability = "create_community"
	CanRemoveCommunity                Ability = "remove_community"
	CanAddModToCommunity              Ability = "add_mod_to_community"
	CanPurgePerson                    Ability = "purge_person"
	CanListReports                    Ability = "list_reports" // of the whole site
	CanGetModlog                      Ability = "get_modlog"   // of the whole site
	CanSeeIP                          Ability = "see_ip"
	CanCreatePrivateMessage           Ability = "create_private_message"
	CanCreateGroupPrivateMessage      Ability = "create_group_private_message"
	CanApproveRegistrationApplication Ability = "approve_registration_application"
	CanEditPerson                     Ability = "edit_person"
	CanAdministerPerson               Ability = "administer_person"
	CanAddAdmin                       Ability = "add_admin"
	CanBBSAnnounce                    Ability = "bbs_announce"
	CanBBSHidePost                    Ability = "bbs_hide_post"
	CanBBSRenameCommunity             Ability = "bbs_rename_community"
	CanBBSRebuildCommunity            Ability = "bbs_rebuild_community"
	CanBBSLinkCommunity               Ability = "bbs_link_community"
	CanBBSVotePoll                    Ability = "bbs_vote_poll"
	CanBBSSignPetition                Ability = "bbs_sign_petition"
	CanBBSRemovePetition              Ability = "bbs_remove_petition"
	CanBBSRegisterByEmail             Ability = "bbs_register_by_email"
	CanManageCommunitySettings        Ability = "manage_community_settings"
	CanSetCommunitySlowMode           Ability = "set_community_slow_mode"
	CanAdministerCommunity            Ability = "administer_community"
	CanBBSSeeHiddenGem                Ability = "bbs_see_hidden_gem"
	CanBBSQueryLogins                 Ability = "bbs_query_logins"
	CanBBSEditXfiles                  Ability = "bbs_edit_xfiles"
	CanBBSSearchUsers                 Ability = "bbs_search_users"
	CanBBSVerifySearch                Ability = "bbs_verify_search"
	CanBBSViolateLaw                  Ability = "bbs_violate_law"
)

// Abilities has all of them, in the order of C.
var Abilities = []Ability{
	CanSeeCommunity, CanCreatePost, CanEditPost, CanDeletePost, CanCreateComment,
	CanCreatePostLike, CanModerateCommunity, CanEditCommunity, CanCreateCommunity,
	CanRemoveCommunity, CanAddModToCommunity, CanPurgePerson, CanListReports,
	CanGetModlog, CanSeeIP, CanCreatePrivateMessage, CanCreateGroupPrivateMessage,
	CanApproveRegistrationApplication, CanEditPerson, CanAdministerPerson,
	CanAddAdmin, CanBBSAnnounce, CanBBSHidePost, CanBBSRenameCommunity,
	CanBBSRebuildCommunity, CanBBSLinkCommunity, CanBBSVotePoll,
	CanBBSSignPetition, CanBBSRemovePetition, CanBBSRegisterByEmail,
	CanManageCommunitySettings, CanSetCommunitySlowMode, CanAdministerCommunity,
	CanBBSSeeHiddenGem, CanBBSQueryLogins,
	CanBBSEditXfiles, CanBBSSearchUsers, CanBBSVerifySearch, CanBBSViolateLaw,
}

// Denial is why not (BOF_DENIALS in C), for a UI to say in its own words.
type Denial string

const (
	DeniedNone            Denial = "none"
	DeniedNoCommunity     Denial = "no_community"
	DeniedReadOnly        Denial = "read_only"
	DeniedMuted           Denial = "muted"
	DeniedNotVerified     Denial = "not_verified"
	DeniedRestricted      Denial = "restricted"
	DeniedUnpaidTicket    Denial = "unpaid_ticket"
	DeniedLevel           Denial = "level"
	DeniedTooFewLogins    Denial = "too_few_logins"
	DeniedTooManyBadposts Denial = "too_many_badposts"
	DeniedNoComments      Denial = "no_comments"
	DeniedDeleted         Denial = "deleted"
	DeniedHidden          Denial = "hidden"
	DeniedAdultsOnly      Denial = "adults_only"
	DeniedRole            Denial = "role"
	DeniedTooNew          Denial = "too_new"
	DeniedRecipient       Denial = "recipient"
)

// Denials has all of them, in the order of C.
var Denials = []Denial{
	DeniedNone, DeniedNoCommunity, DeniedReadOnly, DeniedMuted, DeniedNotVerified,
	DeniedRestricted, DeniedUnpaidTicket, DeniedLevel, DeniedTooFewLogins,
	DeniedTooManyBadposts, DeniedNoComments, DeniedDeleted, DeniedHidden,
	DeniedAdultsOnly, DeniedRole, DeniedTooNew, DeniedRecipient,
}
