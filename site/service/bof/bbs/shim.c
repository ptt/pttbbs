/*
 * shim.c - what every flow needs of libbof. See shim.h.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "shim_int.h"
#include "bof_gateway.h"

int
shim_open(void)
{
    shim_use_verdicts();
    return bof_gateway_open();
}

const char *
shim_error_at(int i)
{
    return i < BOF_ERR_MAX ? bof_error_name((bof_error_t)i) : "";
}

const char *
shim_error_name(int err)
{
    return bof_error_name((bof_error_t)err);
}

int
shim_person(const char *user, uint64_t *id, char *name, size_t sz)
{
    bof_person_t p;
    int err;

    if (!*user)
        return BOF_ERR_COULDNT_FIND_PERSON;
    if ((err = bof_get_person(user, &p)) != BOF_OK)
        return err;
    *id = p.id;
    strlcpy(name, p.name, sz);
    return BOF_OK;
}

int
shim_person_name(uint64_t id, char *name, size_t sz)
{
    name[0] = '\0';
    if (id == 0 || id > INT32_MAX ||
        person_userid((uint32_t)id, name, sz) != 0 || !name[0])
        return BOF_ERR_COULDNT_FIND_PERSON;
    return BOF_OK;
}

// A board that may not be read is not found: nothing tells it is there.
static int
readable(const bof_person_t *p, const bof_community_t *c)
{
    bof_denial_t why = BOF_DENIED_NONE;
    int err;

    if (c->bbs_attr & (BRD_GROUPBOARD | BRD_SYMBOLIC))
        return BOF_ERR_COULDNT_FIND_COMMUNITY;
    err = bof_person_can(p, BOF_CAN_SEE_COMMUNITY, c, &why);
    return err == BOF_OK && why != BOF_DENIED_NONE ?
        BOF_ERR_COULDNT_FIND_COMMUNITY : err;
}

int
shim_enter_site(shim_ctx_t *x, const char *user, const char *from)
{
    int err;

    memset(x, 0, sizeof(*x));
    if (!*user)
        return BOF_ERR_COULDNT_FIND_PERSON;
    if ((err = shim_get_person(user, &x->person)) != BOF_OK)
        return err;
    x->actor = (bof_actor_t){
        .person_id = x->person.id, .name = x->person.name, .from = from,
        .bbs_local_user = x->person.bbs_local_user, .bbs_person = &x->person,
    };
    return BOF_OK;
}

int
shim_enter_any(shim_ctx_t *x, const char *user, const char *from,
               const char *board)
{
    int err = shim_enter_site(x, user, from);

    return err == BOF_OK ? bof_get_community(board, &x->board) : err;
}

int
shim_enter(shim_ctx_t *x, const char *user, const char *from, const char *board)
{
    int err = shim_enter_any(x, user, from, board);

    return err == BOF_OK ? readable(&x->person, &x->board) : err;
}

int
shim_enter_key(shim_ctx_t *x, const char *user, const char *from,
               const shim_key_t *post, bof_post_ref_t *ref, bof_post_t *fh)
{
    const shim_located_t *at = shim_locate(post);
    int err = at->key_err;

    if (err != BOF_OK ||
        (err = shim_enter(x, user, from, at->key.community)) != BOF_OK ||
        (err = at->find_err) != BOF_OK)
        return err;
    *fh = at->fh;
    *ref = (bof_post_ref_t){
        .community = at->key.community, .bbs_dir = at->found.bbs_dir,
        .bbs_index = at->found.bbs_index, .bbs_header = fh,
    };
    return BOF_OK;
}

int
shim_enter_post(shim_ctx_t *x, const char *user, const char *from, int32_t post,
                bof_post_ref_t *ref, bof_post_t *fh)
{
    const shim_key_t key = { .id = post };

    return shim_enter_key(x, user, from, &key, ref, fh);
}

int
shim_board(const char *user, const char *board, shim_board_t *out)
{
    shim_ctx_t x;
    int err;

    memset(out, 0, sizeof(*out));
    if ((err = shim_enter(&x, user, "", board)) != BOF_OK)
        return err;
    out->id = x.board.bbs_board_id;
    strlcpy(out->name, x.board.name, sizeof(out->name));
    out->can_moderate = shim_can(&x, BOF_CAN_MODERATE_COMMUNITY) == BOF_OK;
    out->petition = !!(x.board.bbs_attr & BRD_PETITION);
    // As the header keeps them: by tens, and from 255 down (0: any).
    out->petition_min_logins = x.board.bbs_petition_limit_logins * 10;
    out->petition_max_badpost = x.board.bbs_petition_limit_badpost ?
        255 - x.board.bbs_petition_limit_badpost : -1;
    return BOF_OK;
}

int
shim_post_id(const char *board, const char *file, int32_t *id)
{
    bof_post_t fh = { 0 };
    bof_post_ref_t ref = { .community = board, .bbs_header = &fh };
    bof_post_id_t pid = 0;
    int err;

    if (!bof_bbs_valid_post_file(file))
        return BOF_ERR_COULDNT_FIND_POST;
    strlcpy(fh.bbs_post_file, file, sizeof(fh.bbs_post_file));
    if ((err = bof_bbs_get_post_id(&ref, &pid)) != BOF_OK)
        return err;
    *id = pid;
    return pid > 0 ? BOF_OK : BOF_ERR_COULDNT_FIND_POST;
}

int
shim_system_post(shim_ctx_t *x, const char *owner, uint16_t modes,
                 const char *title, const char *body, char *file,
                 size_t sz_file)
{
    bof_post_t fh, listed;
    char dir[PATHLEN];
    int err;

    if (!title || !*title)
        return BOF_ERR_INVALID_BODY_FIELD;
    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.creator_name, owner, sizeof(fh.creator_name));
    strlcpy(fh.name, title, sizeof(fh.name));
    fh.bbs_modes |= modes;
    setbfile(dir, x->board.name, FN_DIR);
    bof_create_post_t req = {
        .community = x->board.name, .bbs_dir = dir, .name = title, .bbs_header = &fh,
        .body = body, .bbs_from = x->actor.from,
        .bbs_body_format = BOF_BODY_FORMAT_BBS,
    };
    bof_post_response_t res = { .bbs_header = &listed };
    memset(&listed, 0, sizeof(listed));
    x->actor.bbs_person = NULL;
    err = bof_create_post(&x->actor, &req, &res);
    if (err == BOF_OK) {
        strlcpy(file, listed.bbs_post_file, sz_file);
        setbtotal(x->board.bbs_board_id);
    }
    return err;
}
