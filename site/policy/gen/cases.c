/*
 * cases.c - prints what bof/policy.c decides for every case that
 * package policy knows, a byte each, for its test to compare. The order of
 * the loops is that of policy_test.go.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include <stdio.h>
#include "bbs.h"
#include "bof.h"

static int friend, group_op;

/* Linked with --wrap: these ask the SHM and friend.svc. */
int __wrap_is_hidden_board_friend(int bid, uint32_t person);
int __wrap_bof_bbs_group_roles(const bof_person_t *p, const bof_community_t *c);

int
__wrap_is_hidden_board_friend(int bid GCC_UNUSED, uint32_t person GCC_UNUSED)
{
    return friend;
}

int
__wrap_bof_bbs_group_roles(const bof_person_t *p GCC_UNUSED,
                           const bof_community_t *c GCC_UNUSED)
{
    return group_op ? BOF_BBS_GROUP_OP : 0;
}

static int
decide(const bof_person_t *p, const bof_community_t *c)
{
    bof_bbs_rule_t rule = BOF_BBS_RULE_NONE;
    bof_error_t err = bof_bbs_can_read(p, c, &rule);
    int e = err == BOF_OK ? 0 : err == BOF_ERR_COULDNT_FIND_COMMUNITY ? 1 :
        err == BOF_ERR_BBS_NOT_ALLOWED ? 2 : 3;
    int r = rule == BOF_BBS_RULE_NONE ? 0 : rule == BOF_BBS_RULE_HIDDEN ? 1 :
        rule == BOF_BBS_RULE_ADULTS_ONLY ? 2 :
        rule == BOF_BBS_RULE_LEVEL ? 3 : 4;
    return e + 4 * r + 32 * (bof_bbs_may_moderate(p, c) != 0);
}

int
main(void)
{
    static const uint32_t perms[] = {
        PERM_BASIC, PERM_ACCEPTED, PERM_SYSOP, PERM_BM, PERM_POLICE,
        PERM_POLICE_MAN, PERM_BOARDS, PERM_NOCITIZEN, PERM_POST,
    };
    static const uint32_t attrs[] = { BRD_HIDE, BRD_POSTMASK, BRD_OVER18 };
    static const uint32_t levels[] = { 0, PERM_BM, PERM_POST };
    enum { NP = sizeof(perms) / sizeof(perms[0]) };

    for (int ps = 0; ps < 1 << NP; ps++)
    for (int as = 0; as < 8; as++)
    for (int l = 0; l < 3; l++)
    for (int mod = 0; mod < 4; mod++)       /* none, me, other, unknown */
    for (int id = 0; id < 2; id++)
    for (int nsfw = 0; nsfw < 2; nsfw++)
    for (friend = 0; friend < 2; friend++)
    for (group_op = 0; group_op < 2; group_op++) {
        bof_person_t p = { .show_nsfw = nsfw };
        bof_community_t c = { .bbs_board_id = 5, .bbs_level = levels[l] };
        if (id) {
            p.id = 7;
            p.bbs_local_user = bof_bbs_local_user(7, 1600000000);
        }
        for (int i = 0; i < NP; i++)
            p.bbs_perms |= ps >> i & 1 ? perms[i] : 0;
        p.admin = (p.bbs_perms & PERM_SYSOP) != 0;
        for (int i = 0; i < 3; i++)
            c.bbs_attr |= as >> i & 1 ? attrs[i] : 0;
        c.nmoderators = mod != 0;
        c.moderators[0] = mod == 1 ? 7 : mod == 2 ? 8 : 0;
        putchar(decide(&p, &c));
    }
    return 0;
}
