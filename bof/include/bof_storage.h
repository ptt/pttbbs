/*
 * bof_storage.h - the storage virtualization of bof (Birds Of Feather).
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 *   mbbsd -> bof API (bof.h) -> storage virtualization -> storage backends
 *                     communities (boards, posts, ...): files, nest.svc
 *                     mailboxes:                        files, mailbox.svc
 *
 * Each component has its own table of operations and one backend, chosen
 * apart from the others, so a site may move one before another.
 *
 * One backend keeps the communities (bof_community_set()): their posts,
 * comments, votes, reports and modlog. Every call of the bof API about
 * them goes to it, after the API has checked the actor and the request. An
 * operation the backend does not have (NULL) gives
 * bbs_storage_not_supported. A backend may be made of others: nest.svc's
 * keeps posts in nest.svc and the files of the boards as its cache, by
 * calling the files backend itself, so the two stay in step in one place.
 * There is no fan-out of writes to several backends: copies kept apart
 * (e.g. a search index) follow the one backend, by its log or a resync.
 *
 * Posts are named by their board and file name (bof_post_ref_t.community
 * and the file name of bbs_header); the position in a list (bbs_dir,
 * bbs_index) is for the files backend. Records for the modlog given with
 * an action are written (by write_modlog) by the bof API once the backend
 * did it.
 */

#ifndef INCLUDE_BOF_STORAGE_H
#define INCLUDE_BOF_STORAGE_H

#include "bof.h"

#ifdef __cplusplus
extern "C" {
#endif

/* Where a backend made of others logs what it could not keep in step
 * (e.g. the cache of nest.svc's), to be synchronized again. */
#define BOF_STORAGE_LOG "log/bof_storage.log"

/* The operations of a backend of the communities; ctx is what it was set
 * with. They are the calls of bof.h of the same names. */
typedef struct bof_community_ops_t {
    const char *name;

    /* Posts. */
    bof_error_t (*create_post)(void *ctx, const bof_actor_t *actor,
                               const bof_create_post_t *req,
                               bof_post_response_t *out);
    bof_error_t (*edit_post)(void *ctx, const bof_actor_t *actor,
                             const bof_edit_post_t *req,
                             bof_post_response_t *out);
    bof_error_t (*delete_post)(void *ctx, const bof_actor_t *actor,
                               const bof_delete_post_t *req,
                               bof_post_result_t *out);
    bof_error_t (*remove_post)(void *ctx, const bof_actor_t *actor,
                               const bof_remove_post_t *req,
                               bof_post_result_t *out);
    bof_error_t (*remove_posts)(void *ctx, const bof_actor_t *actor,
                                const bof_remove_posts_t *req, int *count);
    bof_error_t (*purge_posts)(void *ctx, const bof_actor_t *actor,
                               const bof_purge_posts_t *req, int *count);
    bof_error_t (*restore_post)(void *ctx, const bof_actor_t *actor,
                                const bof_bbs_restore_post_t *req,
                                bof_post_response_t *out);
    bof_error_t (*hide_post)(void *ctx, const bof_actor_t *actor,
                             const bof_bbs_hide_post_t *req,
                             bof_post_response_t *out);
    bof_error_t (*feature_post)(void *ctx, const bof_actor_t *actor,
                                const bof_feature_post_t *req,
                                bof_post_response_t *out);
    bof_error_t (*set_post_modes)(void *ctx, const bof_actor_t *actor,
                                  const bof_bbs_set_post_modes_t *req,
                                  bof_post_response_t *out);
    bof_error_t (*reset_post_score)(void *ctx, const bof_actor_t *actor,
                                    const bof_bbs_reset_post_score_t *req,
                                    bof_post_response_t *out);
    bof_error_t (*mask_post)(void *ctx, const bof_actor_t *actor,
                             const bof_bbs_mask_post_t *req,
                             bof_post_response_t *out);
    bof_error_t (*remove_crosspost)(void *ctx, const bof_actor_t *actor,
                                    const bof_bbs_remove_crosspost_t *req,
                                    bof_post_result_t *out);
    bof_error_t (*create_post_like)(void *ctx, const bof_actor_t *actor,
                                    const bof_create_post_like_t *req,
                                    bof_post_like_response_t *out);

    /* Comments. */
    bof_error_t (*create_comment)(void *ctx, const bof_actor_t *actor,
                                  const bof_create_comment_t *req,
                                  bof_comment_response_t *out);
    bof_error_t (*edit_comment)(void *ctx, const bof_actor_t *actor,
                                const bof_edit_comment_t *req,
                                bof_comment_response_t *out);
    bof_error_t (*delete_comment)(void *ctx, const bof_actor_t *actor,
                                  const bof_delete_comment_t *req,
                                  bof_comment_response_t *out);
    bof_error_t (*remove_comment)(void *ctx, const bof_actor_t *actor,
                                  const bof_remove_comment_t *req,
                                  bof_comment_response_t *out);

    /* Reports. */
    bof_error_t (*create_report)(void *ctx, const bof_actor_t *actor,
                                 const bof_create_report_t *req,
                                 bof_report_t *out);
    bof_error_t (*resolve_report)(void *ctx, const bof_actor_t *actor,
                                  const bof_resolve_report_t *req,
                                  bof_report_t *out);
    bof_error_t (*resolve_item_reports)(
        void *ctx, const bof_actor_t *actor,
        const bof_bbs_resolve_item_reports_t *req, int *count);

    /* The modlog: 0 or -1. */
    int (*write_modlog)(void *ctx, const char *community,
                        const bof_actor_t *actor, const char *reason,
                        int reason_audit_only, const bof_modlog_t *m);
    int (*note_modlog_edit)(void *ctx, const char *community,
                            const bof_actor_t *actor);

    /* Reads. */
    bof_error_t (*get_posts)(void *ctx, const bof_get_posts_t *req,
                             bof_get_posts_response_t *out);
    bof_error_t (*get_post)(void *ctx, const bof_get_post_t *req,
                            bof_get_post_response_t *out);
    bof_error_t (*get_post_body)(void *ctx, const bof_post_ref_t *post,
                                 const char *dest_path,
                                 bof_post_version_t *ver);
    bof_error_t (*get_comments)(void *ctx, const bof_get_comments_t *req,
                                bof_get_comments_response_t *out);
    bof_error_t (*get_comment_revisions)(
        void *ctx, const bof_get_comment_revisions_t *req,
        bof_get_comment_revisions_response_t *out);
    bof_error_t (*list_reports)(void *ctx, const bof_list_reports_t *req,
                                bof_list_reports_response_t *out);
    bof_error_t (*get_modlog)(void *ctx, const bof_get_modlog_t *req,
                              bof_get_modlog_response_t *out);
    bof_error_t (*list_post_likes)(void *ctx,
                                   const bof_list_post_likes_t *req,
                                   bof_list_post_likes_response_t *out);
    bof_error_t (*list_crossposts)(void *ctx,
                                   const bof_list_crossposts_t *req,
                                   bof_list_crossposts_response_t *out);
    bof_error_t (*get_crosspost_parent)(void *ctx,
                                        const bof_get_crosspost_parent_t *req,
                                        bof_post_key_t *out);
    bof_error_t (*check_crosspost)(void *ctx, const bof_actor_t *actor,
                                   const bof_check_crosspost_t *req,
                                   bof_check_crosspost_response_t *out);
    /* 1 if the post still has the content of ver, else 0. */
    int (*post_version_matches)(void *ctx, const bof_post_ref_t *post,
                                const bof_post_version_t *ver);
    bof_error_t (*refresh_post)(void *ctx, const bof_post_ref_t *post);
    /* IDs (Lemmy's post.id), where the backend keeps them. */
    bof_error_t (*get_post_id)(void *ctx, const bof_post_ref_t *post,
                               bof_post_id_t *id);
    bof_error_t (*get_post_key)(void *ctx, bof_post_id_t id,
                                bof_post_key_t *key);
    bof_error_t (*find_post)(void *ctx, const bof_post_key_t *key,
                             bof_found_post_t *out);
    bof_error_t (*get_community_id)(void *ctx, const char *name,
                                    bof_community_id_t *id);
    /* The time capsule: versions of posts and the recycle bin. */
    bof_error_t (*get_post_revisions)(void *ctx, const bof_post_ref_t *post,
                                      int *count);
    bof_error_t (*get_post_revision_file)(void *ctx,
                                          const bof_post_ref_t *post,
                                          int rev, char *path, size_t sz);
    bof_error_t (*list_post_revisions)(
        void *ctx, const bof_bbs_list_post_revisions_t *req,
        bof_bbs_list_post_revisions_response_t *out);
    bof_error_t (*list_archived_posts)(
        void *ctx, const bof_bbs_list_archived_posts_t *req,
        bof_bbs_list_archived_posts_response_t *out);

    /* Communities: the board header, and what it cannot say (see bof.h). */
    bof_error_t (*edit_community)(void *ctx, const bof_actor_t *actor,
                                  const bof_edit_community_t *req);
    bof_error_t (*create_community)(void *ctx, const bof_actor_t *actor,
                                    const bof_create_community_t *req,
                                    bof_create_community_response_t *out);
    bof_error_t (*remove_community)(void *ctx, const bof_actor_t *actor,
                                    const bof_remove_community_t *req,
                                    bof_remove_community_response_t *out);
    bof_error_t (*rename_community)(void *ctx, const bof_actor_t *actor,
                                    const bof_bbs_rename_community_t *req);
    bof_error_t (*ban_from_community)(void *ctx, const bof_actor_t *actor,
                                      const bof_ban_from_community_t *req);
    bof_error_t (*merge_communities)(
        void *ctx, const bof_actor_t *actor,
        const bof_bbs_merge_communities_t *req,
        bof_bbs_merge_communities_response_t *out);
    bof_error_t (*rebuild_community)(
        void *ctx, const bof_actor_t *actor,
        const bof_bbs_rebuild_community_t *req,
        bof_bbs_rebuild_community_response_t *out);
    bof_error_t (*create_community_link)(void *ctx, const bof_actor_t *actor,
                                         const bof_bbs_community_link_t *req);
    bof_error_t (*delete_community_link)(void *ctx, const bof_actor_t *actor,
                                         const bof_bbs_community_link_t *req);
    bof_error_t (*remove_community_links)(void *ctx, const bof_actor_t *actor,
                                          int bbs_board_id, int *count);
    /* Whether a write since the last call was refused as its community is
     * locked; forgets it. Optional: such writes then keep their own error. */
    int (*bbs_take_community_locked)(void *ctx);
} bof_community_ops_t;

/* The backend of the files of a classic BBS (.DIR, boards/, the time
 * capsule). It is used when no other was set, unless pttbbs.conf defines
 * BOF_DEFAULT_COMMUNITY as another backend. */
extern const bof_community_ops_t bof_community_files;

/* The backend of nest.svc (bof/nest/): nest.svc keeps the posts and
 * comments, and the files of the board are a cache of it, written with the
 * files backend (bof_fs.h), so that reading needs no IPC. */
extern const bof_community_ops_t bof_community_nest;

/* Where the nest.svc backend finds nest.svc (a unix socket); NULL: its
 * usual place in BBSHOME/run. For tests. */
void bof_nest_set_socket(const char *path);

/* Sets the backend of the communities, with the context its operations
 * get; NULL: the default one (BOF_DEFAULT_COMMUNITY, or the files backend)
 * again, when something is called. */
void bof_community_set(const bof_community_ops_t *ops, void *ctx);

/* As bof_community_set(NULL, NULL). */
void bof_community_reset(void);

/* The mailboxes (private messages) have backends of their own, chosen
 * apart from that of the boards: the files of the mailbox (home/<c>/<id>/
 * .DIR, M.*) alone, or mailbox.svc with them as its cache (CONFIG_MAILBOX).
 * The operations are the calls of bof.h of the same names, after the API
 * checked the mail named and resolved the request (recipient as
 * registered; bbs_owner, bbs_creator and bbs_recipient set). The files of a
 * mailbox are read either way. */
typedef struct bof_mailbox_ops_t {
    const char *name;

    bof_error_t (*create_private_message)(
        void *ctx, const bof_actor_t *actor,
        const bof_create_private_message_t *req, bof_private_message_t *out);
    bof_error_t (*edit_private_message)(void *ctx, const bof_actor_t *actor,
                                        const bof_edit_private_message_t *req);
    bof_error_t (*mark_private_message_as_read)(
        void *ctx, const bof_actor_t *actor,
        const bof_private_message_ref_t *pm, int read);
    bof_error_t (*mark_all_private_messages_as_read)(
        void *ctx, const bof_actor_t *actor, const char *mailbox);
    bof_error_t (*set_private_message_modes)(
        void *ctx, const bof_actor_t *actor,
        const bof_private_message_ref_t *pm, uint16_t set, uint16_t clear,
        struct fileheader_t *bbs_header);
    bof_error_t (*delete_private_message)(void *ctx, const bof_actor_t *actor,
                                          const bof_private_message_ref_t *pm,
                                          int deleted);
    bof_error_t (*delete_private_messages)(
        void *ctx, const bof_actor_t *actor, const char *mailbox,
        uint16_t bbs_keep_modes,
        int (*bbs_selected)(const struct fileheader_t *fh, int index,
                            void *sctx),
        void (*bbs_removed)(const struct fileheader_t *fh, void *sctx),
        void *sctx, int *deleted);
    bof_error_t (*get_private_messages)(void *ctx,
                                        const bof_get_private_messages_t *req,
                                        bof_private_message_t *out,
                                        int *count, int *total);
    bof_error_t (*get_mailbox_counts)(void *ctx, const char *mailbox,
                                      int *mails, int *unread, int *trash);
    bof_error_t (*get_private_message_file)(
        void *ctx, const bof_private_message_ref_t *pm, const char *path);
    /* Optional: a file of the backend's own to read; else the API finds
     * the file in the home, or a copy. */
    bof_error_t (*private_message_path)(void *ctx,
                                        const bof_private_message_ref_t *pm,
                                        char *path, size_t sz, int *shared);
    bof_error_t (*rebuild_mailbox)(void *ctx, const bof_actor_t *actor,
                                   const char *mailbox);
    /* Optional: what the backend keeps of a mailbox apart from the home,
     * following its account (bof_bbs_purge_person() and friends; home_dir
     * is the purged home, a full path). Failures are noted in usies. */
    bof_error_t (*purge_mailbox)(void *ctx, const char *mailbox,
                                 const char *home_dir);
    bof_error_t (*rename_mailbox)(void *ctx, const char *from, const char *to);
    bof_error_t (*restore_mailbox)(void *ctx, const char *mailbox);
} bof_mailbox_ops_t;

/* The files of the mailbox (bof/fs/mail.c), with the time capsule of the
 * mailbox as its trash. */
extern const bof_mailbox_ops_t bof_mailbox_files;

/* mailbox.svc (bof/mailbox/, include/mailbox.h), which alone writes the
 * files of the mailbox, as its cache. */
extern const bof_mailbox_ops_t bof_mailbox_svc;

/* Sets the backend of the mailboxes; NULL: the default one again
 * (bof_mailbox_svc with CONFIG_MAILBOX, else bof_mailbox_files). */
void bof_mailbox_set(const bof_mailbox_ops_t *ops, void *ctx);

/* The operations of a backend of the accounts: the changes of
 * bof_bbs_set_perms() and the like, of the same names. Each gets the live
 * account resolved (person.svc goes by its id). */
typedef struct bof_person_ops_t {
    const char *name;
    bof_error_t (*set_perms)(void *ctx, const struct bof_person_t *p, uint32_t set,
                             uint32_t clear, const char *reason,
                             uint32_t *after);
    bof_error_t (*set_roles)(void *ctx, const struct bof_person_t *p, uint32_t set,
                             uint32_t clear, uint32_t *after);
    bof_error_t (*set_2fa)(void *ctx, const struct bof_person_t *p, uint8_t mode);
    bof_error_t (*set_registration)(void *ctx, const struct bof_person_t *p,
                                    const bof_bbs_set_registration_t *req,
                                    uint32_t *level_after);
    bof_error_t (*save_settings)(void *ctx, const struct bof_person_t *p,
                                 const bof_bbs_save_settings_t *req);
    bof_error_t (*adjust)(void *ctx, const struct bof_person_t *p, const bof_bbs_adjust_t *req,
                          bof_bbs_counters_t *out);
    bof_error_t (*get_counters)(void *ctx, const struct bof_person_t *p, bof_bbs_counters_t *out);
    bof_error_t (*set_password)(void *ctx, const struct bof_person_t *p, const char *userid,
                                const char *fhash, const char *bhash);
    bof_error_t (*rename_account)(void *ctx, const struct bof_person_t *p, const char *from,
                                  const char *to, unsigned flags);
    bof_error_t (*register_account)(void *ctx, const struct userec_t *u,
                                    const char *ip, int *person_id);
    bof_error_t (*enable_2fa)(void *ctx, const struct bof_person_t *p, const char *userid,
                              const bof_bbs_enable_2fa_t *req);
    bof_error_t (*verify_2fa)(void *ctx, const struct bof_person_t *p, const char *userid,
                              const char *code);
    bof_error_t (*restore_account)(void *ctx, const struct bof_person_t *p,
                                   const struct userec_t *backup);
    bof_error_t (*transfer)(void *ctx, const struct bof_person_t *from,
                            const struct bof_person_t *to, int count,
                            const bof_bbs_transfer_t *req, int64_t *before,
                            int64_t *after);
    bof_error_t (*blocks)(void *ctx, bof_person_id_t person_id,
                          char names[][16], int max, int *count);
    bof_error_t (*block)(void *ctx, bof_person_id_t person_id,
                         bof_person_id_t target_id, int block);
} bof_person_ops_t;

/* person.svc (bof/person/). */
extern const bof_person_ops_t bof_person_svc;

/* Sets the backend of the accounts (tests); NULL: bof_person_svc again. */
void bof_person_set(const bof_person_ops_t *ops, void *ctx);

/* Where bof finds accounts for persons (bof_get_person(),
 * bof_bbs_resolve_person()): the person ID of a userid (0: none) and the
 * record of a person ID (0 if read). By default the person SHM and
 * person.svc. */
struct userec_t;
typedef struct bof_accounts_ops_t {
    int (*search)(const char *userid);
    int (*query)(int person_id, struct userec_t *out);
} bof_accounts_ops_t;

/* Sets where accounts are found; NULL: the default again. */
void bof_accounts_set(const bof_accounts_ops_t *ops);

#ifdef __cplusplus
}
#endif

#endif /* INCLUDE_BOF_STORAGE_H */
