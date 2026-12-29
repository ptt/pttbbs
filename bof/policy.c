/*
 * policy.c - bof (Birds Of Feather): who may do what, for a site that does not
 * say so itself (bof_site_ops_t.can): Lemmy's admins, moderators and bans.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "bof_int.h"

static const char * const abilities[] = {
#define X(id, name) [BOF_CAN_##id] = #name,
    BOF_ABILITIES(X)
#undef X
};
static const char * const denials[] = {
#define X(id, name) [BOF_DENIED_##id] = #name,
    BOF_DENIALS(X)
#undef X
};

const char *
bof_ability_name(bof_ability_t ability)
{
    return ability > BOF_CAN_NOTHING && ability < BOF_NUM_ABILITIES ?
        abilities[ability] : "";
}

const char *
bof_denial_name(bof_denial_t why)
{
    return (unsigned)why < BOF_NUM_DENIALS ? denials[why] : "";
}

static bof_error_t
deny(bof_denial_t *why, bof_denial_t reason, bof_error_t err)
{
    *why = reason;
    return err;
}

int
bof_default_is_moderator(const bof_person_t *p, const bof_community_t *c)
{
    const uint32_t me = p && !p->deleted ? bof_person_key(p) : 0;

    for (int i = 0; c && me && i < c->nmoderators; i++)
        if (c->moderators[i] == me)
            return 1;
    return 0;
}

static bof_error_t
can_post(const bof_person_t *p, const bof_community_t *c, bof_denial_t *why)
{
    int64_t banned;

    if (!bof_person_key(p) || p->deleted)
        return deny(why, BOF_DENIED_ROLE, BOF_ERR_BBS_NOT_ALLOWED);
    if (c->bbs_read_only)
        return deny(why, BOF_DENIED_READ_ONLY, BOF_ERR_BBS_NOT_ALLOWED);
    if (!p->admin && (banned = bof_community_ban_expires_at(p, c)))
        return deny(why, BOF_DENIED_MUTED, banned < 0 ? BOF_ERR_UNKNOWN :
                                             BOF_ERR_BANNED_FROM_COMMUNITY);
    return BOF_OK;
}

bof_error_t
bof_default_can(const bof_actor_t *actor, bof_ability_t ability,
                const bof_target_t *target, bof_denial_t *why)
{
    const bof_person_t *p = actor->bbs_person;
    const bof_community_t *c = target->community;
    const bof_post_t *post = target->post;
    const int admin = p && p->admin && !p->deleted;
    const int moderates = c && (admin || bof_default_is_moderator(p, c));

    // What is of a community, then of a post in it.
    switch (ability) {
    case BOF_CAN_SEE_COMMUNITY:
    case BOF_CAN_CREATE_POST:
    case BOF_CAN_BBS_VOTE_POLL:
    case BOF_CAN_BBS_SIGN_PETITION:
    case BOF_CAN_CREATE_COMMENT:
    case BOF_CAN_CREATE_POST_LIKE:
    case BOF_CAN_EDIT_POST:
    case BOF_CAN_DELETE_POST:
        if (!c)
            return deny(why, BOF_DENIED_NO_COMMUNITY,
                        BOF_ERR_COULDNT_FIND_COMMUNITY);
        if (c->hidden && !moderates)
            return deny(why, BOF_DENIED_HIDDEN,
                        BOF_ERR_COULDNT_FIND_COMMUNITY);
        break;
    default:
        break;
    }

    switch (ability) {
    case BOF_CAN_SEE_COMMUNITY:
        return BOF_OK;
    case BOF_CAN_CREATE_COMMENT:
    case BOF_CAN_CREATE_POST_LIKE:
        if (!post)
            return deny(why, BOF_DENIED_DELETED, BOF_ERR_COULDNT_FIND_POST);
        if ((bof_bbs_post_hidden(post) || bof_bbs_post_locked(post)) &&
            !moderates)
            return deny(why, BOF_DENIED_NO_COMMENTS, BOF_ERR_LOCKED);
        return can_post(p, c, why);
    case BOF_CAN_CREATE_POST:
    case BOF_CAN_BBS_VOTE_POLL:
    case BOF_CAN_BBS_SIGN_PETITION:
        return can_post(p, c, why);
    case BOF_CAN_EDIT_PERSON:
        return admin || (p && target->person && p->bbs_local_user &&
                         p->bbs_local_user == target->person->bbs_local_user) ?
            BOF_OK : deny(why, BOF_DENIED_ROLE, BOF_ERR_NOT_AN_ADMIN);
    case BOF_CAN_CREATE_PRIVATE_MESSAGE:
    case BOF_CAN_CREATE_GROUP_PRIVATE_MESSAGE:
        if (target->person && target->person->deleted)
            return deny(why, BOF_DENIED_RECIPIENT, BOF_ERR_BBS_NOT_ALLOWED);
        return bof_person_key(p) && !p->deleted ? BOF_OK :
            deny(why, BOF_DENIED_ROLE, BOF_ERR_BBS_NOT_ALLOWED);
    case BOF_CAN_EDIT_POST:
        if (moderates)
            return BOF_OK;
        // fall through
    case BOF_CAN_DELETE_POST:
        return p && bof_bbs_is_post_creator(p, post) ? BOF_OK :
            deny(why, BOF_DENIED_ROLE, BOF_ERR_NO_POST_EDIT_ALLOWED);
    case BOF_CAN_MODERATE_COMMUNITY:
    case BOF_CAN_EDIT_COMMUNITY:
    case BOF_CAN_ADD_MOD_TO_COMMUNITY:
    case BOF_CAN_BBS_ANNOUNCE:
        return admin || moderates ? BOF_OK :
            deny(why, BOF_DENIED_ROLE, BOF_ERR_NOT_A_MODERATOR);
    default:
        return admin && *bof_ability_name(ability) ? BOF_OK :
            deny(why, BOF_DENIED_ROLE, BOF_ERR_NOT_AN_ADMIN);
    }
}

int64_t
bof_community_ban_expires_at(const bof_person_t *p, const bof_community_t *c)
{
    if (!p || !c || !is_validuserid(p->name))
        return 0;
    return bof_site_ban_expires(p->name, c->name);
}

const char *
bof_bbs_allowed_title(const bof_person_t *p, const bof_community_t *c,
                      const char *title)
{
    const size_t len = strlen(bof_str_announce);

    if (bof_person_can(p, BOF_CAN_BBS_ANNOUNCE, c, NULL) == BOF_OK)
        return title;
    // Again, so that a stacked prefix cannot leave one behind.
    while (strncmp(title, bof_str_announce, len) == 0) {
        title += len;
        title += strspn(title, " ");
    }
    return title;
}

void
bof_bbs_removed_post_title(const bof_post_t *fh, const char *reason,
                           char *buf, size_t sz)
{
    // As set_safedel_fhdr() makes it: b_quick_acl() of mbbsd takes the
    // author from it.
    snprintf(buf, sz, "%s <%s>%s%s", bof_str_removed_title, fh->creator_name,
             *reason ? ": " : "", reason);
    utf8_safe_trim(buf);
}
