/*
 * bof_strings.h - the texts that BoF shows or keeps for people, which who
 * links libbof gives (common/bbs/bof_strings.c): BoF has none of its own.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#ifndef BOF_STRINGS_H
#define BOF_STRINGS_H

#include "bof.h"

/* Arrays, so that they can be in the tables of static data. */

/* Settings of boards. */
extern const char bof_str_set_hidden[];
extern const char bof_str_set_hot_when_hidden[];
extern const char bof_str_set_post_by_others[];
extern const char bof_str_set_reply[];
extern const char bof_str_set_self_delete[];
extern const char bof_str_set_comments[];
extern const char bof_str_set_comment_edit[];
extern const char bof_str_set_rating[];
extern const char bof_str_set_downvote[];
extern const char bof_str_set_minors[];
extern const char bof_str_set_title[];
extern const char bof_str_set_petition_limits[];
extern const char bof_str_set_comment_show_ip[];
extern const char bof_str_set_aligned_comment[];
extern const char bof_str_set_bm_mask_content[];
extern const char bof_str_set_cplog[];
extern const char bof_str_set_cooldown[];
extern const char bof_str_set_fast_comment[];
extern const char bof_str_set_post_limit_logins[];
extern const char bof_str_set_post_limit_badpost[];

/* Their values. */
extern const char bof_str_hidden[];
extern const char bof_str_open_to_all[];
extern const char bof_str_may[];
extern const char bof_str_may_not[];
extern const char bof_str_off[];
extern const char bof_str_on[];
extern const char bof_str_forbidden[];
extern const char bof_str_allowed[];
extern const char bof_str_no_limit[];
extern const char bof_str_record_on[];
extern const char bof_str_record_off[];
extern const char bof_str_aligned[];
extern const char bof_str_unaligned[];
extern const char bof_str_can[];
extern const char bof_str_cannot[];
extern const char bof_str_will[];
extern const char bof_str_will_not[];
extern const char bof_str_cooldown_on[];
extern const char bof_str_cooldown_off[];

/* Limits, as "<logins> 20 <at least> / <badpost> 3 <at most>". */
extern const char bof_str_limit_logins[];
extern const char bof_str_limit_badpost[];
extern const char bof_str_limit_at_least[];
extern const char bof_str_limit_at_most[];

/* What moderators write for a board. */
extern const char bof_str_field_sidebar[];
extern const char bof_str_field_submit_text[];
extern const char bof_str_field_bbs_modlog_text[];
extern const char bof_str_field_allowed_users[];
extern const char bof_str_field_poll_allowed_users[];
extern const char bof_str_field_post_tags[];

/* Actions of the modlog. */
#define BOF_X(code, name, args) extern const char bof_str_mod_##name[];
BOF_MODLOG_ACTIONS(BOF_X)
#undef BOF_X

/* Who did them. */
extern const char bof_str_role_moderator[];
extern const char bof_str_role_group_lead[];
extern const char bof_str_role_group_op[];
extern const char bof_str_role_board_admin[];
extern const char bof_str_role_sysop[];
extern const char bof_str_role_staff[];

/* The header and the last lines of posts. */
extern const char bof_str_site_name[];
extern const char bof_str_post_author[];
extern const char bof_str_post_author_mail[];  /* of posts that came by mail */
extern const char bof_str_post_board[];
extern const char bof_str_post_title[];
extern const char bof_str_post_time[];
extern const char bof_str_post_origin[];
extern const char bof_str_post_from[];
extern const char bof_str_post_url[];
extern const char bof_str_post_mark[];      /* starts a line of the system */
extern const char bof_str_ref_mark[];
extern const char bof_str_announce[];       /* a title that users may not use */

/* What is left of posts deleted (by the author), removed or hidden. */
extern const char bof_str_deleted_title[];
extern const char bof_str_removed_title[];
extern const char bof_str_recycle_bin[];    /* the owner of files moved there */
extern const char bof_str_delete_reason[];
extern const char bof_str_hidden_body[];

/* Comments in the files of posts, and what is left of removed ones: "(<who>
 * <removed> <creator> <removed_of> <reason>)". */
extern const char bof_str_comment_push[];
extern const char bof_str_comment_boo[];
extern const char bof_str_comment_arrow[];
extern const char bof_str_comment_removed[];
extern const char bof_str_comment_removed_old[];  /* as notes once said */
extern const char bof_str_comment_removed_of[];

/* Lines with masked text say this. */
extern const char bof_str_masked_line[];

/* Notes, as formats of strings. */
extern const char bof_str_note_comment_removed[];  /* when, by, reason, creator, content */
extern const char bof_str_note_comments_removed[];  /* when, by, reason, how many */
extern const char bof_str_note_comment_edited[];   /* when, by, creator, old content */
extern const char bof_str_note_masked[];           /* by, when, reason */
extern const char bof_str_note_mask_pattern[];     /* pattern */
extern const char bof_str_note_score_reset[];      /* by, when */

/* Others. */
extern const char bof_str_item[];
extern const char bof_str_modlog_lquote[];  /* around what it is about */
extern const char bof_str_modlog_rquote[];
extern const char bof_str_modlog_edited[];  /* the public one, by hand */
extern const char bof_str_by[];
extern const char bof_str_why[];
extern const char bof_str_reason[];         /* of a change of the title */
extern const char bof_str_post[];
extern const char bof_str_title[];
extern const char bof_str_comment[];
extern const char bof_str_poll[];
extern const char bof_str_votes[];          /* after a number */

/* Formats police log title and body in UTF-8 (shared by mbbsd and bof.svc). */
void bbs_format_policelog_utf8(char *title, size_t tsz, char *body, size_t bsz,
                               const char *user, const char *from,
                               const char *bname, const char *atitle,
                               const char *action, const char *reason,
                               int toggle);
extern const char bof_str_moderators[];
extern const char bof_str_moderator_notes[];
extern const char bof_str_ellipsis[];

#endif
