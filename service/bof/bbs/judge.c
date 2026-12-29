/*
 * judge.c - what the rules said of who asks, for bof to go by.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 * The rules are in Go (site/policy). Before a call that depends on them, the
 * Go side gets what they have to know (shim_facts()), and leaves the verdicts
 * on that person and target here (shim_judge()), until the call is done. bof
 * asks for them as bof_site_ops_t.can. Anything else is denied: there is no
 * way to ask from here, and bof.svc must not wait for itself.
 */

#include "shim_int.h"
#include "bof_storage.h"

_Static_assert(SHIM_NUM_ABILITIES == BOF_NUM_ABILITIES, "shim.h");

static struct {
    int judged;
    char user[BOF_PERSON_NAME_SIZE];
    bof_person_t person;
    int person_err;
    shim_located_t post;
    int board;                          // its place; 0: none
    char post_file[BOF_POST_FILE_MAX];  // "": none
    uint32_t to;                        // the person it is about; 0: none
    shim_verdicts_t alone, of;          // about nothing, and all of these
    int role;
} now;

int
shim_get_person(const char *user, bof_person_t *out)
{
    if (!now.user[0] || strcmp(user, now.user) != 0)
        return bof_get_person(user, out);
    *out = now.person;
    return now.person_err;
}

static int
locate(const shim_key_t *post, shim_located_t *out)
{
    int err;

    memset(out, 0, sizeof(*out));
    out->asked = *post;
    if (post->id) {
        if ((err = bof_bbs_get_post_key(post->id, &out->key)) != BOF_OK)
            return out->key_err = err;
    } else {
        if (!bof_bbs_valid_post_file(post->file))
            return out->key_err = BOF_ERR_COULDNT_FIND_POST;
        strlcpy(out->key.community, post->board, sizeof(out->key.community));
        strlcpy(out->key.bbs_post_file, post->file,
                sizeof(out->key.bbs_post_file));
    }
    out->found.bbs_header = &out->fh;
    return out->find_err = bof_bbs_find_post(&out->key, &out->found);
}

const shim_located_t *
shim_locate(const shim_key_t *post)
{
    const shim_key_t *was = &now.post.asked;

    // One that was not there may be by now, as after RestorePost.
    if (!now.user[0] || !now.post.fh.bbs_post_file[0] || was->id != post->id ||
        strcmp(was->board, post->board) != 0 ||
        strcmp(was->file, post->file) != 0)
        locate(post, &now.post);
    return &now.post;
}

void
shim_facts(const char *user, const char *board, int board_id,
           const shim_key_t *post, const char *person, shim_facts_t *out)
{
    const bof_post_t *fh = &now.post.fh;
    bof_person_t to;

    shim_done();
    memset(out, 0, sizeof(*out));
    // What fails here fails again in the call, which tells it.
    now.person_err = *user ? (int)bof_get_person(user, &now.person) :
        BOF_ERR_COULDNT_FIND_PERSON;
    strlcpy(now.user, user, sizeof(now.user));
    if (now.person_err == BOF_OK) {
        out->id = (uint32_t)now.person.id;
        strlcpy(out->name, now.person.name, sizeof(out->name));
        out->perms = now.person.bbs_perms;
        out->show_nsfw = now.person.show_nsfw;
        out->published = now.person.published;
        out->numlogindays = now.person.bbs_numlogindays;
        out->badpost = now.person.bbs_badpost;
    }
    if (post) {
        locate(post, &now.post);
        board = now.post.key.community;
        if (now.post.key_err == BOF_OK && now.post.find_err == BOF_OK) {
            strlcpy(now.post_file, fh->bbs_post_file, sizeof(now.post_file));
            out->has_post = 1;
            strlcpy(out->post_creator, fh->creator_name,
                    sizeof(out->post_creator));
            out->post_made_at =
                time4_to_time(get_fhdr_stamp_ts(fh->bbs_post_file));
            out->post_hidden = bof_bbs_post_hidden(fh);
            out->post_locked = bof_bbs_post_locked(fh);
            out->post_deleted = fh->bbs_post_file[0] == '.' ||
                fh->creator_name[0] == '-';
        }
    }
    if (board && *board)
        out->board = now.board = bof_site_find_community(board);
    else if (board_id > 0)
        out->board = now.board = board_id;
    if (person && *person && bof_get_person(person, &to) == BOF_OK) {
        out->to_id = now.to = (uint32_t)to.id;
        out->to_perms = to.bbs_perms;
    }
}

void
shim_judge(const shim_verdicts_t *alone, const shim_verdicts_t *of, int role)
{
    now.alone = *alone;
    now.of = *of;
    now.role = role;
    now.judged = 1;
}

void
shim_done(void)
{
    memset(&now, 0, sizeof(now));
}

// NULL if it was not about this.
static const shim_verdicts_t *
verdicts_on(const bof_actor_t *actor, bof_ability_t ability,
            const bof_target_t *target)
{
    const bof_community_t *c = target->community;

    if (!now.judged || !actor->bbs_person ||
        actor->bbs_person->id != now.person.id)
        return NULL;
    if (c && c->bbs_board_id != now.board)
        return NULL;
    // Only these look at the post, or at the person.
    switch (ability) {
    case BOF_CAN_EDIT_POST:
    case BOF_CAN_DELETE_POST:
    case BOF_CAN_CREATE_COMMENT:
    case BOF_CAN_CREATE_POST_LIKE:
        return target->post && c &&
            strcmp(target->post->bbs_post_file, now.post_file) == 0 ?
            &now.of : NULL;
    case BOF_CAN_EDIT_PERSON:
    case BOF_CAN_CREATE_PRIVATE_MESSAGE:
    case BOF_CAN_CREATE_GROUP_PRIVATE_MESSAGE:
        return !target->person ? &now.alone :
            now.to && (uint32_t)target->person->id == now.to ? &now.of : NULL;
    default:
        return c ? &now.of : &now.alone;
    }
}

static bof_error_t
judged(const bof_actor_t *actor, bof_ability_t ability,
       const bof_target_t *target, bof_denial_t *why)
{
    const shim_verdicts_t *v = verdicts_on(actor, ability, target);

    if (v && ability > BOF_CAN_NOTHING && ability < BOF_NUM_ABILITIES) {
        *why = (bof_denial_t)v->why[ability];
        return (bof_error_t)v->err[ability];
    }
    fprintf(stderr, "[bof.svc] %s was not judged: denied\n",
            bof_ability_name(ability));
    *why = BOF_DENIED_ROLE;
    return BOF_ERR_BBS_NOT_ALLOWED;
}

static const char *
judged_role(const bof_person_t *p, const bof_community_t *c)
{
    const char * const roles[] = {
        [SHIM_ROLE_STAFF] = bof_str_role_staff,
        [SHIM_ROLE_MODERATOR] = bof_str_role_moderator,
        [SHIM_ROLE_GROUP_LEAD] = bof_str_role_group_lead,
        [SHIM_ROLE_GROUP_OP] = bof_str_role_group_op,
        [SHIM_ROLE_BOARD_ADMIN] = bof_str_role_board_admin,
        [SHIM_ROLE_SYSOP] = bof_str_role_sysop,
    };

    return now.judged && p->id == now.person.id &&
        c->bbs_board_id == now.board ? roles[now.role] : bof_str_role_staff;
}

void
shim_use_verdicts(void)
{
    static bof_site_ops_t ops;

    ops = *bof_site.ops;
    ops.can = judged;
    ops.mod_role = judged_role;
    bof_site_set(&ops);
}
