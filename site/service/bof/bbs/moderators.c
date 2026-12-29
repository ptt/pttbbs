/*
 * moderators.c - who moderates a board. See shim.h.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "shim_int.h"

// For those who may change a board itself, not only moderate it.
static int
enter_admin(shim_ctx_t *x, const char *user, const char *from,
            const char *board)
{
    int err = shim_enter_any(x, user, from, board);

    if (err != BOF_OK)
        return err;
    return (x->person.bbs_perms & (PERM_SYSOP | PERM_BOARDS)) ||
        (bof_bbs_group_roles(&x->person, &x->board) & BOF_BBS_GROUP_OP) ?
        BOF_OK : BOF_ERR_NOT_AN_ADMIN;
}

int
shim_staff(const char *user, const char *board, shim_staff_t *out)
{
    shim_ctx_t x;
    int err;

    memset(out, 0, sizeof(*out));
    if ((err = enter_admin(&x, user, "", board)) != BOF_OK)
        return err;
    const boardheader_t *bh = getbcache(x.board.bbs_board_id);
    strlcpy(out->board, bh->brdname, sizeof(out->board));
    // From the cache: boardheader_t has no room for the whole in UTF-8.
    storage_to_mb(bh->moderator_notes, out->notes, sizeof(out->notes));
    for (int i = 0; i < MAX_BMs; i++) {
        char *name = out->moderators[out->nmoderators];
        if (user_name(&bh->moderators[i], name, sizeof(out->moderators[0])) == 0 &&
            name[0])
            out->nmoderators++;
    }
    return BOF_OK;
}

int
shim_set_staff(const char *user, const char *from, const char *board,
               const uint64_t *persons, int npersons, const char *notes)
{
    shim_ctx_t x;
    boardheader_t bh;
    int err, bid;

    if ((err = enter_admin(&x, user, from, board)) != BOF_OK)
        return err;
    bid = x.board.bbs_board_id;
    if (npersons > MAX_BMs || get_boardheader(&bh, bid) <= 0)
        return BOF_ERR_INVALID_BODY_FIELD;
    memset(bh.moderators, 0, sizeof(bh.moderators));
    for (int i = 0; i < npersons; i++)
        user_set_person(&bh.moderators[i], (uint32_t)persons[i]);
    bof_edit_community_t req = { .bbs_board_id = bid, .bbs_header = &bh,
                                 .bbs_moderator_notes = notes };
    return bof_edit_community(&x.actor, &req);
}

// The permission that moderators of the board need, by what kind it is.
static uint32_t
moderator_perm(const boardheader_t *bh, const char **name)
{
    uint32_t perm = !(bh->brdattr & BRD_GROUPBOARD) ? PERM_BM :
        bh->gid == 1 ? PERM_GROUP_LEAD : PERM_GROUP_OP;

    *name = "管理";
    for (int i = 0; i < NUMPERMS; i++)
        if ((1u << i) == perm)
            *name = str_permid[i];
    return perm;
}

// Tells of it in BN_SECURITY and the logs, as mbbsd does when it grants one.
static void
report_grant(const char *user, const char *from, const char *board,
             const char *person, const char *perm)
{
    char title[128], body[512], file[FNLEN + 1];
    time4_t now = time(NULL);
    shim_ctx_t x;

    file_appendf(FN_USIES, "%s AutoPerm %-12s %s (%s) for %s\n", Cdate4(&now),
                 user, board, perm, person);
    log_user_security(person, "[AutoPerm] Enabled %s on board %s\n", perm, board);
    if (shim_enter_any(&x, user, from, BN_SECURITY) != BOF_OK)
        return;
    snprintf(title, sizeof(title), "[安全報告] 系統自動修改%s權限報告", person);
    snprintf(body, sizeof(body),
             "   系統自動為 " ANSI_COLOR(1;32) "%s" ANSI_RESET " 開啟 "
             ANSI_COLOR(1;33) "%s" ANSI_RESET " 的權限\n\n"
             "   " ANSI_COLOR(1;37) "修改權限理由是：使用者名列看板 %s 管理名單，"
             "由系統自動判定補上靜態權限" ANSI_RESET "\n", person, perm, board);
    // The owner is as long as fileheader_t takes in UTF-8.
    shim_system_post(&x, "系統安全", 0, title, body, file, sizeof(file));
}

int
shim_grant_moderator(const char *user, const char *from, const char *board,
                     const char *person, int *granted)
{
    const char *name;
    shim_ctx_t x;
    userec_t u;
    int err, uid;

    *granted = 0;
    if ((err = enter_admin(&x, user, from, board)) != BOF_OK)
        return err;
    if ((uid = passwd_load_user(person, &u)) <= 0)
        return BOF_ERR_COULDNT_FIND_PERSON;
    uint32_t perm = moderator_perm(getbcache(x.board.bbs_board_id), &name);
    if (u.userlevel & perm)
        return BOF_OK;
    // By the BBS: who runs a group may not set permissions otherwise.
    bof_bbs_set_perms_t req = {
        .person.bbs_local_user = bof_bbs_local_user(uid, u.firstlogin),
        .set = perm, .reason = x.board.name,
    };
    if ((err = bof_bbs_set_perms(NULL, &req, NULL)) != BOF_OK)
        return err;
    *granted = 1;
    ipc_alert_send(u.userid, ALERT_PWD_PERM, 0);
    report_grant(x.person.name, from, x.board.name, u.userid, name);
    return BOF_OK;
}

int
shim_modlog_changes(const char *user, const char *from, const char *board,
                    const char *action, const char *reason, char **changes,
                    int n)
{
    shim_ctx_t x;
    bof_modlog_t m;
    int err;

    if ((err = shim_enter_any(&x, user, from, board)) != BOF_OK)
        return err;
    bof_modlog_init(&m, "%s", action);
    // One change may fit on the first line.
    for (int i = 0; i < n; i++, changes += 3)
        (n == 1 ? bof_modlog_set_change : bof_modlog_add_change)(
            &m, changes[0], changes[1], changes[2]);
    return bof_modlog_write(x.board.name, &x.actor, reason, 0, &m) == 0 ?
        BOF_OK : BOF_ERR_UNKNOWN;
}
