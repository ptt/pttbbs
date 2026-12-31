/*
 * fs.h - the files backend of bof (Birds Of Feather), for backends
 * made of it.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 * The operations of bof_community_files (site/adapter/fs/): the calls of bof.h of
 * the same names (without bof_fs_), with the context of the backend
 * first. A backend that keeps the files of the boards as its cache (as
 * nest.svc's does, bof/backend/nest.c) calls them to keep the cache in
 * step, or uses them as its own operations where the files are what it
 * has. Lower than these, the primitives of the files themselves are in
 * files.h.
 */

#ifndef SITE_INCLUDE_FS_H
#define SITE_INCLUDE_FS_H

#include "bof.h"

#ifdef __cplusplus
extern "C" {
#endif

#define BOF_FS_WRITE(name, req_t, out_t) \
    bof_error_t bof_fs_##name(void *ctx, const bof_actor_t *actor, \
                              const req_t *req, out_t *out)
BOF_FS_WRITE(create_post, bof_create_post_t, bof_post_response_t);
BOF_FS_WRITE(edit_post, bof_edit_post_t, bof_post_response_t);
BOF_FS_WRITE(delete_post, bof_delete_post_t, bof_post_result_t);
BOF_FS_WRITE(remove_post, bof_remove_post_t, bof_post_result_t);
BOF_FS_WRITE(remove_posts, bof_remove_posts_t, int);
BOF_FS_WRITE(purge_posts, bof_purge_posts_t, int);
BOF_FS_WRITE(bbs_restore_post, bof_bbs_restore_post_t, bof_post_response_t);
BOF_FS_WRITE(bbs_hide_post, bof_bbs_hide_post_t, bof_post_response_t);
BOF_FS_WRITE(feature_post, bof_feature_post_t, bof_post_response_t);
BOF_FS_WRITE(bbs_set_post_modes, bof_bbs_set_post_modes_t,
             bof_post_response_t);
BOF_FS_WRITE(bbs_reset_post_score, bof_bbs_reset_post_score_t,
             bof_post_response_t);
BOF_FS_WRITE(bbs_mask_post, bof_bbs_mask_post_t, bof_post_response_t);
BOF_FS_WRITE(bbs_remove_crosspost, bof_bbs_remove_crosspost_t,
             bof_post_result_t);
BOF_FS_WRITE(create_comment, bof_create_comment_t, bof_comment_response_t);
BOF_FS_WRITE(edit_comment, bof_edit_comment_t, bof_comment_response_t);
BOF_FS_WRITE(remove_comment, bof_remove_comment_t, bof_comment_response_t);
BOF_FS_WRITE(remove_comments, bof_bbs_remove_comments_t, int);
BOF_FS_WRITE(create_report, bof_create_report_t, bof_report_t);
BOF_FS_WRITE(resolve_report, bof_resolve_report_t, bof_report_t);
BOF_FS_WRITE(resolve_item_reports, bof_bbs_resolve_item_reports_t, int);
BOF_FS_WRITE(create_community, bof_create_community_t,
             bof_create_community_response_t);
BOF_FS_WRITE(remove_community, bof_remove_community_t,
             bof_remove_community_response_t);
BOF_FS_WRITE(merge_communities, bof_bbs_merge_communities_t,
             bof_bbs_merge_communities_response_t);
BOF_FS_WRITE(rebuild_community, bof_bbs_rebuild_community_t,
             bof_bbs_rebuild_community_response_t);
#undef BOF_FS_WRITE
/* Only sets or clears FILE_HIDE in the record of post, for a backend that
 * changed the content. */
bof_error_t bof_fs_bbs_hide_record(const bof_post_ref_t *post, int hidden,
                                   bof_post_response_t *out);
/* bof_files_prune() with the posts of bof. */
int bof_fs_prune(const char *dir, uint16_t keep_modes, int keep_records,
                 int durable,
                 int (*selected)(const bof_post_t *post, int index, void *ctx),
                 void (*removed)(const bof_post_t *post, void *ctx),
                 void *ctx, const char *deleter);
bof_error_t bof_fs_ban_from_community(void *ctx, const bof_actor_t *actor,
                                      const bof_ban_from_community_t *req);
bof_error_t bof_fs_rename_community(void *ctx, const bof_actor_t *actor,
                                    const bof_bbs_rename_community_t *req);
bof_error_t bof_fs_edit_community(void *ctx, const bof_actor_t *actor,
                                  const bof_edit_community_t *req);
bof_error_t bof_fs_create_community_link(void *ctx, const bof_actor_t *actor,
                                         const bof_bbs_community_link_t *req);
bof_error_t bof_fs_delete_community_link(void *ctx, const bof_actor_t *actor,
                                         const bof_bbs_community_link_t *req);
bof_error_t bof_fs_remove_community_links(void *ctx, const bof_actor_t *actor,
                                          int bbs_board_id, int *count);
int bof_fs_write_modlog(void *ctx, const char *community,
                        const bof_actor_t *actor, const char *reason,
                        int reason_audit_only, const bof_modlog_t *m);
int bof_fs_note_modlog_edit(void *ctx, const char *community,
                            const bof_actor_t *actor);
/* Appends the records of an action to the modlog files of community (the
 * public one only if msg is not empty). */
/* What bof_site.ops has (site/adapter/host.c). */
struct bof_site_ops_t;
extern const struct bof_site_ops_t bof_site_ops;

void bof_fs_append_modlog(const char *community, const char *msg,
                          const char *amsg);
bof_error_t bof_fs_get_posts(void *ctx, const bof_get_posts_t *req,
                             bof_get_posts_response_t *out);
bof_error_t bof_fs_get_post(void *ctx, const bof_get_post_t *req,
                            bof_get_post_response_t *out);
bof_error_t bof_fs_bbs_get_post_body(void *ctx, const bof_post_ref_t *post,
                                     const char *dest_path,
                                     bof_post_version_t *ver);
bof_error_t bof_fs_get_comments(void *ctx, const bof_get_comments_t *req,
                                bof_get_comments_response_t *out);
bof_error_t bof_fs_list_reports(void *ctx, const bof_list_reports_t *req,
                                bof_list_reports_response_t *out);
int bof_fs_post_version_matches(void *ctx, const bof_post_ref_t *post,
                                const bof_post_version_t *ver);
bof_error_t bof_fs_refresh_post(void *ctx, const bof_post_ref_t *post);
bof_error_t bof_fs_find_post(void *ctx, const bof_post_key_t *key,
                             bof_found_post_t *out);
bof_error_t bof_fs_get_post_revisions(void *ctx, const bof_post_ref_t *post,
                                      int *count);
bof_error_t bof_fs_get_post_revision_file(void *ctx,
                                          const bof_post_ref_t *post, int rev,
                                          char *path, size_t sz);
bof_error_t bof_fs_list_post_revisions(
    void *ctx, const bof_list_post_revisions_t *req,
    bof_list_post_revisions_response_t *out);
bof_error_t bof_fs_get_archive_years(void *ctx, const char *community,
                                     bof_bbs_archive_year_t *years, int limit,
                                     int *count);
bof_error_t bof_fs_list_archived_posts(
    void *ctx, const bof_bbs_list_archived_posts_t *req,
    bof_bbs_list_archived_posts_response_t *out);

#ifdef __cplusplus
}
#endif

#endif /* SITE_INCLUDE_FS_H */
