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
    *until = bof_bbs_muted_until(&p, &c);
    return BOF_OK;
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
               const char *action)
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
    bof_modlog_init(&m, "%s", action);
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
    return log_file(path, line) == 0 ? BOF_OK : BOF_ERR_UNKNOWN;
}

int
shim_notify(const char *person, const char *title, const char *body)
{
    static const bof_actor_t system = { .name = "" };
    const size_t sz = strlen(body) + 1;
    fileheader_t fh = { 0 };
    bof_private_message_t pm = { .bbs_header = &fh };
    char *stored = malloc(sz);
    int err;

    if (!stored)
        return BOF_ERR_COULDNT_CREATE_PRIVATE_MESSAGE;
    mb_to_storage(body, stored, sz);
    bof_create_private_message_t req = {
        .recipient = person, .content = stored, .content_len = strlen(stored),
        // In brackets, as mbbsd has it, it does not fit fileheader_t in UTF-8.
        .bbs_title = title, .bbs_owner = "系統通知", .bbs_creator = "",
    };
    err = bof_create_private_message(&system, &req, &pm);
    free(stored);
    if (err == BOF_OK)
        ipc_alert_send(person, ALERT_NEW_MAIL, 0);
    return err;
}
