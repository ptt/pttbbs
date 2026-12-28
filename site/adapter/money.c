/*
 * money.c - what posts earn on this BBS.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "files_int.h"
#include "site_policy.h"

int
site_post_earnings(const bof_community_t *c, const bof_post_t *fh)
{
    int money = fh->bbs_money;

    if ((c->bbs_attr & BRD_NOCREDIT) || (fh->bbs_modes & INVALIDMONEY_MODES) ||
        site_has_role(c->name, BOF_ROLE_TEST) ||
        site_has_role(c->name, BOF_ROLE_ALL_POSTS) ||
        site_has_role(c->name, BOF_ROLE_SYSOP) ||
        money < 0 || money > VALID_POST_MONEY)
        return 0;
    return money;
}
