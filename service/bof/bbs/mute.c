/*
 * mute.c - who may not write in a board (bans, as Lemmy's). See shim.h.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "shim_int.h"

int
shim_muted_until(const char *person, const char *board, int64_t *until)
{
    bof_person_t p;
    bof_community_t c;
    int err;

    if ((err = bof_get_person(person, &p)) != BOF_OK ||
        (err = bof_get_community(board, &c)) != BOF_OK)
        return err;
    *until = bof_community_ban_expires_at(&p, &c);
    return *until < 0 ? BOF_ERR_UNKNOWN : BOF_OK;
}

static int
make_home(const char *person)
{
    char path[PATHLEN];

    sethomepath(path, person);
    return dashd(path) || Mkdir(path) == 0 ? BOF_OK : BOF_ERR_UNKNOWN;
}

int
shim_set_muted(const char *user, const char *from, const char *board,
               const char *person, int64_t until, const char *reason,
               int days)
{
    shim_ctx_t x;
    bof_modlog_t m;
    int err;

    if ((err = shim_enter(&x, user, from, board)) != BOF_OK)
        return err;
    // Bans are kept in the home, which who never logged in has not: without
    // it the ban would be taken and never enforced.
    if (until > 0 && (err = make_home(person)) != BOF_OK)
        return err;
    bof_modlog_init(&m, until ? BOF_MODLOG_BAN : BOF_MODLOG_UNBAN, person, days);
    bof_ban_from_community_t req = {
        .community = x.board.name, .person = { .name = person },
        .ban = until > 0, .expires = until, .reason = reason, .bbs_modlog = &m,
    };
    if ((err = bof_ban_from_community(&x.actor, &req)) != BOF_OK)
        return err;
    board_touch_perm(x.board.bbs_board_id, time(NULL));
    return BOF_OK;
}

int
shim_note_muted(const char *person, const char *line)
{
    char path[PATHLEN];

    if (make_home(person) != BOF_OK)
        return BOF_ERR_UNKNOWN;
    sethomefile(path, person, FN_USER_MUTED_HISTORY);
    return file_append_utf8(path, line) == 0 ? BOF_OK : BOF_ERR_UNKNOWN;
}

int
shim_notify(const char *person, const char *title, const char *body)
{
    return shim_mail_file(person, title, body, NULL, 0);
}
