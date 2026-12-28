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
#include "bof_util.h"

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
    /* BBS: get_posts and get_post read the lists of the files (.DIR), so
     * the BBS may read their records itself (bof_bbs_lists_files()). */
    int bbs_lists_files;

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
        void *ctx, const bof_list_post_revisions_t *req,
        bof_list_post_revisions_response_t *out);
    bof_error_t (*get_archive_years)(void *ctx, const char *community,
                                     bof_bbs_archive_year_t *years,
                                     int limit, int *count);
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
    /* Until when username is banned from community (0: it is not), for sites
     * whose files do not say it (bof_site.h). Optional. */
    bof_error_t (*bbs_get_ban_expires)(void *ctx, const char *community,
                                       const char *username, int64_t *expires);
    /* Whether a write since the last call was refused as its community is
     * locked; forgets it. Optional: such writes then keep their own error. */
    int (*bbs_take_community_locked)(void *ctx);
} bof_community_ops_t;

/* The backend of the files of a classic BBS (.DIR, boards/, the time
 * capsule), for sites without nest.svc. */
extern const bof_community_ops_t bof_community_files;

/* The files of the boards as nest.svc's backend keeps them, its cache: the
 * files as a backend, and what changes single records. The lists (dir) are
 * .DIR files, whose records count from 1. */
typedef struct bof_files_ops_t {
    const bof_community_ops_t *community;

    /* Gives an open list to close(), or -1; then its records in turn (1, or
     * 0 at the end). */
    int (*open_list)(const char *dir);
    int (*next_record)(int fd, bof_post_t *fh);
    /* The record at index: 1, or 0 or less if there is none. */
    int (*read_record)(const char *dir, int index, bof_post_t *fh);
    /* The index of the record of the post named file, or 0 or less. */
    int (*find_record)(const char *dir, const char *file,
                       bof_post_t *fh);
    /* These return 0, or not 0 if the record at index is not that post. What
     * a record has beyond bof_post_t stays. */
    int (*update_record)(const char *dir, int index, const char *file,
                         void (*change)(bof_post_t *fh,
                                        const void *ctx),
                         const void *ctx, bof_post_t *out);
    int (*replace_record)(const char *dir, const bof_post_t *from,
                          const bof_post_t *to, int index);
    int (*drop_record)(const char *dir, const bof_post_t *fh,
                         int index);
    int (*tombstone)(const char *dir, int index,
                     const bof_post_t *fh, const char *title,
                     const char *deleter);
    /* Where they are (path has PATHLEN bytes): the list of a community, and a
     * post of a list; the list of a mailbox, and a mail of it. */
    void (*list_path)(char *path, const char *community);
    void (*post_path)(char *path, const char *dir, const char *file);
    void (*mailbox_path)(char *path, const char *userid);
    void (*mail_path)(char *path, const char *userid, const char *file);
    /* The file of a post (or a mail), by its name in the list dir: 1 with its
     * size and time (each may be NULL), or 0 if there is none; to remove it;
     * and to have a copy at path, which the next call replaces: 0 or -1. */
    int (*stat_post)(const char *dir, const char *file, int64_t *size,
                     int64_t *updated_at);
    void (*drop_post)(const char *dir, const char *file);
    int (*copy_post)(const char *dir, const char *file, char *path);
    /* Moves it out of the way, 0 or -1; then that goes back, or is removed. */
    int (*set_aside)(const char *dir, const char *file);
    void (*end_aside)(const char *dir, const char *file, int put_back);
    int (*has_list)(const char *dir);
    /* Texts at the paths that callers give and get: read_text() is to free()
     * and NULL if it cannot be, or is larger than max (0: any). work_path()
     * is of this process, for a service to write what is about dir. */
    char *(*read_text)(const char *path, size_t max, size_t *len);
    int (*write_text)(const char *path, const char *text, size_t len);
    int (*append_text)(const char *path, const char *utf8_fmt, ...)
        GCC_CHECK_FORMAT(2, 3);
    void (*drop_text)(const char *path);
    void (*work_path)(char *path, const char *dir);
    /* Whether dir is a list of community (NULL: of any), by its name alone;
     * and whether file is the name that deleted posts have. */
    int (*is_list_of)(const char *dir, const char *community);
    int (*is_tombstone)(const char *file);
    /* The others are those of files.h and fs.h. */
    int (*prune)(const char *dir, uint16_t keep_modes, int keep_records,
                 int durable,
                 int (*selected)(const bof_post_t *fh, int index,
                                 void *ctx),
                 void (*removed)(const bof_post_t *fh, void *ctx),
                 void *ctx, const char *deleter);
    int (*put_back_record)(const char *dir, const bof_post_t *fh);
    /* The list of the archive (bof_bbs_get_archive_years()) where file is,
     * by its name; whether dir is one; and what leaves a record there in
     * place of that of a deleted post, with its name (title NULL: as
     * tombstone()). */
    int (*archive_path)(char *path, const char *community, const char *file);
    int (*is_archive)(const char *dir);
    int (*retire_record)(const char *dir, int index, const bof_post_t *fh,
                         const char *title, const char *deleter);
    bof_error_t (*hide_record)(const bof_post_ref_t *post, int hidden,
                               bof_post_response_t *out);
    /* Names a new post, whose empty file takes the name. */
    bof_error_t (*name_post)(const char *community, bof_post_t *fh);
} bof_files_ops_t;

/* The backends that the site registers, as it links with bof: defined next
 * to its files backend, so that no program goes without. */
typedef struct bof_site_t {
    const bof_community_ops_t *community;  /* NULL: bof_community_nest */
    const struct bof_mailbox_ops_t *mailbox;  /* NULL: bof_mailbox_svc */
    const bof_files_ops_t *files;          /* the cache of nest.svc's */
    const struct bof_site_ops_t *ops;     /* NULL: bof's own (bof_site.h) */
} bof_site_t;
extern const bof_site_t bof_site;

/* The backend of nest.svc (bof/backend/nest.c): nest.svc keeps the posts and
 * comments, and the files of the board are a cache of it, written with
 * bof_site.files, so that reading needs no IPC. */
extern const bof_community_ops_t bof_community_nest;

/* Where the nest.svc backend finds nest.svc (a unix socket); NULL: its
 * usual place in BBSHOME/run. For tests. */
void bof_nest_set_socket(const char *path);

/* Sets the backend of the communities, with the context its operations
 * get; NULL: that of bof_site again, when something is called. */
void bof_community_set(const bof_community_ops_t *ops, void *ctx);

/* As bof_community_set(NULL, NULL). */
void bof_community_reset(void);

/* Whether the list dir of community is one the BBS may read as it is
 * (bof_files_get_posts()). */
int bof_bbs_lists_files(const char *community, const char *dir);

/* What the backends share (bof/post_text.c, bof/modlog.c). */

/* snprintf() with a format of bof_strings.h, all of whose arguments are
 * strings (tests/test_modlog.c checks them). Returns buf. */
char *bof_format_text(char *buf, size_t sz, const char *fmt, ...);

/* The text of a new post made from its body alone, in UTF-8, as the editor of
 * the BBS writes posts: the header (bof_bbs_format_post_header()), a blank
 * line, the body, and the origin line after "--"; to free(), or NULL. */
char *bof_format_post_text(const char *author, const char *nickname,
                           const char *community, const char *title,
                           int64_t when, const char *body, const char *from);

/* The site signature of a new post into buf: the origin line (if from)
 * and the line of its web address (if url), each ending with a newline;
 * "" if neither. Returns the length, or -1 if it does not fit. */
int bof_bbs_format_site_sig(char *buf, size_t sz, const char *from,
                            const char *url);

/* Formats the line of a comment of type (RECTYPE_*) by author saying
 * content (padded to width) followed by tail (e.g. where from and when),
 * as it is written into the file of the post. */
void bof_format_comment_line(char *buf, size_t szbuf, int type,
                              const char *author, int width,
                              const char *content, const char *tail);

/* What a backend may ask of bof (bof/mail.c, bof/storage.c). */

static inline const char *
bof_actor_name(const bof_actor_t *actor)
{
    return (actor && actor->name) ? actor->name : "";
}
/* The record of a mail in the .DIR of its mailbox (dir): at pm->bbs_index if
 * still there, else by its file name. Returns its index, or 0. */
int bof_find_mail_record(const bof_private_message_ref_t *pm, char *dir,
                         size_t dirsz, bof_post_t *fh);

/* Whether the post is hidden as its list has it now (storage.c). */
int bof_post_hidden_now(const bof_post_ref_t *post);

/* The record in the audit modlog of an edit of the public one by actor, to
 * free(). */
char *bof_modlog_edit_record(const bof_actor_t *actor);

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
        bof_post_t *bbs_header);
    bof_error_t (*delete_private_message)(void *ctx, const bof_actor_t *actor,
                                          const bof_private_message_ref_t *pm,
                                          int deleted);
    bof_error_t (*delete_private_messages)(
        void *ctx, const bof_actor_t *actor, const char *mailbox,
        uint16_t bbs_keep_modes,
        int (*bbs_selected)(const bof_post_t *fh, int index,
                            void *sctx),
        void (*bbs_removed)(const bof_post_t *fh, void *sctx),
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
     * following its account (bof_purge_person() and friends; home_dir
     * is the purged home, a full path). Failures are noted in usies. */
    bof_error_t (*purge_mailbox)(void *ctx, const char *mailbox,
                                 const char *home_dir);
    bof_error_t (*rename_mailbox)(void *ctx, const char *from, const char *to);
    bof_error_t (*restore_mailbox)(void *ctx, const char *mailbox);
} bof_mailbox_ops_t;

/* The files of the mailbox (site/adapter/fs/mail.c), with the time capsule of
 * the mailbox as its trash. */
extern const bof_mailbox_ops_t bof_mailbox_files;

/* mailbox.svc (bof/backend/mailbox.c, mailbox.h), which alone writes the
 * files of the mailbox, as its cache. */
extern const bof_mailbox_ops_t bof_mailbox_svc;

/* Sets the backend of the mailboxes; NULL: the default one again
 * (that of bof_site). */
void bof_mailbox_set(const bof_mailbox_ops_t *ops, void *ctx);

/* The operations of a backend of the accounts: the changes of
 * bof_bbs_set_roles() and the like, of the same names. Each gets the live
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
                                    uint32_t set, uint32_t clear,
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
    bof_error_t (*register_account)(void *ctx, const bof_bbs_account_t *a,
                                    const char *ip, int *person_id);
    bof_error_t (*enable_2fa)(void *ctx, const struct bof_person_t *p, const char *userid,
                              const bof_bbs_enable_2fa_t *req);
    bof_error_t (*verify_2fa)(void *ctx, const struct bof_person_t *p, const char *userid,
                              const char *code);
    bof_error_t (*restore_account)(void *ctx, const struct bof_person_t *p,
                                   const bof_bbs_account_t *backup);
    bof_error_t (*transfer)(void *ctx, const struct bof_person_t *from,
                            const struct bof_person_t *to, int count,
                            const bof_bbs_transfer_t *req, int64_t *before,
                            int64_t *after);
    bof_error_t (*blocks)(void *ctx, bof_person_id_t person_id,
                          char names[][16], int max, int *count);
    bof_error_t (*block)(void *ctx, bof_person_id_t person_id,
                         bof_person_id_t target_id, int block);
} bof_person_ops_t;

/* person.svc (bof/backend/person.c). */
extern const bof_person_ops_t bof_person_svc;

/* Sets the backend of the accounts (tests); NULL: bof_person_svc again. */
void bof_person_set(const bof_person_ops_t *ops, void *ctx);

/* For the site: changes the permissions of an account by its bits, for an
 * actor who has ability. The site must know which one the bits need. */
bof_error_t bof_bbs_change_perms(const bof_actor_t *actor,
                                 const bof_person_ref_t *person,
                                 bof_ability_t ability, uint32_t set,
                                 uint32_t clear, const char *reason,
                                 uint32_t *after);

/* The person ID of p, what the utmp, friend.svc and the moderators of
 * boards know it by; 0 if none. Callers that fill only bbs_local_user
 * (mbbsd once did) still name the account by its low 32 bits. */
static inline uint32_t
bof_person_key(const bof_person_t *p)
{
    if (!p)
        return 0;
    if (p->id > 0)
        return (uint32_t)p->id;
    return (uint32_t)(p->bbs_local_user & 0xffffffffu);
}

/* Where bof finds accounts for persons (bof_get_person(),
 * bof_bbs_resolve_person()): the person ID of a userid (0: none) and the
 * record of a person ID (0 if read). By default the person SHM and
 * person.svc. */
typedef struct bof_accounts_ops_t {
    int (*search)(const char *userid);
    int (*query)(int person_id, bof_bbs_account_t *out);
} bof_accounts_ops_t;

/* Sets where accounts are found; NULL: the default again. */
void bof_accounts_set(const bof_accounts_ops_t *ops);

#ifdef __cplusplus
}
#endif

#endif /* INCLUDE_BOF_STORAGE_H */
