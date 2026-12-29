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
    strlcpy(out->board, x.board.name, sizeof(out->board));
    strlcpy(out->notes, x.board.bbs_moderator_notes, sizeof(out->notes));
    for (int i = 0; i < x.board.nmoderators; i++) {
        char *name = out->moderators[out->nmoderators];
        if (x.board.moderators[i] &&
            person_userid(x.board.moderators[i], name,
                          sizeof(out->moderators[0])) == 0 && name[0])
            out->nmoderators++;
    }
    return BOF_OK;
}

int
shim_set_staff(const char *user, const char *from, const char *board,
               const uint64_t *persons, int npersons, const char *notes)
{
    shim_ctx_t x;
    bof_community_t c;
    int err;

    if ((err = enter_admin(&x, user, from, board)) != BOF_OK)
        return err;
    if (npersons > (int)ARRAY_SIZE(c.moderators))
        return BOF_ERR_INVALID_BODY_FIELD;
    memset(&c, 0, sizeof(c));
    for (int i = 0; i < npersons; i++)
        c.moderators[c.nmoderators++] = (uint32_t)persons[i];
    strlcpy(c.bbs_moderator_notes, notes, sizeof(c.bbs_moderator_notes));
    utf8_safe_trim(c.bbs_moderator_notes);
    bof_edit_community_t req = {
        .bbs_board_id = x.board.bbs_board_id, .community = &c,
        .set = BOF_COMMUNITY_MODERATORS | BOF_COMMUNITY_MODERATOR_NOTES,
    };
    return bof_edit_community(&x.actor, &req);
}

// The permission that moderators of the board need, by what kind it is.
static uint32_t
moderator_perm(const bof_community_t *c, const char **name)
{
    uint32_t perm = !(c->bbs_attr & BRD_GROUPBOARD) ? PERM_BM :
        c->bbs_group_id == 1 ? PERM_GROUP_LEAD : PERM_GROUP_OP;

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
    char title[128], body[512], file[BOF_POST_FILE_MAX];
    shim_ctx_t x;

    file_appendf(FN_USIES, "%s AutoPerm %-12s %s (%s) for %s\n", Cdate(time(NULL)),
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
    // Without brackets, which a list in UTF-8 has no room for.
    shim_system_post(&x, "系統安全", 0, title, body, file, sizeof(file));
}

int
shim_grant_moderator(const char *user, const char *from, const char *board,
                     const char *person, int *granted)
{
    const char *name;
    shim_ctx_t x;
    bof_bbs_account_t u;
    int err, uid;

    *granted = 0;
    if ((err = enter_admin(&x, user, from, board)) != BOF_OK)
        return err;
    if ((uid = bof_site_find_account(person, &u)) <= 0)
        return BOF_ERR_COULDNT_FIND_PERSON;
    uint32_t perm = moderator_perm(&x.board, &name);
    if (u.bbs_perms & perm)
        return BOF_OK;
    // By the BBS: who runs a group may not set permissions otherwise.
    bof_bbs_set_perms_t req = {
        .person.bbs_local_user = bof_bbs_local_user(uid, (uint32_t)u.published_at),
        .set = perm, .reason = x.board.name,
    };
    if ((err = bof_bbs_set_perms(NULL, &req, NULL)) != BOF_OK)
        return err;
    *granted = 1;
    site_notify_person(u.name, SITE_NOTICE_ACCOUNT_CHANGED);
    report_grant(x.person.name, from, x.board.name, u.name, name);
    return BOF_OK;
}

int
shim_modlog_moderators(const char *user, const char *from, const char *board,
                       const char *was, const char *is, const char *notes_was,
                       const char *notes, const char *reason)
{
    shim_ctx_t x;
    bof_modlog_t m;
    int err;

    if ((err = shim_enter_any(&x, user, from, board)) != BOF_OK)
        return err;
    bool persons = strcmp(was, is) != 0, noted = strcmp(notes_was, notes) != 0;
    // One change may fit on the first line.
    void (*change)(bof_modlog_t *, const char *, const char *, const char *) =
        persons && noted ? bof_modlog_add_change : bof_modlog_set_change;
    bof_modlog_init(&m, BOF_MODLOG_EDIT_MODERATORS);
    if (persons)
        change(&m, bof_str_moderators, was, is);
    if (noted)
        change(&m, bof_str_moderator_notes, notes_was, notes);
    return bof_modlog_write(x.board.name, &x.actor, reason, 0, &m) == 0 ?
        BOF_OK : BOF_ERR_UNKNOWN;
}
