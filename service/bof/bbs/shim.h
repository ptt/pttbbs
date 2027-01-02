/*
 * shim.h - libbof for the Go side of bof.svc, in plain types, so that cgo
 * never sees the headers of the BBS.
 *
 * Texts are UTF-8 (libbof speaks UTF-8; the files stay in their storage
 * encoding). Calls return a bof_error_t, 0 for BOF_OK. They are not
 * thread-safe: the Go side makes one at a time.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#ifndef BOF_SVC_SHIM_H
#define BOF_SVC_SHIM_H

#include <stddef.h>
#include <stdint.h>

/* judge.c: what the rules look at of user, of the board or the post, and of
 * the person that a call is about (those may be NULL); then what they say, for
 * the calls until shim_done(). */
typedef struct shim_key_t shim_key_t;
typedef struct shim_facts_t {
    uint32_t id, perms;         /* 0: there is no such person */
    char name[16];
    int show_nsfw, numlogindays, badpost;
    int64_t published;
    int board;                  /* its place; 0: none */
    int has_post, post_hidden, post_locked, post_deleted;
    char post_creator[64];
    int64_t post_made_at;       /* 0: not known */
    uint32_t to_id, to_perms;   /* 0: none */
} shim_facts_t;

enum { SHIM_NUM_ABILITIES = 40 };       /* as BOF_NUM_ABILITIES */
/* By bof_ability_t: a bof_error_t, and a bof_denial_t. */
typedef struct shim_verdicts_t {
    uint8_t err[SHIM_NUM_ABILITIES], why[SHIM_NUM_ABILITIES];
} shim_verdicts_t;

/* policy.ModRole */
enum { SHIM_ROLE_STAFF, SHIM_ROLE_MODERATOR, SHIM_ROLE_GROUP_LEAD,
       SHIM_ROLE_GROUP_OP, SHIM_ROLE_BOARD_ADMIN, SHIM_ROLE_SYSOP };

void shim_facts(const char *user, const char *board, int board_id,
                const shim_key_t *post, const char *person, shim_facts_t *out);
void shim_judge(const shim_verdicts_t *alone, const shim_verdicts_t *of,
                int role);
void shim_done(void);
/* The names of errors, in their order; "" after the last one. */
const char *shim_error_at(int i);

typedef struct shim_board_t {
    int id;
    char name[16];
    int can_moderate;
    int petition;
    int petition_min_logins, petition_max_badpost;
} shim_board_t;

int shim_open(void);
const char *shim_error_name(int err);
int shim_person(const char *user, uint64_t *id, char *name, size_t sz);
int shim_person_name(uint64_t id, char *name, size_t sz);
/* The board as user, who must be able to read it. */
int shim_board(const char *user, const char *board, shim_board_t *out);
int shim_post_id(const char *board, const char *file, int32_t *id);

/* petition.c */
int shim_check_petition_perm(const char *user, const char *board, char *why,
                             size_t sz);
int shim_create_petition_post(const char *user, const char *from,
                              const char *board, const char *title,
                              const char *body, char *file, size_t sz);
int shim_save_petition_list(const char *user, const char *from, int32_t post,
                            const char *list);
int shim_undo_post(const char *user, const char *from, int32_t post);

/* poll.c */
int shim_check_vote_perm(const char *user, const char *board, int is_private,
                         int64_t registered_before, int min_login_days,
                         char *why, size_t sz);
int shim_create_announcement(const char *user, const char *from,
                             const char *board, const char *title,
                             const char *body, char *file, size_t sz);
int shim_set_npolls(const char *board, int npolls);
typedef enum shim_poll_action_t {
    SHIM_POLL_CREATE, SHIM_POLL_CLOSE, SHIM_POLL_REMOVE, SHIM_POLL_REMOVE_ALL,
} shim_poll_action_t;
/* count: the votes of the poll removed, or how many polls were. */
int shim_modlog_poll(const char *user, const char *from, const char *board,
                     shim_poll_action_t action, const char *title, int count,
                     const char *reason);

/* regform.c */
/* Tells the sessions of person, and keeps rejection ("": removes the one
 * before) for mbbsd to show. */
int shim_regform_decided(const char *person, const char *rejection);

/* account.c */
/* fhash, bhash: of the password. *approved: see bof_bbs_create_account(). */
int shim_create_account(const char *name, const char *from, const char *fhash,
                        const char *bhash, const char *email, int over_18,
                        uint32_t uflag, int *id, int *approved);
int shim_save_profile(int id, const char *nickname, const char *realname,
                      const char *career, const char *address);

/* email.c */
typedef struct shim_contact_t {
    char email[64];
    int may_accept; /* by an email or a phone */
} shim_contact_t;
int shim_contact(const char *user, shim_contact_t *out);
int shim_email_accepts(const char *email, int *accepts);
/* A justify ("": none) also accepts the account. */
int shim_set_contact(const char *user, const char *from, const char *email,
                     const char *justify);
int shim_contact_changed(const char *user, const char *from, const char *tag,
                         const char *old, const char *email);

/* What the content filter is told of who writes. */
typedef struct shim_writer_t {
    char board[16];             /* "": a mail */
    unsigned flags;             /* CONTENT_F_* */
    char title[256];            /* of the post to edit */
} shim_writer_t;

/* content.c: of posts by their ID. */
int shim_create_post(const char *user, const char *from, const char *board,
                     const char *title, const char *body, int markdown,
                     char *file, size_t fsz);
/* user's own; NULL keeps the title or the body. */
int shim_edit_post(const char *user, const char *from, int32_t post,
                   const char *title, const char *body);
int shim_like_post(const char *user, const char *from, int32_t post, int score);
/* Whether user may comment on post, edit the comment at floor (if not 0), or
 * edit post. */
int shim_check_comment(const char *user, int32_t post, int floor,
                       shim_writer_t *out);
int shim_check_edit_post(const char *user, int32_t post, shim_writer_t *out);
/* vote is 0 on sites that keep votes apart (CONFIG_RATING). */
int shim_create_comment(const char *user, const char *from, int32_t post,
                        const char *text, int vote, int *floor);
int shim_edit_comment(const char *user, const char *from, int32_t post,
                      int floor, const char *content);
int shim_delete_comment(const char *user, const char *from, int32_t post,
                        int floor);
/* By moderators. removed 0: puts it back. */
int shim_remove_comment(const char *user, const char *from, int32_t post,
                        int floor, int vote, const char *author,
                        const char *content, int removed, const char *reason);
typedef struct shim_comment_t {
    int floor, vote;
    char author[16], content[1024];
} shim_comment_t;
/* Those at n floors (ascending) that are not gone; out has room for n. */
int shim_comments(const char *user, const shim_key_t *post, const int *floors,
                  int n, shim_comment_t *out, int *count);
/* As shim_comments() gave them; those changed since are left out. */
int shim_remove_comments(const char *user, const char *from,
                         const shim_key_t *post, const shim_comment_t *cs,
                         int n, const char *reason, int *count);

/* settings.c */
typedef struct shim_hashes_t {
    char fhash[32], bhash[64];
} shim_hashes_t;
int shim_password_hashes(const char *user, shim_hashes_t *out);
/* These two wipe plain, and need no BBS. */
int shim_check_password(const shim_hashes_t *h, char *plain);
int shim_hash_password(char *plain, shim_hashes_t *out);
int shim_set_password(const char *user, const char *from, const char *fhash,
                      const char *bhash);
typedef struct shim_totp_t {
    char url[256], secret[17], backup_codes[10][9];
} shim_totp_t;
int shim_generate_totp(const char *user, const char *from, shim_totp_t *out);
int shim_update_totp(const char *user, const char *from, const char *token,
                     int enabled);
int shim_verify_totp(const char *user, const char *from, const char *token);
/* display_name NULL, show_nsfw -1: as it is. */
int shim_save_settings(const char *user, const char *from,
                       const char *display_name, int show_nsfw);
int shim_set_bio(const char *user, const char *bio);
int shim_set_agreement(const char *user, const char *from, int version);
int shim_set_email(const char *user, const char *from, const char *email);
int shim_log_unlocked(const char *user, const char *from);
int shim_check_new_name(const char *name);

/* admin.c */
int shim_set_perms(const char *user, const char *from, const char *person,
                   uint32_t set, uint32_t clear, const char *reason,
                   uint64_t *id, uint32_t *after);
int shim_purge_person(const char *user, const char *from, const char *person,
                      const char *reason);
int shim_remove_person(const char *user, const char *from, const char *person,
                       const char *reason);
int shim_restore_person(const char *user, const char *from, const char *person);
int shim_admin_set_email(const char *user, const char *from, const char *person,
                         const char *email, const char *reason);
int shim_admin_adjust(const char *user, const char *from, const char *person,
                      int set_days, int num_login_days, int set_posts,
                      int num_posts, const char *reason);
int shim_admin_disable_2fa(const char *user, const char *from,
                           const char *person, const char *reason);
int shim_admin_reset_password(const char *user, const char *from,
                              const char *person, const char *fhash,
                              const char *bhash, const char *w0,
                              const char *w1, const char *w2);
int shim_violate_law(const char *user, const char *from, const char *person,
                     const char *reason, int kill_account);
enum { SHIM_MAX_VERIFY_USERS = 64 };
typedef struct shim_verify_user_t {
    uint32_t person_id;
    char userid[16];
    int64_t time;
    int current, deleted;
} shim_verify_user_t;
int shim_verify_search(const char *user, const char *email,
                       shim_verify_user_t *out, int max, int *count,
                       int *blocked);
typedef struct shim_user_search_t {
    uint32_t person_id;
    char userid[16];
    char nickname[64];
    char realname[96];
    char email[64];
    char lasthost[32];
    int num_login_days, num_posts;
    uint32_t perms;
} shim_user_search_t;
/* Looks at a page of the accounts, from *from_id on; then *from_id is where
 * the next starts, 0 after the last. */
int shim_search_users(const char *user, const char *query, int need_approval,
                      uint32_t *from_id, shim_user_search_t *out, int max,
                      int *count);
/* Not a group that has boards. */
int shim_remove_board(const char *user, const char *from, const char *board,
                      const char *reason);
/* Tells user; by_email: the email that proved who it was, "" if none did. */
int shim_password_changed(const char *user, const char *from,
                          const char *by_email);

/* mute.c */
int shim_muted_until(const char *person, const char *board, int64_t *until);
/* until 0: no longer. days, for the modlog: how many, or were left. */
int shim_set_muted(const char *user, const char *from, const char *board,
                   const char *person, int64_t until, const char *reason,
                   int days);
int shim_note_muted(const char *person, const char *line);
int shim_notify(const char *person, const char *title, const char *body);

/* moderators.c */
typedef struct shim_staff_t {
    char board[16];
    char moderators[4][16];
    int nmoderators;
    char notes[64];
} shim_staff_t;

int shim_staff(const char *user, const char *board, shim_staff_t *out);
int shim_set_staff(const char *user, const char *from, const char *board,
                   const uint64_t *persons, int npersons, const char *notes);
int shim_grant_moderator(const char *user, const char *from, const char *board,
                         const char *person, int *granted);
/* What changed of these, before and after. */
int shim_modlog_moderators(const char *user, const char *from,
                           const char *board, const char *was, const char *is,
                           const char *notes_was, const char *notes,
                           const char *reason);

/* community.c */
/* 1, 0, or -1 to leave it as it is; the limits as bof_bbs_edit_settings_t has
 * them. */
typedef struct shim_settings_t {
    int hidden, nsfw, bmcount, comments, comment_edit, rating, downvote, bnote;
    int restricted_post, no_reply, no_self_del, cooldown;
    int comment_show_ip, aligned_comment, cplog, bm_mask_content;
    int fast_comment_pause;
    int petition_limit_logins, petition_limit_badpost;
} shim_settings_t;

/* title, cooldown_reason NULL: as it is. */
int shim_edit_community(const char *user, const char *from, const char *board,
                        const char *title, const char *cooldown_reason,
                        const shim_settings_t *s);
/* In the group of boards at place group_id. */
int shim_create_community(const char *user, const char *from, const char *name,
                          const char *title, const char *bclass, int group_id,
                          int nsfw, int hidden, int is_group);
int shim_rename_community(const char *user, const char *from,
                          const char *board, const char *new_name);
int shim_move_community(const char *user, const char *from, const char *board,
                        int group_id, const char *bclass, const char *title);
int shim_create_community_link(const char *user, const char *from,
                               const char *board, int group_id);
int shim_remove_community_links(const char *user, const char *from,
                                const char *board, int *count);
int shim_rebuild_community(const char *user, const char *from,
                           const char *board, int *in_background);
int shim_merge_communities(const char *user, const char *from,
                           const char *board, const char *source, int *moved,
                           int *collisions);
int shim_set_community_file(const char *user, const char *from,
                            const char *board, const char *field,
                            const char *text);
/* n pairs: a name and its sample, or a person and the note on them. */
int shim_set_post_types(const char *user, const char *from, const char *board,
                        char **types, int n);
int shim_set_community_users(const char *user, const char *from,
                             const char *board, const char *field, char **users,
                             int n);

/* report.c */
typedef struct shim_report_t {
    int32_t id;
    int type;                   /* BOF_REPORT_* */
    int64_t published, updated;
    int resolved, floor;
    char creator[16], resolver[16], board[16], file[64];
    char post_name[80], comment[256], reason[512];  /* as bof_report_t */
} shim_report_t;

/* Of the comment at floor (0: the post), which says comment. */
int shim_create_report(const char *user, const char *from, int32_t post,
                       int floor, const char *comment, const char *reason,
                       shim_report_t *out);
int shim_resolve_report(const char *user, const char *from, const char *board,
                        int type, int32_t id, int resolved,
                        shim_report_t *out);
int shim_feature_post(const char *user, const char *from, int32_t post,
                      int featured);
int shim_lock_post(const char *user, const char *from, int32_t post,
                   int locked);
int shim_hide_post(const char *user, const char *from, int32_t post,
                   int hidden, const char *reason);
/* modes: non names of modes to set, then noff to clear. */
int shim_set_post_modes(const char *user, const char *from, int32_t post,
                        char **modes, int non, int noff);

/* mail.c */
typedef struct shim_mail_t {
    uint64_t id;
    int64_t published;
    char file[64], creator[16], owner[64], title[256];
    int copied;
} shim_mail_t;

/* The sender gets a copy with copy_title, unless it is "". */
int shim_send_mail(const char *user, const char *from, const char *recipient,
                   const char *title, const char *copy_title, const char *body,
                   shim_mail_t *out);
/* A mail to many, a step each. Whether recipient can get one of user: name is
 * as its owner spells it. */
int shim_mail_recipient(const char *user, const char *recipient, char *name,
                        size_t sz);
typedef struct shim_mail_quota_t {
    int exempt, free, fee;      /* mails left today, and of each past them */
    int64_t money;              /* only if n are not free */
} shim_mail_quota_t;
int shim_mail_quota(const char *user, int n, shim_mail_quota_t *out);
int shim_count_mails(const char *user, int n);
/* raw: body has its header already. With same_file the content is that of a
 * mail in same_mailbox, and body is not used. */
int shim_deliver_mail(const char *user, const char *from, const char *recipient,
                      const char *title, const char *body, int raw,
                      const char *same_mailbox, const char *same_file,
                      shim_mail_t *out);
int shim_copy_mail(const char *user, const char *from, const char *title,
                   const char *mailbox, const char *file, shim_mail_t *out);

/* filter.c. For a new post in board, or else a mail. */
int shim_writer(const char *user, const char *from, const char *board,
                shim_writer_t *out);
int shim_report_spam(const char *user, const char *from, const char *board,
                     const char *reporter, const char *text);
/* A fine: until it is paid the person may do little. */
int shim_give_ticket(const char *user, const char *from, const char *reason,
                     const char *memo);

typedef struct shim_forward_t {
    char address[64];           /* "": mails are not forwarded */
    char path[256];
    int temporary;              /* the file at path */
    char sender[16], recipient[16];
    int64_t published;          /* the sender */
    int exempt;                 /* from the limits of activity.svc */
} shim_forward_t;
int shim_find_forward(const char *user, const char *recipient, const char *file,
                      shim_forward_t *out);
/* Needs no BBS, only services that may be slow: not under the lock of the
 * others, but one at a time too. */
void shim_forward(const shim_forward_t *f, const char *from, const char *file,
                  const char *title);
enum { SHIM_MAIL_READ, SHIM_MAIL_DELETED, SHIM_MAIL_ALL_READ };
/* Of the mailbox of user; file is not used for SHIM_MAIL_ALL_READ. */
int shim_change_mail(const char *user, const char *from, const char *file,
                     int what, int on);

/* post.c */
/* A post by its ID, or if that is 0 by its board and file name: without
 * nest.svc posts have no IDs. */
struct shim_key_t {
    int32_t id;
    char board[16];
    char file[32];
};

typedef struct shim_post_t {
    char board[16];
    char title[256];        /* what the list keeps of it */
    char date[8];
    char owner[16];         /* as shown */
    char author[16];        /* the account that wrote it, "" if it is gone */
    int own, can_moderate;
    int may_post, may_delete;           /* bof_error_t */
    int pinned, marked, hidden, petition, anonymous;
    int runs_boards;        /* user, all of them */
    int no_self_delete;     /* on its board */
    int bad_posts;          /* the site has them */
    int read_only;          /* the board */
    int earned;             /* the money its author got for it */
} shim_post_t;

int shim_post(const char *user, const shim_key_t *post, shim_post_t *out);
/* The same without what user may not put in a title. */
int shim_allowed_title(const char *user, const char *board, const char *title,
                       char *out, size_t sz);
/* The file of the post as the BBS shows it, to free(). */
int shim_post_file(const char *user, const shim_key_t *post, char **out, size_t *len);
/* By those who may, as the flow checked. by_mod: the change of the title goes
 * to the modlog. */
int shim_set_post_title(const char *user, const char *from, const shim_key_t *post,
                        const char *title, int by_mod, const char *reason);

typedef struct shim_gone_t {
    char archived[256];     /* the path its content went to, or "" */
    int content_result;     /* DELETE_FILE_CONTENT_* */
} shim_gone_t;

/* title: what stays in the list ("": the default), if it is kept there (keep,
 * or a board with many readers). */
int shim_delete_post(const char *user, const char *from, const shim_key_t *post,
                     shim_gone_t *out);
int shim_remove_post(const char *user, const char *from, const shim_key_t *post,
                     int keep, int badpost, const char *title,
                     const char *reason, shim_gone_t *out);
/* The board and the file name of the post with an ID. */
int shim_post_key(int32_t post, shim_key_t *out);
/* Many posts of a board, by their file names, but those pinned or marked.
 * posts has them, a line each, for the audit record. */
int shim_remove_posts(const char *user, const char *from, const char *board,
                      char **files, int n, const char *reason,
                      const char *posts, int *count);
/* Puts a removed post back from the recycle bin. */
int shim_restore_post(const char *user, const char *from, int32_t post,
                      const char *reason, shim_post_t *out);
/* The post no longer earned any money. */
int shim_unpay_post(const char *user, const char *from, int32_t post);
/* Changes the money (all of a debit or, with clamp, what there is) and how
 * many posts a person has, and tells their sessions. */
int shim_pay(const char *person, int64_t money, int posts, int clamp,
             const char *reason);
/* A mail of the system: body, then file as it is. */
int shim_mail_file(const char *person, const char *title, const char *body,
                   const char *file, size_t len);
/* The same from owner. */
int shim_mail_from(const char *owner, const char *person, const char *title,
                   const char *body, const char *file, size_t len);

#endif
