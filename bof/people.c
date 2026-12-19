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

// The board cache (shared memory), defined by the programs of the BBS
// (mbbsd/var.c) and attached by them; bof does not take the rest of var.h.
extern SHM_t *SHM;
extern boardheader_t *bcache;

// Boards the system keeps read only, whatever their attributes.
static int
read_only_board(const char *name)
{
    return strcasecmp(name, BN_SECURITY) == 0 ||
           strcasecmp(name, BN_ALLPOST) == 0;
}

static uint32_t moderator_key(const user_t *u);

// What the rules of reading (bof_bbs_can_read()) look at, into out
// (zeroed by the caller): no names, which the lists of boards do not
// need for it.
static void
fill_community_access(int bid, const boardheader_t *bh,
                      bof_community_t *out)
{
    out->nsfw = (bh->brdattr & BRD_OVER18) != 0;
    out->hidden = (bh->brdattr & BRD_HIDE) != 0;
    out->bbs_board_id = bid;
    out->bbs_attr = bh->brdattr;
    out->bbs_level = bh->level;
    _Static_assert(MAX_BMs <= BOF_MODERATORS_MAX, "BOF_MODERATORS_MAX");
    // One whose account is gone still counts, as 0 (nobody).
    for (int i = 0; i < MAX_BMs; i++)
        if (bh->moderators[i].unum)
            out->moderators[out->nmoderators++] =
                moderator_key(&bh->moderators[i]);
}

static void
fill_community(int bid, const boardheader_t *bh, bof_community_t *out)
{
    memset(out, 0, sizeof(*out));
    strlcpy(out->name, bh->brdname, sizeof(out->name));
    strlcpy(out->title, bh->desc, sizeof(out->title));
    fill_community_access(bid, bh, out);
    out->bbs_read_only = read_only_board(bh->brdname);
    out->bbs_post_limit_logins = bh->post_limit_logins;
    out->bbs_post_limit_badpost = bh->post_limit_badpost;
}

bof_error_t
bof_get_community(const char *name, bof_community_t *out)
{
    const boardheader_t *bh;
    int bid;

    if (!name || !*name || !out)
        return BOF_ERR_INVALID_BODY_FIELD;
    if (!SHM || !bcache || !(bid = getbnum(name)) ||
        !(bh = getbcache(bid))->brdname[0])
        return BOF_ERR_COULDNT_FIND_COMMUNITY;
    fill_community(bid, bh, out);
    bof_bbs_community_id(out->name, &out->id);
    return BOF_OK;
}

// Whether account p is among the moderators of bh, as
// bof_bbs_is_moderator() (which checks the account first).
static int
moderates(const bof_person_t *p, const boardheader_t *bh)
{
    uint32_t me = bof_person_key(p);
    for (int i = 0; i < MAX_BMs; i++)
        if (me && moderator_key(&bh->moderators[i]) == me)
            return 1;
    return 0;
}

int
bof_bbs_is_moderator_at(const bof_person_t *p, int bbs_board_id)
{
    const boardheader_t *bh;

    if (!bof_moderator_account(p) || !SHM || !bcache || bbs_board_id <= 0 ||
        bbs_board_id > MAX_BOARD || !(bh = getbcache(bbs_board_id))->brdname[0])
        return 0;
    return moderates(p, bh);
}

// Group trees are shallow; a walk up a chain of groups gives up after this
// many, in case of a cycle (as mbbsd's GROUP_DEPTH_MAX).
#define BOF_GROUP_DEPTH_MAX 64

int
bof_bbs_group_roles_at(const bof_person_t *p, int bbs_group_id)
{
    const boardheader_t *bh;
    int gid = bbs_group_id, roles = 0;

    if (!p || !SHM || !bcache || !p->bbs_local_user ||
        (p->bbs_perms & PERM_NOCITIZEN) || !(p->bbs_perms & PERM_BASIC) ||
        !(p->bbs_perms & PERM_ACCEPTED))
        return 0;
    for (int depth = 0; depth < BOF_GROUP_DEPTH_MAX && 1 < gid &&
         gid <= MAX_BOARD; depth++) {
        bh = getbcache(gid);
        if (!GROUP_LISTS_BOARDS(bh))
            break;
        if (moderates(p, bh))
            roles |= bh->gid == 1 ? BOF_BBS_GROUP_OP | BOF_BBS_GROUP_LEAD :
                                    BOF_BBS_GROUP_OP;
        if (bh->gid == gid)
            break;
        gid = bh->gid;
    }
    return roles;
}

int
bof_bbs_group_roles(const bof_person_t *p, const bof_community_t *c)
{
    int gid;

    if (!p || !c || !SHM || !bcache || c->bbs_board_id <= 0 ||
        c->bbs_board_id > MAX_BOARD)
        return 0;
    gid = getbcache(c->bbs_board_id)->gid;
    if (gid == c->bbs_board_id)       // a few old groups are in themselves
        return 0;
    return bof_bbs_group_roles_at(p, gid);
}

bof_error_t
bof_bbs_get_community_at(int bbs_board_id, bof_community_t *out)
{
    const boardheader_t *bh;

    if (!out)
        return BOF_ERR_INVALID_BODY_FIELD;
    if (!SHM || !bcache || bbs_board_id <= 0 || bbs_board_id > MAX_BOARD ||
        !(bh = getbcache(bbs_board_id))->brdname[0])
        return BOF_ERR_COULDNT_FIND_COMMUNITY;
    fill_community(bbs_board_id, bh, out);
    return BOF_OK;
}

bof_error_t
bof_bbs_can_read_at(const bof_person_t *person, int bbs_board_id,
                    bof_bbs_rule_t *rule)
{
    const boardheader_t *bh;
    bof_community_t c;

    if (!SHM || !bcache || bbs_board_id <= 0 || bbs_board_id > MAX_BOARD ||
        !(bh = getbcache(bbs_board_id))->brdname[0]) {
        if (rule)
            *rule = BOF_BBS_RULE_NO_COMMUNITY;
        return BOF_ERR_COULDNT_FIND_COMMUNITY;
    }
    // Not zeroed whole (lists call it for every board): the names are
    // left empty, the rest is set.
    c.id = 0;
    c.name[0] = c.title[0] = '\0';
    c.bbs_read_only = c.bbs_post_limit_logins = c.bbs_post_limit_badpost = 0;
    c.nmoderators = 0;
    fill_community_access(bbs_board_id, bh, &c);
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
    if (!SHM || !bcache)
        return BOF_OK;
    skip = req->page > 1 ? (req->page - 1) * req->limit : 0;
    n = SHM->Bnumber;
    for (int bid = 1; bid <= n && out->count < req->limit; bid++) {
        const boardheader_t *bh = getbcache(bid);
        // Not group headers nor empty places; public ones unless asked.
        if (!bh->brdname[0] || (bh->brdattr & BRD_GROUPBOARD))
            continue;
        if (!req->bbs_all && ((bh->brdattr & BRD_HIDE) ||
                              (bh->level && !(bh->brdattr & BRD_POSTMASK))))
            continue;
        if (skip > 0) {
            skip--;
            continue;
        }
        fill_community(bid, bh, &out->communities[out->count]);
        bof_bbs_community_id(bh->brdname,
                             &out->communities[out->count].id);
        out->count++;
    }
    return BOF_OK;
}

static void
fill_person(const userec_t *u, bof_person_t *out)
{
    memset(out, 0, sizeof(*out));
    out->id = (bof_person_id_t)u->person_id;
    strlcpy(out->name, u->userid, sizeof(out->name));
    strlcpy(out->display_name, u->nickname, sizeof(out->display_name));
    out->published = u->firstlogin ? (int64_t)time4_to_time(u->firstlogin) : 0;
    out->admin = (u->userlevel & PERM_SYSOP) != 0;
    out->bbs_local_user = bof_bbs_local_user((int)u->person_id, u->firstlogin);
    out->bbs_perms = u->userlevel;
    out->bbs_numlogindays = u->numlogindays;
    out->bbs_numposts = u->numposts;
    out->bbs_badpost = u->badpost;
    out->show_nsfw = u->over_18;
}

static int
passwd_search(const char *userid)
{
    return searchuser(userid, NULL);
}

static const bof_accounts_ops_t passwd_accounts = {
    passwd_search, passwd_query,
};
static const bof_accounts_ops_t *accounts = &passwd_accounts;

// The person ID of a moderator entry.
static uint32_t
moderator_key(const user_t *u)
{
    return user_person(u);
}

void
bof_accounts_set(const bof_accounts_ops_t *ops)
{
    accounts = ops ? ops : &passwd_accounts;
}

// The account named userid, into u; its person ID, or 0.
static int
load_account(const char *userid, userec_t *u)
{
    int id = accounts->search(userid);
    if (id < 1 || accounts->query(id, u) != 0 || !u->userid[0])
        return 0;
    return id;
}

// The account of person id if it is still the one made at firstlogin.
static int
live_account(int id, uint32_t firstlogin, userec_t *u)
{
    if (id < 1 || accounts->query(id, u) != 0)
        return 0;
    return u->userid[0] && (int)u->person_id == id &&
           (uint32_t)u->firstlogin == firstlogin;
}

bof_error_t
bof_bbs_resolve_person(const bof_person_ref_t *ref, bof_person_t *out)
{
    char name[IDLEN + 1] = "";
    uint32_t firstlogin = 0;
    int id = 0, deleted = 0;
    userec_t u;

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
        firstlogin = (uint32_t)u.firstlogin;
    } else {
        id = ref->id;
        if (accounts->query(id, &u) == 0 && u.userid[0] &&
            (int)u.person_id == id)
            firstlogin = (uint32_t)u.firstlogin;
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
    userec_t u;

    if (!name || !out || !is_validuserid(name))
        return BOF_ERR_INVALID_BODY_FIELD;
    if (load_account(name, &u) <= 0)
        return BOF_ERR_COULDNT_FIND_PERSON;
    fill_person(&u, out);
    return BOF_OK;
}
