/*
 * filter.c - what the content filter needs of the BBS. See shim.h.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "shim_int.h"
#include "content.h"

// As content_collect_flags() of mbbsd.
void
shim_tell_writer(const shim_ctx_t *x, shim_writer_t *out)
{
    const uint32_t perms = x->person.bbs_perms, attr = x->board.bbs_attr;
    unsigned f = 0;

    memset(out, 0, sizeof(*out));
    if (perms & CONTENT_ADMIN_PERMS)
        f |= CONTENT_F_ADMIN;
    if (perms & PERM_BM)
        f |= CONTENT_F_PERM_BM;
    if (x->person.bbs_numlogindays < NEW_ACCOUNT_LOGINDAYS)
        f |= CONTENT_F_NEW;
    if (x->board.name[0]) {
        strlcpy(out->board, x->board.name, sizeof(out->board));
        if (shim_can(x, BOF_CAN_MODERATE_COMMUNITY) == BOF_OK)
            f |= CONTENT_F_BOARD_BM;
        if ((attr & BRD_HIDE) ||
            (x->board.bbs_level && !(attr & BRD_POSTMASK)))
            f |= CONTENT_F_HIDDEN;
        if (attr & (BRD_RESTRICTEDPOST | BRD_NOREG_CAN_POST))
            f |= CONTENT_F_RESTRICTED;
    }
    out->flags = f;
}

int
shim_writer(const char *user, const char *from, const char *board,
            shim_writer_t *out)
{
    shim_ctx_t x;
    int err = *board ? shim_enter_new_post(&x, user, from, board) :
        shim_enter_site(&x, user, from);

    if (err == BOF_OK)
        shim_tell_writer(&x, out);
    return err;
}

// As post_policelog_spam() of mbbsd.
int
shim_report_spam(const char *user, const char *from, const char *board,
                 const char *reporter, const char *text)
{
    char title[128], file[BOF_POST_FILE_MAX], *body = NULL;
    shim_ctx_t x;
    int err = shim_enter_any(&x, user, from, BN_POLICELOG);

    if (err != BOF_OK)
        return err;
    snprintf(title, sizeof(title), "[報告] %s:偵測到不當發言", user);
    if (asprintf(&body, "%s 偵測到 %s 試圖於%s %s 發表不當言論，\n"
                 "原文如下 (不予發出):\n\n%s",
                 *reporter ? reporter : "系統", user, *board ? "看板" : "郵件",
                 board, text) < 0)
        return BOF_ERR_COULDNT_CREATE_POST;
    err = shim_system_post(&x, site_str_owner_system, 0, title, body, file, sizeof(file));
    free(body);
    return err;
}
