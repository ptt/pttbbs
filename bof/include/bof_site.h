/*
 * bof_site.h - what bof calls of the BBS that links it.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 * bof knows no path, cache or record file of the BBS. What it cannot do
 * without are functions to link: whoever links libbof defines them (of
 * pttbbs, common/bbs/, and the variables in mbbsd/var.c), as well as the
 * texts (bof_strings.h) and bof_site (bof_storage.h).
 *
 * What a BBS may leave to bof is a table, bof_site.ops: bof says what it
 * wants, the BBS decides where that is. For what the table does not have
 * (NULL), bof does as told at each member below. A provider that fails is an
 * error, never a reason for that.
 */

#ifndef INCLUDE_BOF_SITE_H
#define INCLUDE_BOF_SITE_H

#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <time.h>

#include "bof.h"
#include "bof_const.h"
#include "bof_util.h"

/* Attaches the memory that the BBS shares, before bof is used (gateway.c):
 * 0, or -1 if the BBS is not running. */
int bof_site_attach(void);

/* What the records of the BBS have room for, in bytes of its encoding, without
 * the NUL. The buffers of bof are larger: check before a text goes there. */
typedef struct bof_site_limits_t {
    int actor_name_max_length;          /* Lemmy: persons and communities */
    int max_post_title_length;          /* Discourse, of its topics */
    int bbs_community_title_max_length;
    int bbs_post_file_max_length;
    int bbs_email_max_length;
} bof_site_limits_t;
extern const bof_site_limits_t bof_site_limits;

/* How titles of replies and crossposts start. */
extern char * const str_reply;
extern char * const str_forward;

/* Names: whether one may be of an account or of a board, and of a board
 * that is already there. */
int is_validuserid(const char *id);
bool is_valid_brdname(const char *brdname);
bool is_valid_existing_brdname(const char *brdname);
/* The title without its reply and crosspost prefixes; *ptype: which. */
const char *subject_ex(const char *title, int *ptype);

/* Temporary files of this process (buf has PATHLEN bytes, as every path here);
 * whether path is of one. */
const char *scratch_dir(void);
void scratch_path(char *buf, size_t sz, const char *name);
int bof_site_is_scratch(const char *path);

/* Communities (boards), by their places in the board cache (bbs_board_id,
 * from 1): how many places it has (0 if it is not attached), the place of a
 * name (0: none), also by its Lemmy name (lowercase), and the community at a
 * place: 1, or 0 if there is none. With access_only, only what the rules of
 * reading look at is set (nsfw to bbs_level, moderators, bbs_group_id), for
 * the lists of boards. */
struct bof_community_t;
int bof_site_communities(void);
int bof_site_find_community(const char *name);
int bof_site_find_lemmy_community(const char *name);
int bof_site_get_community(int id, struct bof_community_t *out,
                           int access_only);
/* When it had its last post (0: not known), and how many are in it now. */
int64_t bof_site_last_post_at(int id);
int bof_site_users_in(int id);
/* Whether the post named file is pinned in it, with how many are in *count;
 * and to pin the post (at index of the list) or not. */
int bof_site_is_pinned(int id, const char *file, int *count);
void bof_site_pin_post(int id, const char *file, int index, int pinned);
/* What the cache has of a board: posts, the time of its last post, its
 * permissions, and who may read it if it is hidden. */
void touchbpostnum(int bid, int delta);
void board_set_lastposttime(int bid, time_t t);
void board_touch_perm(int bid, time_t now_time);
void hbflreload(int bid);
/* A number that changes as the readers of any hidden board do. */
int get_hbfl_generation(void);
int bump_hbfl_generation(void);

/* Accounts, by person ID. searchuser() and get_user_firstlogin() give that
 * of a name, or 0 (the latter also -1); rightid is the name as its owner
 * spells it. bof_site_get_account(): 0, or -1; bof_site_find_account(): the
 * person ID of the account named name, or -1. */
struct bof_bbs_account_t;
int searchuser(const char *userid, char *rightid);
int bof_site_get_account(int id, struct bof_bbs_account_t *out);
int bof_site_find_account(const char *name, struct bof_bbs_account_t *out);
/* Whether plain (wiped) is the password of the hashes fhash and bhash; and to
 * make them. */
#define BOF_SITE_FHASH_SIZE 16
#define BOF_SITE_BHASH_SIZE 72
int bof_site_check_password(const char *fhash, const char *bhash, char *plain);
void bof_site_hash_password(const char *plain, char fhash[BOF_SITE_FHASH_SIZE],
                            char bhash[BOF_SITE_BHASH_SIZE]);
int get_user_firstlogin(const char *userid, uint32_t *out_firstlogin);
void log_account_event(const char *action, int id,
                       const struct bof_bbs_account_t *a, const char *from);

/* The line of an account in a list of users (e.g. who sees a board). */
void userlist_format(char *buf, size_t sz, const char *userid,
                     uint32_t firstlogin, const char *desc);

/* The posts of a list (or the mails of a mailbox) on disk, by index from 1.
 * How many it has; bof_site_read_posts() reads number of them from index:
 * how many it did, or -1. With fd (-1 at first), the list is left open there
 * for the next call. bof_site_find_post() gives the index of the post named
 * file, or 0; what it says of it in *out (may be NULL). */
struct bof_post_t;
int bof_site_count_posts(const char *list);
int bof_site_read_posts(const char *list, struct bof_post_t *out, int index,
                        int number, int *fd);
int bof_site_find_post(const char *list, const char *file,
                       struct bof_post_t *out);

/* The rest is of bof.svc (service/bof/) alone; programs that link only libbof
 * need not have them. */
const char *subject(const char *title);
/* The cache: the boards in order, the posts of a board, and that what was
 * found by a search in it is old. */
int purge_user_account(int id, const char *userid, const char *action_tag,
                       uint32_t by, const char *reason);
/* The process of the (first) session of a person, or 0. */
pid_t bof_site_session_pid(uint32_t person);
int mail_internet(const char *fpath, const char *title, const char *rcpt,
                  const char *from);

/* ------------------------------------------------------------------------
 * What a BBS may provide (bof_site.ops)
 * ------------------------------------------------------------------------ */

/* Long text fields of a community, post tag, or the site, not read with
 * bof_community_t: X(id, name, scope, type). The site decides where each
 * lives; what it does not keep goes to stash.svc. Names never change and
 * identity is (scope, name). siteapi/fields.go has the same for Go. */
#define BOF_FIELDS(X) \
    X(SIDEBAR, sidebar, COMMUNITY, TEXT)           /* shown on entering it */ \
    X(SUBMIT_TEXT, submit_text, COMMUNITY, TEXT)   /* shown before posting */ \
    X(POST_TAGS, post_tags, COMMUNITY, LIST) \
    X(TOPIC_TEMPLATE, topic_template, POST_TAG, TEXT) /* what posts start as */ \
    X(ALLOWED_USERS, allowed_users, COMMUNITY, USERS) /* see a hidden one */ \
    X(POLL_ALLOWED_USERS, poll_allowed_users, COMMUNITY, USERS) \
    X(BBS_MODLOG_TEXT, bbs_modlog_text, COMMUNITY, TEXT) /* moderators edit it */ \
    X(REGISTRATION_MODE, registration_mode, SITE, TEXT)  /* open, closed */ \
    X(RESERVED_USERNAMES, reserved_usernames, SITE, LIST)

typedef enum {
    BOF_SCOPE_SITE,
    BOF_SCOPE_COMMUNITY,
    BOF_SCOPE_POST_TAG,         /* one for each tag: <name>.<index>, from 0 */
} bof_scope_t;

typedef enum {
    BOF_FIELD_TEXT,
    BOF_FIELD_LIST,             /* one in a line */
    BOF_FIELD_USERS,            /* a list by userlist_format() */
} bof_field_type_t;

typedef enum {
#define X(id, name, scope, type) BOF_FIELD_##scope##_##id,
    BOF_FIELDS(X)
#undef X
    BOF_NUM_FIELDS
} bof_field_t;

/* Which field: community is NULL for the site, index 0 but for a post tag. */
typedef struct bof_field_key_t {
    bof_field_t field;
    const char *community;
    int index;
} bof_field_key_t;

enum {
    BOF_SITE_FAILED = -1,
    BOF_SITE_NOT_KEPT = -2,     /* the BBS does not keep it */
};

/* Logs that are only appended to. */
typedef enum {
    BOF_LOG_MODLOG,             /* of a community; public and audit records */
    BOF_LOG_USER_HISTORY,       /* what became of accounts */
    BOF_LOG_BBS_MODERATOR_REMOVED,
    BOF_NUM_LOGS
} bof_log_t;

/* What a community is for. */
typedef enum {
    BOF_ROLE_ALL_POSTS,         /* lists those of the open communities */
    BOF_ROLE_NEW_PERSONS_POSTS,
    BOF_ROLE_UNANONYMOUS_POSTS, /* with who wrote the anonymous ones */
    BOF_ROLE_SYSOP,             /* anyone may write to the sysops */
    BOF_ROLE_TEST,
    BOF_NUM_ROLES
} bof_role_t;

typedef struct bof_site_ops_t {
    /* Long text fields; all three or none. Texts are in STORAGE encoding; each
     * returns 1, 0 if none, or an error above. Defaults go to stash.svc. */
    int (*get_field)(const bof_field_key_t *key, char **text);
    int (*set_field)(const bof_field_key_t *key, const char *text);
    int (*field_updated_at)(const bof_field_key_t *key, int64_t *updated_at);

    /* Appends text, and for the modlog audit_text (either may be NULL):
     * 0 or -1. By default nowhere (nest.svc has a modlog of its own). */
    int (*append_log)(bof_log_t log, const char *community, const char *text,
                      const char *audit_text);

    /* Whether a community has the role, and the name of the one that has it.
     * By default none. */
    int (*has_role)(const char *community, bof_role_t role);
    const char *(*community_of_role)(bof_role_t role);

    /* Whether the BBS needs the name for itself. By default none. */
    int (*is_system_username)(const char *username);

    /* Until when (Unix time) username is banned from community; 0 if it is
     * not, or -1. By default nest.svc is asked, if it is the backend (else
     * nobody is). */
    int64_t (*ban_expires)(const char *username, const char *community);

    /* The files of an account (paths relative to BBSHOME, "": none). By
     * default an account has none, and what the services keep of one deleted
     * stays there.
     * create: makes a place for them, if there is none. purge: takes away
     * those left by an account that is gone, if any; archive gets where they
     * are then; 0 or -1. purged: where those of an account just deleted are. */
    void (*create_person_files)(const char *username);
    int (*purge_person_files)(const char *username, char *archive, size_t sz);
    void (*purged_person_files)(const char *username, char *archive,
                                size_t sz);
    /* Where the mail folder goes in archive, with nothing there yet; and
     * where it is, after the BBS put the files back: 1, or 0 if none. */
    void (*archived_mail_folder)(const char *archive, char *path, size_t sz);
    int (*restored_mail_folder)(const char *username, char *path, size_t sz);

    /* The rules: as bof_can(), but neither why nor what actor and target point
     * to is NULL. One that it does not know it denies. By default those
     * of bof/policy.c: admins, moderators and bans. */
    bof_error_t (*can)(const bof_actor_t *actor, bof_ability_t ability,
                       const bof_target_t *target, bof_denial_t *why);
    /* Whether an account is an admin, as Lemmy's. By default none is. */
    int (*is_admin)(const struct bof_bbs_account_t *account);
    /* What action changes of the permissions of an account (for a community,
     * NULL if not about one): 1, or 0 if it has none of it, the default. */
    int (*person_action)(bof_person_action_t action,
                         const struct bof_community_t *community,
                         uint32_t *set, uint32_t *clear);
    /* Changes permissions by its bits, for the user interfaces that show them
     * as they are, if actor may. By default bbs_storage_not_supported. */
    bof_error_t (*set_perms)(const bof_actor_t *actor,
                             const bof_bbs_set_perms_t *req, uint32_t *after);
    /* bof_bbs_is_open(): by default, if it is not hidden. */
    int (*is_open)(const struct bof_community_t *community);
    /* bof_bbs_mod_role(): by default a moderator, a sysop, or of the staff. */
    const char *(*mod_role)(const bof_person_t *person,
                            const struct bof_community_t *community);
    /* What the author got for post, to take back when it goes; 0 if none. By
     * default none. */
    int (*post_earnings)(const struct bof_community_t *community,
                         const struct bof_post_t *post);
    /* Per-attr board settings table of the site; NULL: none. */
    const bof_bbs_setting_t *(*bbs_settings)(size_t *count);
} bof_site_ops_t;

/* Has bof use ops; NULL: those of bof_site again. For who has another way to
 * some of them (bof.svc, to the rules), and tests. */
void bof_site_set(const bof_site_ops_t *ops);

/* What bof calls: the table, or else the default (bof/site_default.c). */
bof_error_t bof_get_field(bof_field_t field, const char *community, int index,
                          char **text);                 /* NULL: none */
bof_error_t bof_set_field(bof_field_t field, const char *community, int index,
                          const char *text, int *changed);
bof_error_t bof_field_updated_at(bof_field_t field, const char *community,
                                 int index, int64_t *updated_at); /* 0: none */
const char *bof_field_name(bof_field_t field);
/* The field of scope, name and type, or -1. */
int bof_find_field(bof_scope_t scope, const char *name, bof_field_type_t type);
int bof_site_append_log(bof_log_t log, const char *community,
                        const char *text, const char *audit_text);
int bof_site_has_role(const char *community, bof_role_t role);
const char *bof_site_community_of_role(bof_role_t role);
int bof_site_is_system_username(const char *username);
int64_t bof_site_ban_expires(const char *username, const char *community);
void bof_site_create_person_files(const char *username);
int bof_site_purge_person_files(const char *username, char *archive,
                                size_t sz);
void bof_site_purged_person_files(const char *username, char *archive,
                                  size_t sz);
void bof_site_archived_mail_folder(const char *archive, char *path,
                                   size_t sz);
int bof_site_restored_mail_folder(const char *username, char *path,
                                  size_t sz);
int bof_site_is_admin(const struct bof_bbs_account_t *account);
int bof_site_person_action(bof_person_action_t action,
                           const struct bof_community_t *community,
                           uint32_t *set, uint32_t *clear);
bof_error_t bof_site_set_perms(const bof_actor_t *actor,
                               const bof_bbs_set_perms_t *req, uint32_t *after);
int bof_site_post_earnings(const struct bof_community_t *community,
                           const struct bof_post_t *post);
const bof_bbs_setting_t *bof_site_bbs_settings(size_t *count);

#endif /* INCLUDE_BOF_SITE_H */
