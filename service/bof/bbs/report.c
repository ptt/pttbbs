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

// A post as its file keeps it, to free().
static char *
read_post(const bof_post_ref_t *post, size_t *len)
{
    char path[PATHLEN], *raw = NULL;
    struct stat st;
    FILE *fp;

    *len = 0;
    if (bof_bbs_get_post_file(post, path, sizeof(path)) != BOF_OK ||
        !(fp = fopen(path, "r")))
        return NULL;
    if (fstat(fileno(fp), &st) == 0 && (raw = malloc((size_t)st.st_size + 1)))
        *len = fread(raw, 1, (size_t)st.st_size, fp);
    fclose(fp);
    return raw;
}

// The police log and the moderators get what was hidden (raw), as in mbbsd.
static void
tell_hidden(const shim_ctx_t *x, const char *from, const char *title,
            const char *reason, int hidden, const char *raw, size_t len)
{
    char log_title[128], file[BOF_POST_FILE_MAX];
    const size_t head = 512, sz = head + len * 4 + 1;
    char *body = malloc(sz);
    shim_ctx_t log;

    if (!body)
        return;
    bbs_format_policelog_utf8(log_title, sizeof(log_title), body, head,
                              x->person.name, from, x->board.name, title,
                              "隱文", reason, hidden);
    if (len)
        STORAGE_TO_SERVICE_N(raw, len, body + strlen(body), len * 4 + 1);
    if (shim_enter_any(&log, x->person.name, from, BN_POLICELOG) == BOF_OK)
        shim_system_post(&log, site_str_owner_system, 0, log_title, body, file,
                         sizeof(file));
    free(body);

    snprintf(log_title, sizeof(log_title), "[隱文通知] %s", reason);
    for (int i = 0; hidden && i < x->board.nmoderators; i++) {
        bof_bbs_account_t u;
        if (bof_site_get_account((int)x->board.moderators[i], &u) == 0)
            shim_mail_file(u.name, log_title, "", raw, len);
    }
}

int
shim_hide_post(const char *user, const char *from, int32_t post, int hidden,
               const char *reason)
{
    bof_modlog_t m;
    bof_bbs_hide_post_t req = { .hidden = hidden, .reason = reason,
                                .bbs_modlog = &m };
    bof_post_response_t res = { 0 };
    bof_post_t fh;
    shim_ctx_t x;
    char *raw = NULL;
    size_t len = 0;
    int err = shim_enter_post(&x, user, from, post, &req.post, &fh);

    if (err != BOF_OK)
        return err;
    // These follow the posts they are of.
    if (strcmp(x.board.name, BN_ALLPOST) == 0 ||
        strcmp(x.board.name, BN_NEWIDPOST) == 0)
        return BOF_ERR_BBS_NOT_ALLOWED;
    const int moderates = shim_can(&x, BOF_CAN_MODERATE_COMMUNITY) == BOF_OK;
    if ((hidden || !moderates) &&
        (err = bof_person_can(&x.person, BOF_CAN_BBS_HIDE_POST, NULL, NULL)) !=
        BOF_OK)
        return err;
    if (!moderates) {
        // BoF lets only moderators do it; the modlog says it was the police.
        x.actor.bbs_person = NULL;
        x.actor.bbs_role = site_str_police;
        x.actor.bbs_hidden_in_audit = 1;
    }
    bof_modlog_add_post(bof_modlog_init(&m, hidden ? BOF_MODLOG_HIDE_POST :
                                        BOF_MODLOG_UNHIDE_POST), &fh);
    m.reason_audit_only = 1;
    if (hidden)
        raw = read_post(&req.post, &len);
    err = touched(&x, bof_bbs_hide_post(&x.actor, &req, &res));
    if (err == BOF_OK)
        tell_hidden(&x, from, fh.name, reason, hidden, raw, len);
    free(raw);
    return err;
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
