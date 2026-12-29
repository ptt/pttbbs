/*
 * site_settings.h - single source of truth for per-field board setting rules.
 *
 * Used by site/siteconst/gen/consts.c (Go policy table), site/adapter/host.c
 * (C settings table for bof), and mbbsd/board.c (b_config menu).
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#ifndef SITE_SETTINGS_H
#define SITE_SETTINGS_H

#ifdef ALLOW_BM_SET_NOSELFDELPOST
# define SITE_SELFDEL_FLAGS BOF_SETTING_ALSO_MODERATE
# define SITE_SELFDEL_ROLE  "moderator"
#else
# define SITE_SELFDEL_FLAGS 0
# define SITE_SELFDEL_ROLE  "group_lead"
#endif

/* X(key, attr, ability_id, flags, role, web_editable) */
#define SITE_COMMUNITY_SETTINGS(X) \
    X("title",                      0,                    MODERATE_COMMUNITY,        0,                        "moderator",       1) \
    X("hidden",                     BRD_HIDE,             MODERATE_COMMUNITY,        0,                        "moderator",       1) \
    X("nsfw",                       BRD_OVER18,           MODERATE_COMMUNITY,        0,                        "moderator",       1) \
    X("bbs_bmcount",                BRD_BMCOUNT,          MODERATE_COMMUNITY,        0,                        "moderator",       1) \
    X("bbs_comments_enabled",       BRD_NO_COMMENTS,      MODERATE_COMMUNITY,        0,                        "moderator",       1) \
    X("bbs_comment_edit_enabled",   BRD_COMMENT_READONLY, MODERATE_COMMUNITY,        0,                        "moderator",       1) \
    X("bbs_rating_enabled",         BRD_SCORE,            MODERATE_COMMUNITY,        0,                        "moderator",       1) \
    X("bbs_downvote_enabled",       BRD_NO_DOWNVOTE,      MODERATE_COMMUNITY,        0,                        "moderator",       1) \
    X("bbs_bnote",                  0,                    MODERATE_COMMUNITY,        0,                        "moderator",       1) \
    X("bbs_petition_limit_logins",  0,                    MODERATE_COMMUNITY,        0,                        "moderator",       1) \
    X("bbs_petition_limit_badpost", 0,                    MODERATE_COMMUNITY,        0,                        "moderator",       1) \
    X("bbs_fast_comment_pause",     BRD_NO_FAST_COMMENT,  MODERATE_COMMUNITY,        BOF_SETTING_FAST_COMMENT, "moderator",       1) \
    X("bbs_comment_show_ip",        BRD_COMMENT_SHOWIP,   MODERATE_COMMUNITY,        0,                        "moderator",       1) \
    X("bbs_aligned_comment",        BRD_ALIGNEDCMT,       MODERATE_COMMUNITY,        0,                        "moderator",       1) \
    X("bbs_cplog",                  BRD_CPLOG,            MODERATE_COMMUNITY,        0,                        "moderator",       1) \
    X("bbs_restricted_post",        BRD_RESTRICTEDPOST,   ADMINISTER_COMMUNITY,      0,                        "board_admin",     1) \
    X("bbs_no_reply",               BRD_NOREPLY,          MANAGE_COMMUNITY_SETTINGS, 0,                        "group_lead",      1) \
    X("bbs_no_self_del",            BRD_NOSELFDELPOST,    MANAGE_COMMUNITY_SETTINGS, SITE_SELFDEL_FLAGS,       SITE_SELFDEL_ROLE, 1) \
    X("bbs_bm_mask_content",        BRD_BM_MASK_CONTENT,  MANAGE_COMMUNITY_SETTINGS, 0,                        "group_lead",      1) \
    X("bbs_cooldown",               BRD_COOLDOWN,         SET_COMMUNITY_SLOW_MODE,   BOF_SETTING_NEEDS_REASON, "police",          1) \
    X("bbs_post_limit_logins",      0,                    MANAGE_COMMUNITY_SETTINGS, 0,                        "group_lead",      0) \
    X("bbs_post_limit_badpost",     0,                    MANAGE_COMMUNITY_SETTINGS, 0,                        "group_lead",      0)

#endif /* SITE_SETTINGS_H */
