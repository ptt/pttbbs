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
    return bof_gateway_open();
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
    bof_bbs_rule_t rule = BOF_BBS_RULE_NONE;
    int err;

    if (c->bbs_attr & (BRD_GROUPBOARD | BRD_SYMBOLIC))
        return BOF_ERR_COULDNT_FIND_COMMUNITY;
    err = bof_bbs_can_read(p, c, &rule);
    return err == BOF_OK && rule != BOF_BBS_RULE_NONE ?
        BOF_ERR_COULDNT_FIND_COMMUNITY : err;
}

// How the modlog of a board shows p, as modlog_role() of mbbsd.
static const char *
role_in(const bof_person_t *p, const bof_community_t *c)
{
    if (bof_bbs_is_moderator(p, c))
        return "板主";
    if (!(p->bbs_perms & (PERM_SYSOP | PERM_BOARDS))) {
        int roles = bof_bbs_group_roles(p, c);
        if (roles & BOF_BBS_GROUP_LEAD)
            return "群組長";
        if (roles & BOF_BBS_GROUP_OP)
            return "小組長";
    }
    if (p->bbs_perms & PERM_BOARDS)
        return "看板總管";
    if (p->bbs_perms & PERM_SYSOP)
        return "站長";
    return "管理人員";
}

int
shim_enter_any(shim_ctx_t *x, const char *user, const char *from,
               const char *board)
{
    int err;

    memset(x, 0, sizeof(*x));
    if (!*user)
        return BOF_ERR_COULDNT_FIND_PERSON;
    if ((err = bof_get_person(user, &x->person)) != BOF_OK)
        return err;
    x->actor = (bof_actor_t){
        .person_id = x->person.id, .name = x->person.name, .from = from,
        .bbs_local_user = x->person.bbs_local_user, .bbs_person = &x->person,
    };
    if ((err = bof_get_community(board, &x->board)) != BOF_OK)
        return err;
    x->actor.bbs_role = role_in(&x->person, &x->board);
    return BOF_OK;
}

int
shim_enter(shim_ctx_t *x, const char *user, const char *from, const char *board)
{
    int err = shim_enter_any(x, user, from, board);

    return err == BOF_OK ? readable(&x->person, &x->board) : err;
}

int
shim_enter_post(shim_ctx_t *x, const char *user, const char *from, int32_t post,
                bof_post_ref_t *ref, fileheader_t *fh)
{
    static bof_post_key_t key;      // one call at a time
    static bof_found_post_t found;
    int err;

    memset(&found, 0, sizeof(found));
    found.bbs_header = fh;
    if ((err = bof_bbs_get_post_key(post, &key)) != BOF_OK ||
        (err = shim_enter(x, user, from, key.community)) != BOF_OK ||
        (err = bof_bbs_find_post(&key, &found)) != BOF_OK)
        return err;
    *ref = (bof_post_ref_t){
        .community = key.community, .bbs_dir = found.bbs_dir,
        .bbs_index = found.bbs_index, .bbs_header = fh,
    };
    return BOF_OK;
}

int
shim_board(const char *user, const char *board, shim_board_t *out)
{
    shim_ctx_t x;
    int err;

    memset(out, 0, sizeof(*out));
    if ((err = shim_enter(&x, user, "", board)) != BOF_OK)
        return err;
    const boardheader_t *bh = getbcache(x.board.bbs_board_id);
    out->id = x.board.bbs_board_id;
    strlcpy(out->name, x.board.name, sizeof(out->name));
    out->can_moderate = bof_bbs_may_moderate(&x.person, &x.board);
    out->petition = !!(x.board.bbs_attr & BRD_PETITION);
    // As the header keeps them: by tens, and from 255 down (0: any).
    out->petition_min_logins = (int)bh->petition_limit_logins * 10;
    out->petition_max_badpost = bh->petition_limit_badpost ?
        255 - (int)bh->petition_limit_badpost : -1;
    return BOF_OK;
}

int
shim_post_id(const char *board, const char *file, int32_t *id)
{
    fileheader_t fh = { 0 };
    bof_post_ref_t ref = { .community = board, .bbs_header = &fh };
    bof_post_id_t pid = 0;
    int err;

    if (!bof_bbs_valid_post_file(file))
        return BOF_ERR_COULDNT_FIND_POST;
    strlcpy(fh.filename, file, sizeof(fh.filename));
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
    fileheader_t fh, listed;
    char dir[PATHLEN], *stored;
    size_t sz = strlen(body) + 1;
    int err;

    if (!title || !*title)
        return BOF_ERR_INVALID_BODY_FIELD;
    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.owner, owner, sizeof(fh.owner));
    strlcpy(fh.title, title, sizeof(fh.title));
    fh.filemode |= modes;
    setbfile(dir, x->board.name, FN_DIR);
    if (!(stored = malloc(sz)))
        return BOF_ERR_COULDNT_CREATE_POST;
    mb_to_storage(body, stored, sz);
    bof_create_post_t req = {
        .community = x->board.name, .bbs_dir = dir, .name = title, .bbs_header = &fh,
        .body = stored, .bbs_from = x->actor.from,
        .bbs_body_format = BOF_BODY_FORMAT_BBS,
    };
    bof_post_response_t res = { .bbs_header = &listed };
    memset(&listed, 0, sizeof(listed));
    x->actor.bbs_person = NULL;
    err = bof_create_post(&x->actor, &req, &res);
    free(stored);
    if (err == BOF_OK) {
        strlcpy(file, listed.filename, sz_file);
        setbtotal(x->board.bbs_board_id);
    }
    return err;
}
