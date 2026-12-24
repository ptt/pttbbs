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
    const uint32_t need = PERM_BASIC | PERM_ACCEPTED;
    shim_ctx_t x;
    userec_t u;
    char path[PATHLEN];
    int err;

    why[0] = '\0';
    if ((err = shim_enter(&x, user, "", board)) != BOF_OK)
        return err;
    if (passwd_load_user(x.person.name, &u) <= 0)
        return BOF_ERR_COULDNT_FIND_PERSON;
    setbfile(path, x.board.name, FN_POLL_VOTERS);
    if ((x.person.bbs_perms & need) != need)
        strlcpy(why, "帳號尚未通過認證", sz);
    else if (x.person.bbs_perms & PERM_VIOLATELAW)
        strlcpy(why, "罰單未繳清", sz);
    else if (bof_bbs_muted_until(&x.person, &x.board))
        strlcpy(why, "您在此看板被水桶中", sz);
    else if (is_private && !userlist_has(path, x.person.name))
        strlcpy(why, "這是私人投票，您並未受邀", sz);
    else if (registered_before && time4_to_time(u.firstlogin) > registered_before)
        strlcpy(why, "註冊時間未達投票資格限制", sz);
    else if (min_login_days > 0 && u.numlogindays < (uint32_t)min_login_days)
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
    return shim_system_post(&x, 0, title, body, file, sz);
}

int
shim_set_npolls(const char *board, int npolls)
{
    bof_community_t c;
    boardheader_t bh;
    int err;

    if ((err = bof_get_community(board, &c)) != BOF_OK)
        return err;
    // Not a copy of getbcache(): it is in the encoding of the files.
    if (get_boardheader(&bh, c.bbs_board_id) <= 0)
        return BOF_ERR_COULDNT_FIND_COMMUNITY;
    npolls = MIN(MAX(npolls, 0), UINT8_MAX);
    if (bh.npolls == npolls)
        return BOF_OK;
    bh.npolls = npolls;
    bof_edit_community_t req = { .bbs_board_id = c.bbs_board_id,
                                 .bbs_header = &bh };
    return bof_edit_community(NULL, &req);
}

// How the modlog of a board shows p, as modlog_role() of mbbsd.
static const char *
role_in(const bof_person_t *p, const bof_community_t *c)
{
    if (bof_bbs_is_moderator(p, c))
        return "板主";
    if (!(p->bbs_perms & (PERM_SYSOP | PERM_BOARDS))) {
        int roles = bof_bbs_group_roles(p, c);
        if (roles & BOF_BBS_GROUP_LEAD)
            return "群組長";
        if (roles & BOF_BBS_GROUP_OP)
            return "小組長";
    }
    if (p->bbs_perms & PERM_BOARDS)
        return "看板總管";
    if (p->bbs_perms & PERM_SYSOP)
        return "站長";
    return "管理人員";
}

int
shim_modlog(const char *user, const char *from, const char *board,
            const char *action, const char *label, const char *value,
            int beside, const char *reason)
{
    shim_ctx_t x;
    bof_modlog_t m;
    int err;

    if ((err = shim_enter(&x, user, from, board)) != BOF_OK)
        return err;
    x.actor.bbs_role = role_in(&x.person, &x.board);
    bof_modlog_init(&m, "%s", action);
    if (*label && beside)
        bof_modlog_set_field(&m, label, "%s", value);
    else if (*label)
        bof_modlog_add(&m, label, "%s", value);
    return bof_modlog_write(x.board.name, &x.actor, *reason ? reason : NULL,
                            0, &m) == 0 ? BOF_OK : BOF_ERR_UNKNOWN;
}
