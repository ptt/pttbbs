/*
 * bof_compat.h - the calls of bof (bof.h) that take or give texts, for the
 * BBS: bbs_* takes and gives them in the encoding of the program (MB, e.g.
 * Big5), as mbbsd and the tools have them, and bof UTF-8
 * (common/bbs/bof_compat.c). Dual-color characters go as SGR 66, bytes
 * that are not text as escapes, so nothing is lost on the way back.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 * The actor's name and from are taken in MB too; its bbs_role must be
 * UTF-8 already (mbbsd_actor()). Records (bof_post_t, ...) are converted by
 * site_convert.h. Calls of bof without texts are called as they are.
 */

#ifndef INCLUDE_BOF_COMPAT_H
#define INCLUDE_BOF_COMPAT_H

#include <stdarg.h>
#include <stddef.h>
#include <stdint.h>

#include "bof.h"

#ifdef __cplusplus
extern "C" {
#endif

/* A text of the program in UTF-8, and back, into buf (sz bytes). */
char *bbs_text_to_bof(const char *mb, char *buf, size_t sz);
char *bbs_text_from_bof(const char *utf8, char *buf, size_t sz);
/* The same, to free(); NULL for NULL. */
char *bbs_text_to_bof_dup(const char *mb);

/* Posts. */
bof_error_t bbs_create_post(const bof_actor_t *actor,
                            const bof_create_post_t *req,
                            bof_post_response_t *out);
void bbs_list_new_post(const bof_actor_t *actor, const bof_create_post_t *req,
                       const bof_post_t *listed);
bof_error_t bbs_edit_post(const bof_actor_t *actor, const bof_edit_post_t *req,
                          bof_post_response_t *out);
bof_error_t bbs_remove_post(const bof_actor_t *actor,
                            const bof_remove_post_t *req,
                            bof_post_result_t *out);
bof_error_t bbs_remove_crosspost(const bof_actor_t *actor,
                                 const bof_bbs_remove_crosspost_t *req,
                                 bof_post_result_t *out);
bof_error_t bbs_hide_post(const bof_actor_t *actor,
                          const bof_bbs_hide_post_t *req,
                          bof_post_response_t *out);
bof_error_t bbs_reset_post_score(const bof_actor_t *actor,
                                 const bof_bbs_reset_post_score_t *req,
                                 bof_post_response_t *out);
bof_error_t bbs_mask_post(const bof_actor_t *actor,
                          const bof_bbs_mask_post_t *req,
                          bof_post_response_t *out);
void bbs_removed_post_title(const bof_post_t *fh, const char *reason,
                            char *buf, size_t sz);
int bbs_format_post_header(char *buf, size_t sz, const char *author,
                           const char *nickname, const char *community,
                           const char *title, int64_t when);
int bbs_format_post_origin(char *buf, size_t sz, const char *from);
bof_error_t bbs_render_markdown(const char *mb_text, char **out_mb);

/* Comments. */
bof_error_t bbs_create_comment(const bof_actor_t *actor,
                               const bof_create_comment_t *req,
                               bof_comment_response_t *out);
bof_error_t bbs_edit_comment(const bof_actor_t *actor,
                             const bof_edit_comment_t *req,
                             bof_comment_response_t *out);
bof_error_t bbs_delete_comment(const bof_actor_t *actor,
                               const bof_delete_comment_t *req,
                               bof_comment_response_t *out);
bof_error_t bbs_remove_comment(const bof_actor_t *actor,
                               const bof_remove_comment_t *req,
                               bof_comment_response_t *out);
bof_error_t bbs_get_comments(const bof_get_comments_t *req,
                             bof_get_comments_response_t *out);
bof_error_t bbs_get_comment_revisions(
    const bof_get_comment_revisions_t *req,
    bof_get_comment_revisions_response_t *out);
bof_error_t bbs_list_post_revisions(
    const bof_list_post_revisions_t *req,
    bof_list_post_revisions_response_t *out);
/* The room for what is typed, in the columns of the program. */
int bbs_comment_width(const char *author_shown, int show_from);
void bbs_format_comment(char *buf, size_t sz, int vote,
                        const char *author_shown, const char *text,
                        const char *from, int64_t when);

/* Reports. */
bof_error_t bbs_create_report(const bof_actor_t *actor,
                              const bof_create_report_t *req,
                              bof_report_t *out);
bof_error_t bbs_list_reports(const bof_actor_t *actor,
                             const bof_list_reports_t *req,
                             bof_list_reports_response_t *out);

/* Boards. */
bof_error_t bbs_edit_settings(const bof_actor_t *actor,
                              const bof_bbs_edit_settings_t *req);
void bbs_format_policelog(char *title, size_t tsz, char *body, size_t bsz,
                          const char *user, const char *from,
                          const char *bname, const char *atitle,
                          const char *action, const char *reason, int toggle);
const bof_bbs_setting_t *bbs_get_setting(uint32_t attr);
char *bbs_petition_limits(const bof_community_t *community, char *buf,
                          size_t sz);
int bbs_post_type_name(const char *line, char *out, size_t sz);
int bbs_get_post_types(const char *community, bof_bbs_post_tag_name_t *out);

/* Accounts. */
bof_error_t bbs_set_perms(const bof_actor_t *actor,
                          const bof_bbs_set_perms_t *req, uint32_t *after);
bof_error_t bbs_set_roles(const bof_actor_t *actor,
                          const bof_bbs_set_perms_t *req, uint32_t *after);
bof_error_t bbs_set_registration(const bof_actor_t *actor,
                                 const bof_bbs_set_registration_t *req,
                                 uint32_t *level_after);
bof_error_t bbs_save_settings(const bof_actor_t *actor,
                              const bof_bbs_save_settings_t *req);
bof_error_t bbs_adjust(const bof_actor_t *actor, const bof_bbs_adjust_t *req,
                       bof_bbs_counters_t *out);
bof_error_t bbs_transfer(const bof_actor_t *actor,
                         const bof_bbs_transfer_t *req, int64_t *before,
                         int64_t *after);

/* Mails. */
bof_error_t bbs_create_private_message(const bof_actor_t *actor,
                                       const bof_create_private_message_t *req,
                                       bof_private_message_t *out);
bof_error_t bbs_mail_end(bof_bbs_mail_t *m, const bof_actor_t *actor,
                         bof_create_private_message_t *req,
                         bof_private_message_t *out);
int bbs_mail_to(bof_bbs_mail_t *m, const char *recipient, const char *owner,
                const char *title, uint16_t filemode);

/* The modlog: as bof_modlog_*(); the record m is bof's (UTF-8). */
bof_modlog_t *bbs_modlog_init(bof_modlog_t *m, bof_modlog_action_t action,
                              ...);
void bbs_modlog_add(bof_modlog_t *m, const char *label, const char *fmt, ...)
    BOF_PRINTF(3, 4);
void bbs_modlog_add_change(bof_modlog_t *m, const char *label,
                           const char *from, const char *to);
void bbs_modlog_set_field(bof_modlog_t *m, const char *label,
                          const char *fmt, ...) BOF_PRINTF(3, 4);
void bbs_modlog_set_change(bof_modlog_t *m, const char *label,
                           const char *from, const char *to);
void bbs_modlog_add_flags(bof_modlog_t *m, const char *label, uint32_t from,
                          uint32_t to, const char * const *names, int nnames);
void bbs_modlog_set_flags(bof_modlog_t *m, const char *label, uint32_t from,
                          uint32_t to, const char * const *names, int nnames);
void bbs_modlog_add_audit(bof_modlog_t *m, const char *label,
                          const char *fmt, ...) BOF_PRINTF(3, 4);
int bbs_modlog_format(const bof_actor_t *actor, const char *reason,
                      int reason_audit_only, const bof_modlog_t *m,
                      char **msg, char **amsg);
int bbs_modlog_write(const char *community, const bof_actor_t *actor,
                     const char *reason, int reason_audit_only,
                     const bof_modlog_t *m);

#ifdef __cplusplus
}
#endif

#endif /* INCLUDE_BOF_COMPAT_H */
