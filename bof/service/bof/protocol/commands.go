// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package protocol is the commands of bof.svc, for it and those who ask it.
package protocol

// Commands of bof.svc. Clients in C have them as strings, which
// bof/check_commands.py checks against these.
const (
	CmdBBSCheckAbilities            = "BBS_CHECK_ABILITIES"
	CmdBBSGetCommunityAccess        = "BBS_GET_COMMUNITY_ACCESS"
	CmdCheckProfile                 = "CHECK_PROFILE"
	CmdCreateAccount                = "CREATE_ACCOUNT"
	CmdBBSSetPerms                  = "BBS_SET_PERMS"
	CmdPurgePerson                  = "PURGE_PERSON"
	CmdRemovePerson                 = "REMOVE_PERSON"
	CmdRestorePerson                = "RESTORE_PERSON"
	CmdRemoveCommunity              = "REMOVE_COMMUNITY"
	CmdEditCommunity                = "EDIT_COMMUNITY"
	CmdCreateCommunity              = "CREATE_COMMUNITY"
	CmdBBSSetCommunityField           = "BBS_SET_COMMUNITY_FIELD"
	CmdBBSSetPostTags                 = "BBS_SET_POST_TAGS"
	CmdBBSSetCommunityUsers         = "BBS_SET_COMMUNITY_USERS"
	CmdCreatePost                   = "CREATE_POST"
	CmdBBSEditOwnPost               = "BBS_EDIT_OWN_POST"
	CmdCreatePostLike               = "CREATE_POST_LIKE"
	CmdBBSCheckComment              = "BBS_CHECK_COMMENT"
	CmdCreateComment                = "CREATE_COMMENT"
	CmdEditComment                  = "EDIT_COMMENT"
	CmdDeleteComment                = "DELETE_COMMENT"
	CmdRemoveComment                = "REMOVE_COMMENT"
	CmdSetContactEmail              = "SET_CONTACT_EMAIL"
	CmdCreatePrivateMessage         = "CREATE_PRIVATE_MESSAGE"
	CmdBBSCheckGroupPrivateMessage  = "BBS_CHECK_GROUP_PRIVATE_MESSAGE"
	CmdBBSCreateGroupPrivateMessage = "BBS_CREATE_GROUP_PRIVATE_MESSAGE"
	CmdMarkPrivateMessageAsRead     = "MARK_PRIVATE_MESSAGE_AS_READ"
	CmdMarkAllPrivateMessagesAsRead = "MARK_ALL_PRIVATE_MESSAGES_AS_READ"
	CmdDeletePrivateMessage         = "DELETE_PRIVATE_MESSAGE"
	CmdBBSSetModerators             = "BBS_SET_MODERATORS"
	CmdBanFromCommunity             = "BAN_FROM_COMMUNITY"
	CmdBBSCreatePetition              = "BBS_CREATE_PETITION"
	CmdBBSCheckPetition               = "BBS_CHECK_PETITION"
	CmdBBSSignPetition                = "BBS_SIGN_PETITION"
	CmdBBSCreatePoll                  = "BBS_CREATE_POLL"
	CmdBBSVotePoll                    = "BBS_VOTE_POLL"
	CmdClosePoll                    = "CLOSE_POLL"
	CmdRemovePoll                   = "REMOVE_POLL"
	CmdRemovePolls                  = "REMOVE_POLLS"
	CmdEditPost                     = "EDIT_POST"
	CmdDeletePost                   = "DELETE_POST"
	CmdBBSRemovePosts               = "BBS_REMOVE_POSTS"
	CmdRemovePost                   = "REMOVE_POST"
	CmdApproveRegistrationApplication = "APPROVE_REGISTRATION_APPLICATION"
	CmdCreateReport                 = "CREATE_REPORT"
	CmdResolveReport                = "RESOLVE_REPORT"
	CmdFeaturePost                  = "FEATURE_POST"
	CmdLockPost                     = "LOCK_POST"
	CmdBBSSetPostModes              = "BBS_SET_POST_MODES"
	CmdSaveUserSettings             = "SAVE_USER_SETTINGS"
	CmdChangePassword               = "CHANGE_PASSWORD"
	CmdPasswordChangeAfterReset     = "PASSWORD_CHANGE_AFTER_RESET"
	CmdBBSSetPassword               = "BBS_SET_PASSWORD"
	CmdBBSVerifyPassword            = "BBS_VERIFY_PASSWORD"
	CmdGenerateTOTPSecret           = "GENERATE_TOTP_SECRET"
	CmdUpdateTOTP                   = "UPDATE_TOTP"
	CmdBBSVerifyTOTP                = "BBS_VERIFY_TOTP"
	CmdBBSAcceptUserAgreement       = "BBS_ACCEPT_USER_AGREEMENT"
	CmdBBSAccountUnlocked           = "BBS_ACCOUNT_UNLOCKED"
	CmdBBSCheckNewName              = "BBS_CHECK_NEW_NAME"
)

// GroupMailBatch is how many recipients CmdBBSCreateGroupPrivateMessage takes.
// Send to more in batches, so that each is answered in time.
const GroupMailBatch = 50
