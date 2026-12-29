/*
 * report.c - reports, and the states moderators give posts. See shim.h.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "shim_int.h"

static void
give_report(const bof_report_t *r, shim_report_t *out)
{
    out->id = r->id;
    out->type = r->type;
    out->published = r->published;
    out->updated = r->updated;
    out->resolved = r->resolved;
    out->floor = r->bbs_floor;
    strlcpy(out->creator, r->creator, sizeof(out->creator));
    strlcpy(out->resolver, r->resolver, sizeof(out->resolver));
    strlcpy(out->board, r->bbs_community, sizeof(out->board));
    strlcpy(out->file, r->bbs_post_file, sizeof(out->file));
    strlcpy(out->post_name, r->original_post_name, sizeof(out->post_name));
    strlcpy(out->comment, r->original_comment_text, sizeof(out->comment));
    strlcpy(out->reason, r->reason, sizeof(out->reason));
}

int
shim_create_report(const char *user, const char *from, int32_t post, int floor,
                   const char *comment, const char *reason, shim_report_t *out)
{
    bof_create_report_t req = { .bbs_floor = floor, .bbs_comment_text = comment,
                                .reason = reason };
    bof_report_t r = { 0 };
    bof_post_t fh;
    shim_ctx_t x;
    int err;

    memset(out, 0, sizeof(*out));
    if ((err = shim_enter_post(&x, user, from, post, &req.post, &fh)) != BOF_OK ||
        (err = bof_create_report(&x.actor, &req, &r)) != BOF_OK)
        return err;
    give_report(&r, out);
    return BOF_OK;
}

int
shim_resolve_report(const char *user, const char *from, const char *board,
                    int type, int32_t id, int resolved, shim_report_t *out)
{
    bof_report_t r = { 0 };
    shim_ctx_t x;
    int err;

    memset(out, 0, sizeof(*out));
    if ((err = shim_enter(&x, user, from, board)) != BOF_OK)
        return err;
    bof_resolve_report_t req = { .community = x.board.name, .type = type,
                                 .report_id = id, .resolved = resolved };
    if ((err = bof_resolve_report(&x.actor, &req, &r)) != BOF_OK)
        return err;
    give_report(&r, out);
    return BOF_OK;
}

// Lists made of the records of a board (by score, marks, ...) are to be made
// again, as mbbsd's post_record_changed() has it.
static int
touched(const shim_ctx_t *x, int err)
{
    if (err == BOF_OK)
        board_touch_sr(x->board.bbs_board_id, time(NULL));
    return err;
}

int
shim_feature_post(const char *user, const char *from, int32_t post, int featured)
{
    bof_feature_post_t req = { .featured = featured };
    bof_post_response_t res = { 0 };
    bof_post_t fh;
    shim_ctx_t x;
    int err = shim_enter_post(&x, user, from, post, &req.post, &fh);

    return err == BOF_OK ? touched(&x, bof_feature_post(&x.actor, &req, &res)) : err;
}

int
shim_lock_post(const char *user, const char *from, int32_t post, int locked)
{
    bof_lock_post_t req = { .locked = locked };
    bof_post_response_t res = { 0 };
    bof_post_t fh;
    shim_ctx_t x;
    int err = shim_enter_post(&x, user, from, post, &req.post, &fh);

    return err == BOF_OK ? touched(&x, bof_lock_post(&x.actor, &req, &res)) : err;
}

// The FILE_* of a mode by its name; 0 if there is none.
static uint16_t
mode_of(const char *name)
{
    static const struct {
        const char *name;
        uint16_t mode;
    } modes[] = {
        { "marked", BOF_POST_FLAG_BBS_MARKED },
        { "solved", BOF_POST_FLAG_SOLVED },
        { "suspicious", BOF_POST_FLAG_BBS_SUSPICIOUS },
    };

    for (size_t i = 0; i < sizeof(modes) / sizeof(modes[0]); i++)
        if (strcmp(modes[i].name, name) == 0)
            return modes[i].mode;
    return 0;
}

int
shim_set_post_modes(const char *user, const char *from, int32_t post,
                    char **modes, int non, int noff)
{
    bof_bbs_set_post_modes_t req = { 0 };
    bof_post_response_t res = { 0 };
    bof_post_t fh;
    shim_ctx_t x;
    int err;

    for (int i = 0; i < non + noff; i++) {
        uint16_t m = mode_of(modes[i]);
        if (!m)
            return BOF_ERR_INVALID_BODY_FIELD;
        if (i < non)
            req.enable |= m;
        else
            req.disable |= m;
    }
    err = shim_enter_post(&x, user, from, post, &req.post, &fh);
    return err == BOF_OK ? touched(&x, bof_bbs_set_post_modes(&x.actor, &req, &res)) : err;
}
