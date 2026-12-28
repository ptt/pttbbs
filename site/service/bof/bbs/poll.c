/*
 * poll.c - the polls of boards. See shim.h.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "shim_int.h"

// Whether user may vote in a poll of the board; why gets the reason if not.
int
shim_check_vote_perm(const char *user, const char *board, int is_private,
                     int64_t registered_before, int min_login_days,
                     char *why, size_t sz)
{
    shim_ctx_t x;
    bof_bbs_account_t u;
    bof_denial_t denied;
    char path[PATHLEN];
    int err;

    why[0] = '\0';
    if ((err = shim_enter(&x, user, "", board)) != BOF_OK)
        return err;
    if (bof_site_find_account(x.person.name, &u) <= 0)
        return BOF_ERR_COULDNT_FIND_PERSON;
    setbfile(path, x.board.name, FN_POLL_VOTERS);
    if (bof_person_can(&x.person, BOF_CAN_BBS_VOTE_POLL, &x.board, &denied) !=
        BOF_OK)
        strlcpy(why, denied == BOF_DENIED_NOT_VERIFIED ? "帳號尚未通過認證" :
                denied == BOF_DENIED_UNPAID_TICKET ? "罰單未繳清" :
                denied == BOF_DENIED_MUTED ? "您在此看板被水桶中" :
                "您目前無法在此投票", sz);
    else if (is_private && !userlist_has(path, x.person.name))
        strlcpy(why, "這是私人投票，您並未受邀", sz);
    else if (registered_before && u.published_at > registered_before)
        strlcpy(why, "註冊時間未達投票資格限制", sz);
    else if (min_login_days > 0 && u.bbs_counters.numlogindays < min_login_days)
        strlcpy(why, "登入次數未達投票資格限制", sz);
    return why[0] ? BOF_ERR_BBS_NOT_ALLOWED : BOF_OK;
}

int
shim_create_announcement(const char *user, const char *from, const char *board,
                         const char *title, const char *body, char *file,
                         size_t sz)
{
    shim_ctx_t x;
    int err;

    if ((err = shim_enter(&x, user, from, board)) != BOF_OK)
        return err;
    return shim_system_post(&x, x.person.name, 0, title, body, file, sz);
}

int
shim_set_npolls(const char *board, int npolls)
{
    bof_community_t c;
    int err;

    if ((err = bof_get_community(board, &c)) != BOF_OK)
        return err;
    npolls = MIN(MAX(npolls, 0), UINT8_MAX);
    if (c.bbs_polls == npolls)
        return BOF_OK;
    c.bbs_polls = npolls;
    bof_edit_community_t req = { .bbs_board_id = c.bbs_board_id,
                                 .community = &c,
                                 .set = BOF_COMMUNITY_POLLS };
    return bof_edit_community(NULL, &req);
}

int
shim_modlog_poll(const char *user, const char *from, const char *board,
                 shim_poll_action_t action, const char *title, int count,
                 const char *reason)
{
    shim_ctx_t x;
    bof_modlog_t m;
    int err;

    if ((err = shim_enter(&x, user, from, board)) != BOF_OK)
        return err;
    switch (action) {
    case SHIM_POLL_CREATE:
        bof_modlog_set_field(bof_modlog_init(&m, BOF_MODLOG_CREATE_POLL),
                             bof_str_poll, "%s", title);
        break;
    case SHIM_POLL_CLOSE:
        bof_modlog_set_field(bof_modlog_init(&m, BOF_MODLOG_CLOSE_POLL),
                             bof_str_poll, "%s", title);
        break;
    case SHIM_POLL_REMOVE:
        bof_modlog_add(bof_modlog_init(&m, BOF_MODLOG_REMOVE_POLL),
                       bof_str_poll, "%s (%d %s)", title, count,
                       bof_str_votes);
        break;
    case SHIM_POLL_REMOVE_ALL:
        bof_modlog_init(&m, BOF_MODLOG_REMOVE_POLLS, count);
        break;
    default:
        return BOF_ERR_UNKNOWN;
    }
    return bof_modlog_write(x.board.name, &x.actor, *reason ? reason : NULL,
                            0, &m) == 0 ? BOF_OK : BOF_ERR_UNKNOWN;
}
