/*
 * people.c - bof (Birds Of Feather): communities (boards) and persons
 * (accounts), as Lemmy shows them.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 * Boards come from the board cache of the BBS (the shared memory every
 * process of the BBS attaches), accounts from its password file; both are
 * site-wide, not the state of a session. Only what Lemmy shows and what the
 * rules of the BBS need is given: nothing private.
 */

#include "bof_int.h"
#include "bof_storage.h"

bof_error_t
bof_get_community(const char *name, bof_community_t *out)
{
    if (!name || !*name || !out)
        return BOF_ERR_INVALID_BODY_FIELD;
    if (!bof_site_get_community(bof_site_find_community(name), out, 0))
        return BOF_ERR_COULDNT_FIND_COMMUNITY;
    bof_bbs_community_id(out->name, &out->id);
    return BOF_OK;
}

// Whether account p is among the moderators of c, as
// bof_bbs_is_moderator() (which checks the account first).
static int
moderates(const bof_person_t *p, const bof_community_t *c)
{
    uint32_t me = bof_person_key(p);
    for (int i = 0; i < c->nmoderators; i++)
        if (me && c->moderators[i] == me)
            return 1;
    return 0;
}

int
bof_bbs_is_moderator_at(const bof_person_t *p, int bbs_board_id)
{
    bof_community_t c;

    if (!bof_moderator_account(p) ||
        !bof_site_get_community(bbs_board_id, &c, 1))
        return 0;
    return moderates(p, &c);
}

// Group trees are shallow; a walk up a chain of groups gives up after this
// many, in case of a cycle (as mbbsd's GROUP_DEPTH_MAX).
#define BOF_GROUP_DEPTH_MAX 64

int
bof_bbs_group_roles_at(const bof_person_t *p, int bbs_group_id)
{
    bof_community_t c;
    int gid = bbs_group_id, roles = 0;

    if (!p || !p->bbs_local_user ||
        (p->bbs_perms & PERM_NOCITIZEN) || !(p->bbs_perms & PERM_BASIC) ||
        !(p->bbs_perms & PERM_ACCEPTED))
        return 0;
    for (int depth = 0; depth < BOF_GROUP_DEPTH_MAX && 1 < gid; depth++) {
        if (!bof_site_get_community(gid, &c, 1) ||
            !bof_bbs_lists_communities(&c))
            break;
        if (moderates(p, &c))
            roles |= c.bbs_group_id == 1 ?
                BOF_BBS_GROUP_OP | BOF_BBS_GROUP_LEAD : BOF_BBS_GROUP_OP;
        if (c.bbs_group_id == gid)
            break;
        gid = c.bbs_group_id;
    }
    return roles;
}

int
bof_bbs_group_roles(const bof_person_t *p, const bof_community_t *c)
{
    bof_community_t now;

    // Its group now: c may be from before it moved, or made by the caller.
    if (!p || !c || !bof_site_get_community(c->bbs_board_id, &now, 1))
        return 0;
    if (now.bbs_group_id == c->bbs_board_id)    // a few old groups are in themselves
        return 0;
    return bof_bbs_group_roles_at(p, now.bbs_group_id);
}

bof_error_t
bof_bbs_get_community_at(int bbs_board_id, bof_community_t *out)
{
    if (!out)
        return BOF_ERR_INVALID_BODY_FIELD;
    return bof_site_get_community(bbs_board_id, out, 0) ? BOF_OK :
        BOF_ERR_COULDNT_FIND_COMMUNITY;
}

bof_error_t
bof_bbs_can_read_at(const bof_person_t *person, int bbs_board_id,
                    bof_bbs_rule_t *rule)
{
    bof_community_t c;

    // Not zeroed (lists call it for every board): the rules of reading look
    // at nothing else.
    if (!bof_site_get_community(bbs_board_id, &c, 1)) {
        if (rule)
            *rule = BOF_BBS_RULE_NO_COMMUNITY;
        return BOF_ERR_COULDNT_FIND_COMMUNITY;
    }
    return bof_bbs_can_read(person, &c, rule);
}

bof_error_t
bof_list_communities(const bof_list_communities_t *req,
                     bof_list_communities_response_t *out)
{
    int skip, n;

    if (!req || !out || !out->communities || req->limit <= 0 ||
        req->page < 0)
        return BOF_ERR_INVALID_BODY_FIELD;
    out->count = 0;
    skip = req->page > 1 ? (req->page - 1) * req->limit : 0;
    n = bof_site_communities();
    for (int bid = 1; bid <= n && out->count < req->limit; bid++) {
        bof_community_t *c = &out->communities[out->count];
        // Not group headers nor empty places; public ones unless asked.
        if (!bof_site_get_community(bid, c, 1) ||
            (c->bbs_attr & BRD_GROUPBOARD))
            continue;
        if (!req->bbs_all && ((c->bbs_attr & BRD_HIDE) ||
                              (c->bbs_level && !(c->bbs_attr & BRD_POSTMASK))))
            continue;
        if (skip > 0) {
            skip--;
            continue;
        }
        if (!bof_site_get_community(bid, c, 0))
            continue;
        bof_bbs_community_id(c->name, &c->id);
        out->count++;
    }
    return BOF_OK;
}

static void
fill_person(const bof_bbs_account_t *u, bof_person_t *out)
{
    memset(out, 0, sizeof(*out));
    out->id = u->id;
    strlcpy(out->name, u->name, sizeof(out->name));
    strlcpy(out->display_name, u->display_name, sizeof(out->display_name));
    out->published = u->published_at;
    out->admin = (u->bbs_perms & PERM_SYSOP) != 0;
    out->bbs_local_user = bof_bbs_local_user(u->id, (uint32_t)u->published_at);
    out->bbs_perms = u->bbs_perms;
    out->bbs_numlogindays = (int)u->bbs_counters.numlogindays;
    out->bbs_numposts = (int)u->bbs_counters.numposts;
    out->bbs_badpost = u->bbs_counters.badpost;
    out->show_nsfw = u->show_nsfw;
}

static int
host_search(const char *userid)
{
    return searchuser(userid, NULL);
}

static const bof_accounts_ops_t host_accounts = {
    host_search, bof_site_get_account,
};
static const bof_accounts_ops_t *accounts = &host_accounts;

void
bof_accounts_set(const bof_accounts_ops_t *ops)
{
    accounts = ops ? ops : &host_accounts;
}

// The account named userid, into u; its person ID, or 0.
static int
load_account(const char *userid, bof_bbs_account_t *u)
{
    int id = accounts->search(userid);
    if (id < 1 || accounts->query(id, u) != 0 || !u->name[0])
        return 0;
    return id;
}

// The account of person id if it is still the one made at firstlogin.
static int
live_account(int id, uint32_t firstlogin, bof_bbs_account_t *u)
{
    if (id < 1 || accounts->query(id, u) != 0)
        return 0;
    return u->name[0] && u->id == id &&
           (uint32_t)u->published_at == firstlogin;
}

bof_error_t
bof_bbs_resolve_person(const bof_person_ref_t *ref, bof_person_t *out)
{
    char name[BOF_PERSON_NAME_SIZE] = "";
    uint32_t firstlogin = 0;
    int id = 0, deleted = 0;
    bof_bbs_account_t u;

    if (!ref || !out || (!ref->id && !ref->name && !ref->bbs_local_user) ||
        ref->id < 0 || (ref->name && !is_validuserid(ref->name)))
        return BOF_ERR_INVALID_BODY_FIELD;
    // The account first, then the userid: an ID gone needs person.svc.
    if (ref->bbs_local_user) {
        id = (int)(uint32_t)ref->bbs_local_user;
        firstlogin = (uint32_t)(ref->bbs_local_user >> 32);
    } else if (ref->name) {
        if ((id = load_account(ref->name, &u)) <= 0)
            return BOF_ERR_COULDNT_FIND_PERSON;
        firstlogin = (uint32_t)u.published_at;
    } else {
        id = ref->id;
        if (accounts->query(id, &u) == 0 && u.name[0] &&
            u.id == id)
            firstlogin = (uint32_t)u.published_at;
        else if (person_svc_person((uint32_t)id, &firstlogin, name,
                                   sizeof(name), &deleted) < 0)
            return BOF_ERR_COULDNT_FIND_PERSON;
    }

    if (!deleted && live_account(id, firstlogin, &u)) {
        fill_person(&u, out);
    } else {
        // Gone: what person.svc keeps of it, if anything.
        if (!firstlogin || id <= 0)
            return BOF_ERR_COULDNT_FIND_PERSON;
        memset(out, 0, sizeof(*out));
        out->deleted = 1;
        out->bbs_local_user = bof_bbs_local_user(id, firstlogin);
        out->published = (int64_t)firstlogin;
        out->id = id;
        strlcpy(out->name, name[0] ? name : (ref->name ? ref->name : ""),
                sizeof(out->name));
        // A userid given that another account has now is not this one.
        if (ref->name && load_account(ref->name, &u) > 0)
            return BOF_ERR_INVALID_BODY_FIELD;
    }
    // What was given must all be this person.
    if ((ref->id && out->id && ref->id != out->id) ||
        (ref->name && strcasecmp(ref->name, out->name) != 0) ||
        (ref->bbs_local_user && ref->bbs_local_user != out->bbs_local_user))
        return BOF_ERR_INVALID_BODY_FIELD;
    return BOF_OK;
}

bof_person_id_t
bof_bbs_person_id(uint64_t bbs_local_user)
{
    uint32_t id = (uint32_t)bbs_local_user;
    return id <= INT32_MAX ? (bof_person_id_t)id : 0;
}

bof_error_t
bof_get_person(const char *name, bof_person_t *out)
{
    bof_bbs_account_t u;

    if (!name || !out || !is_validuserid(name))
        return BOF_ERR_INVALID_BODY_FIELD;
    if (load_account(name, &u) <= 0)
        return BOF_ERR_COULDNT_FIND_PERSON;
    fill_person(&u, out);
    return BOF_OK;
}
