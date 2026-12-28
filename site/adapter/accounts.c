/*
 * accounts.c - what the actions of bof on an account do to its permissions,
 * and changes of these by their bits.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "files_int.h"
#include "site_policy.h"

// To be a moderator of c, by what kind it is.
static uint32_t
moderator_perm(const bof_community_t *c)
{
    return !(c->bbs_attr & BRD_GROUPBOARD) ? PERM_BM :
        c->bbs_group_id == 1 ? PERM_GROUP_LEAD : PERM_GROUP_OP;
}

int
site_person_action(bof_person_action_t action, const bof_community_t *c,
                   uint32_t *set, uint32_t *clear)
{
    switch (action) {
    case BOF_PERSON_NO_ACTION:
        return 1;
    case BOF_PERSON_REGISTER:
        *set = PERM_DEFAULT;
        return 1;
    case BOF_PERSON_ADD_ADMIN:
        *set = PERM_SITE_ADMIN;
        return 1;
    case BOF_PERSON_REMOVE_ADMIN:
        *clear = PERM_ADMIN_ONLY;
        return 1;
    case BOF_PERSON_BAN:
        *clear = PERM_BASIC;
        return 1;
    case BOF_PERSON_APPROVE_REGISTRATION_APPLICATION:
        *set = PERM_ACCEPTED | PERM_POST;
        return 1;
    case BOF_PERSON_DENY_REGISTRATION_APPLICATION:
        *clear = PERM_ACCEPTED | PERM_POST;
        return 1;
    case BOF_PERSON_BBS_ALLOW_MODERATOR:
        if (!c)
            return 0;
        *set = moderator_perm(c);
        return 1;
    }
    return 0;
}

bof_error_t
site_set_perms(const bof_actor_t *actor, const bof_bbs_set_perms_t *req,
               uint32_t *after)
{
    if (!req)
        return BOF_ERR_INVALID_BODY_FIELD;
    return bof_bbs_change_perms(actor, &req->person,
                                ((req->set | req->clear) & PERM_SYSOP) ?
                                BOF_CAN_ADD_ADMIN : BOF_CAN_ADMINISTER_PERSON,
                                req->set, req->clear, req->reason, after);
}
