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

#endif
