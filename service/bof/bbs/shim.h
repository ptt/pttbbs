/*
 * shim.h - libbof for the Go side of bof.svc, in plain types, so that cgo
 * never sees the headers of the BBS.
 *
 * Texts are UTF-8 (libbof is built with MB_IS_UTF8; the files stay in their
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
int shim_is_moderator(const char *board, const char *user);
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
/* A record "action", with the field "label: value" (label "": none) beside
 * it (beside) or below. */
int shim_modlog(const char *user, const char *from, const char *board,
                const char *action, const char *label, const char *value,
                int beside, const char *reason);

/* regform.c */
int shim_can_review_regform(const char *user);
/* Tells the sessions of person, and keeps rejection ("": removes the one
 * before) for mbbsd to show. */
int shim_regform_decided(const char *person, const char *rejection);

/* mute.c */
int shim_muted_until(const char *person, const char *board, int64_t *until);
/* until 0: no longer. action is for the modlog. */
int shim_set_muted(const char *user, const char *from, const char *board,
                   const char *person, int64_t until, const char *reason,
                   const char *action);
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
/* changes: n times a label, what it was and what it is. */
int shim_modlog_changes(const char *user, const char *from, const char *board,
                        const char *action, const char *reason,
                        char **changes, int n);

/* post.c */
/* A post by its ID, or if that is 0 by its board and file name: without
 * nest.svc posts have no IDs. */
typedef struct shim_key_t {
    int32_t id;
    char board[16];
    char file[32];
} shim_key_t;

typedef struct shim_post_t {
    char board[16];
    char title[256];        /* what the list keeps of it */
    char date[8];
    char owner[16];         /* as shown */
    char author[16];        /* the account that wrote it, "" if it is gone */
    int own, can_moderate, may_post;    /* may_post: a bof_error_t */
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
/* By those who may, as the flow checked. action ("": none) and the change of the title go to the modlog. */
int shim_set_post_title(const char *user, const char *from, const shim_key_t *post,
                        const char *title, const char *action,
                        const char *reason);

typedef struct shim_gone_t {
    char archived[256];     /* the path its content went to, or "" */
    int content_result;     /* DELETE_FILE_CONTENT_* */
} shim_gone_t;

/* title: what stays in the list ("": the default), if it is kept there (keep,
 * or a board with many readers). */
int shim_delete_post(const char *user, const char *from, const shim_key_t *post,
                     shim_gone_t *out);
int shim_remove_post(const char *user, const char *from, const shim_key_t *post,
                     int keep, const char *title, const char *reason,
                     const char *action, const char *action_unarchived,
                     shim_gone_t *out);
/* The board and the file name of the post with an ID. */
int shim_post_key(int32_t post, shim_key_t *out);
/* Many posts of a board, by their file names, but those pinned or marked. */
int shim_remove_posts(const char *user, const char *from, const char *board,
                      char **files, int n, const char *reason,
                      const char *action, const char *audit, int *count);
/* Puts a removed post back from the recycle bin. */
int shim_restore_post(const char *user, const char *from, int32_t post,
                      const char *reason, const char *action,
                      shim_post_t *out);
/* The post no longer earned any money. */
int shim_unpay_post(const char *user, const char *from, int32_t post);
/* Changes the money (all of a debit or, with clamp, what there is) and how
 * many posts a person has, and tells their sessions. */
int shim_pay(const char *person, int64_t money, int posts, int clamp,
             const char *reason);
/* A mail of the system: body, then file as it is. */
int shim_mail_file(const char *person, const char *title, const char *body,
                   const char *file, size_t len);

#endif
