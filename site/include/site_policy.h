/*
 * site_policy.h - what the BBS tells bof (bof_site_ops_t) besides who may do
 * what, which is in Go (site/policy).
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#ifndef INCLUDE_SITE_POLICY_H
#define INCLUDE_SITE_POLICY_H

#include "bof.h"
#include "bof_site.h"

/* Asks bof.svc (adapter/ask.c). */
bof_error_t site_can(const bof_actor_t *actor, bof_ability_t ability,
                     const bof_target_t *target, bof_denial_t *why);

/* The money the author got for post, to take back when it goes (money.c). */
int site_post_earnings(const bof_community_t *community,
                       const bof_post_t *post);

/* What an action of bof changes of the permissions of an account; and changes
 * of them by their bits, for an editor of all 32 (adapter/accounts.c). Only
 * who may add an admin may change PERM_SYSOP. */
int site_person_action(bof_person_action_t action,
                       const bof_community_t *community, uint32_t *set,
                       uint32_t *clear);
bof_error_t site_set_perms(const bof_actor_t *actor,
                           const bof_bbs_set_perms_t *req, uint32_t *after);

/* What a board is for, by its name (adapter/host.c). */
int site_has_role(const char *community, bof_role_t role);

/* What a person is to a board, for lists of boards (site/policy, as asked by
 * bofsvc_get_community_access()). */
#define ACCESS_SEE          0x01
#define ACCESS_SEE_HIDDEN   0x02    /* only as a hidden board that is shown */
#define ACCESS_SEE_BY_ROLE  0x04    /* not without PERM_SYSOP */
#define ACCESS_MODERATOR    0x08    /* listed as one */
#define ACCESS_GROUP_OP     0x10    /* of it, or of one that it is in */
#define ACCESS_GROUP_LEAD   0x20    /* the same */

#endif
