/*
 * ask.c - who may do what (bof_site_ops_t.can), for programs in C: bof.svc
 * says, as the rules are in Go (../policy/). bof.svc itself has judged before
 * it calls bof, and uses its own (../service/bof/bbs/judge.c).
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "files_int.h"
#include "bof_svc.h"
#include "site_policy.h"

bof_error_t
site_can(const bof_actor_t *actor, bof_ability_t ability,
         const bof_target_t *target, bof_denial_t *why)
{
    const bof_person_t *p = actor->bbs_person;
    bof_error_t err;

    *why = BOF_DENIED_ROLE;
    if (!p || !p->name[0])
        return BOF_ERR_BBS_NOT_ALLOWED;
    bofsvc_check_abilities(p->name, &ability, 1, target, &err, why);
    return err;
}
