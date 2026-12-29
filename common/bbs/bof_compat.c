/*
 * bof_compat.c - the calls of bof with texts in the encoding of the program
 * (bof_compat.h).
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include <stdarg.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "cmsys.h"
#include "bof_charset.h"
#include "bof_strings.h"
#include "bof_compat.h"
#include "site_policy.h"

static int
ascii(const char *s)
{
    for (; *s; s++)
        if ((unsigned char)*s >= 0x80)
            return 0;
    return 1;
}

char *
bbs_text_to_bof(const char *mb, char *buf, size_t sz)
{
    if (MB_IS_UTF8 || ascii(mb)) {
        strlcpy(buf, mb, sz);
        return buf;
    }
    return MB_TO_UTF8(mb, buf, sz);
}

char *
bbs_text_from_bof(const char *utf8, char *buf, size_t sz)
{
    if (MB_IS_UTF8 || ascii(utf8)) {
        strlcpy(buf, utf8, sz);
        return buf;
    }
    return UTF8_TO_MB(utf8, buf, sz);
}

char *
bbs_text_to_bof_dup(const char *mb)
{
    size_t sz;
    char *s;

    if (!mb)
        return NULL;
    // Big5 takes at most 4 times its bytes in UTF-8 (escapes).
    sz = strlen(mb) * 4 + 1;
    if ((s = malloc(sz)))
        bbs_text_to_bof(mb, s, sz);
    return s;
}

static char *
bbs_text_from_bof_dup(const char *utf8)
{
    size_t sz;
    char *s;

    if (!utf8)
        return NULL;
    // Never longer in Big5.
    sz = strlen(utf8) + 1;
    if ((s = malloc(sz)))
        bbs_text_from_bof(utf8, s, sz);
    return s;
}

/* ------------------------------------------------------------------------
 * The texts of a call, freed after it
 * ------------------------------------------------------------------------ */

#define MAX_TEXTS 40

typedef struct texts_t {
    char *p[MAX_TEXTS];
    int n;
} texts_t;

// mb in UTF-8 until done(); "" if out of memory.
static const char *
in(texts_t *t, const char *mb)
{
    char *s;

    if (!mb || MB_IS_UTF8 || ascii(mb))
        return mb;
    if (t->n >= MAX_TEXTS || !(s = bbs_text_to_bof_dup(mb)))
        return "";
    t->p[t->n++] = s;
    return s;
}

static void
done(texts_t *t)
{
    while (t->n > 0)
        free(t->p[--t->n]);
}

// The actor with its name and where from in UTF-8, into *copy.
static const bof_actor_t *
actor_in(texts_t *t, const bof_actor_t *actor, bof_actor_t *copy)
{
    if (!actor)
        return NULL;
    *copy = *actor;
    copy->name = in(t, actor->name);
    copy->from = in(t, actor->from);
    return copy;
}

// A text field of a struct bof gave back, in place.
#define OUT(field) out_field((field), sizeof(field))
static void
out_field(char *field, size_t sz)
{
    char buf[4096];

    if (MB_IS_UTF8 || ascii(field))
        return;
    bbs_text_from_bof(field, buf, sizeof(buf));
    strlcpy(field, buf, sz);
}

// What bof wrote into tmp, into buf.
static void
out_buf(const char *tmp, char *buf, size_t sz)
{
    bbs_text_from_bof(tmp, buf, sz);
}

/* ------------------------------------------------------------------------
 * Posts
 * ------------------------------------------------------------------------ */

static const bof_create_post_t *
create_post_in(texts_t *t, const bof_create_post_t *req,
               bof_create_post_t *r)
{
    *r = *req;
    r->name = in(t, req->name);
    r->body = in(t, req->body);
    r->bbs_nickname = in(t, req->bbs_nickname);
    r->bbs_from = in(t, req->bbs_from);
    r->bbs_url = in(t, req->bbs_url);
    return r;
}

bof_error_t
bbs_create_post(const bof_actor_t *actor, const bof_create_post_t *req,
                bof_post_response_t *out)
{
    texts_t t = { .n = 0 };
    bof_actor_t a;
    bof_create_post_t r;
    bof_error_t err = bof_create_post(actor_in(&t, actor, &a),
                                      create_post_in(&t, req, &r), out);
    done(&t);
    return err;
}

void
bbs_list_new_post(const bof_actor_t *actor, const bof_create_post_t *req,
                  const bof_post_t *listed)
{
    texts_t t = { .n = 0 };
    bof_actor_t a;
    bof_create_post_t r;

    bof_bbs_list_new_post(actor_in(&t, actor, &a), create_post_in(&t, req, &r),
                          listed);
    done(&t);
}

bof_error_t
bbs_edit_post(const bof_actor_t *actor, const bof_edit_post_t *req,
              bof_post_response_t *out)
{
    texts_t t = { .n = 0 };
    bof_actor_t a;
    bof_edit_post_t r = *req;

    r.name = in(&t, req->name);
    r.body = in(&t, req->body);
    r.bbs_edit_mark = in(&t, req->bbs_edit_mark);
    bof_error_t err = bof_edit_post(actor_in(&t, actor, &a), &r, out);
    done(&t);
    return err;
}

bof_error_t
bbs_remove_post(const bof_actor_t *actor, const bof_remove_post_t *req,
                bof_post_result_t *out)
{
    texts_t t = { .n = 0 };
    bof_actor_t a;
    bof_remove_post_t r = *req;

    r.reason = in(&t, req->reason);
    r.bbs_title = in(&t, req->bbs_title);
    bof_error_t err = bof_remove_post(actor_in(&t, actor, &a), &r, out);
    done(&t);
    return err;
}

bof_error_t
bbs_remove_crosspost(const bof_actor_t *actor,
                     const bof_bbs_remove_crosspost_t *req,
                     bof_post_result_t *out)
{
    texts_t t = { .n = 0 };
    bof_actor_t a;
    bof_bbs_remove_crosspost_t r = *req;

    r.reason = in(&t, req->reason);
    bof_error_t err = bof_bbs_remove_crosspost(actor_in(&t, actor, &a), &r,
                                               out);
    done(&t);
    return err;
}

bof_error_t
bbs_hide_post(const bof_actor_t *actor, const bof_bbs_hide_post_t *req,
              bof_post_response_t *out)
{
    texts_t t = { .n = 0 };
    bof_actor_t a;
    bof_bbs_hide_post_t r = *req;

    r.reason = in(&t, req->reason);
    bof_error_t err = bof_bbs_hide_post(actor_in(&t, actor, &a), &r, out);
    done(&t);
    return err;
}

bof_error_t
bbs_reset_post_score(const bof_actor_t *actor,
                     const bof_bbs_reset_post_score_t *req,
                     bof_post_response_t *out)
{
    texts_t t = { .n = 0 };
    bof_actor_t a;
    bof_bbs_reset_post_score_t r = *req;

    r.reason = in(&t, req->reason);
    bof_error_t err = bof_bbs_reset_post_score(actor_in(&t, actor, &a), &r,
                                               out);
    done(&t);
    return err;
}

bof_error_t
bbs_mask_post(const bof_actor_t *actor, const bof_bbs_mask_post_t *req,
              bof_post_response_t *out)
{
    texts_t t = { .n = 0 };
    bof_actor_t a;
    bof_bbs_mask_post_t r = *req;

    r.pattern = in(&t, req->pattern);
    r.reason = in(&t, req->reason);
    bof_error_t err = bof_bbs_mask_post(actor_in(&t, actor, &a), &r, out);
    done(&t);
    return err;
}

void
bbs_removed_post_title(const bof_post_t *fh, const char *reason, char *buf,
                       size_t sz)
{
    texts_t t = { .n = 0 };
    char tmp[1024];

    bof_bbs_removed_post_title(fh, in(&t, reason), tmp, sizeof(tmp));
    out_buf(tmp, buf, sz);
    done(&t);
}

// What a bof_bbs_format_*() into tmp gave, into buf: its length, or -1.
static int
formatted(int n, const char *tmp, char *buf, size_t sz)
{
    if (n < 0)
        return -1;
    out_buf(tmp, buf, sz);
    return strlen(buf) + 1 < sz ? (int)strlen(buf) : -1;
}

int
bbs_format_post_header(char *buf, size_t sz, const char *author,
                       const char *nickname, const char *community,
                       const char *title, int64_t when)
{
    texts_t t = { .n = 0 };
    size_t tsz = sz * 4 + 1;
    char *tmp = malloc(tsz);
    int n = -1;

    if (tmp)
        n = formatted(bof_bbs_format_post_header(tmp, tsz, in(&t, author),
                                                 in(&t, nickname), community,
                                                 in(&t, title), when),
                      tmp, buf, sz);
    free(tmp);
    done(&t);
    return n;
}

int
bbs_format_post_origin(char *buf, size_t sz, const char *from)
{
    texts_t t = { .n = 0 };
    size_t tsz = sz * 4 + 1;
    char *tmp = malloc(tsz);
    int n = -1;

    if (tmp)
        n = formatted(bof_bbs_format_post_origin(tmp, tsz, in(&t, from)), tmp,
                      buf, sz);
    free(tmp);
    done(&t);
    return n;
}

bof_error_t
bbs_render_markdown(const char *mb_text, char **out_mb)
{
    texts_t t = { .n = 0 };
    char *out = NULL;
    bof_error_t err = bof_bbs_render_markdown(in(&t, mb_text), &out);

    done(&t);
    *out_mb = NULL;
    if (err != BOF_OK)
        return err;
    if (MB_IS_UTF8) {
        *out_mb = out;
        return BOF_OK;
    }
    *out_mb = bbs_text_from_bof_dup(out);
    free(out);
    return *out_mb ? BOF_OK : BOF_ERR_UNKNOWN;
}

/* ------------------------------------------------------------------------
 * Comments
 * ------------------------------------------------------------------------ */

bof_error_t
bbs_create_comment(const bof_actor_t *actor, const bof_create_comment_t *req,
                   bof_comment_response_t *out)
{
    texts_t t = { .n = 0 };
    bof_actor_t a;
    bof_create_comment_t r = *req;

    r.content = in(&t, req->content);
    r.bbs_text = in(&t, req->bbs_text);
    bof_error_t err = bof_create_comment(actor_in(&t, actor, &a), &r, out);
    done(&t);
    return err;
}

bof_error_t
bbs_edit_comment(const bof_actor_t *actor, const bof_edit_comment_t *req,
                 bof_comment_response_t *out)
{
    texts_t t = { .n = 0 };
    bof_actor_t a;
    bof_edit_comment_t r = *req;

    r.bbs_old_content = in(&t, req->bbs_old_content);
    r.content = in(&t, req->content);
    bof_error_t err = bof_edit_comment(actor_in(&t, actor, &a), &r, out);
    done(&t);
    return err;
}

bof_error_t
bbs_delete_comment(const bof_actor_t *actor, const bof_delete_comment_t *req,
                   bof_comment_response_t *out)
{
    texts_t t = { .n = 0 };
    bof_actor_t a;
    bof_delete_comment_t r = *req;

    r.bbs_content = in(&t, req->bbs_content);
    bof_error_t err = bof_delete_comment(actor_in(&t, actor, &a), &r, out);
    done(&t);
    return err;
}

bof_error_t
bbs_remove_comment(const bof_actor_t *actor, const bof_remove_comment_t *req,
                   bof_comment_response_t *out)
{
    texts_t t = { .n = 0 };
    bof_actor_t a;
    bof_remove_comment_t r = *req;

    r.bbs_content = in(&t, req->bbs_content);
    r.reason = in(&t, req->reason);
    bof_error_t err = bof_remove_comment(actor_in(&t, actor, &a), &r, out);
    done(&t);
    return err;
}

bof_error_t
bbs_get_comments(const bof_get_comments_t *req,
                 bof_get_comments_response_t *out)
{
    bof_error_t err = bof_get_comments(req, out);

    for (int i = 0; err == BOF_OK && out->comments && i < out->count; i++) {
        OUT(out->comments[i].content);
        OUT(out->comments[i].bbs_tail);
    }
    return err;
}

bof_error_t
bbs_get_comment_revisions(const bof_get_comment_revisions_t *req,
                          bof_get_comment_revisions_response_t *out)
{
    bof_error_t err = bof_get_comment_revisions(req, out);

    for (int i = 0; err == BOF_OK && out->revisions && i < out->count; i++) {
        OUT(out->revisions[i].reason);
        OUT(out->revisions[i].content);
    }
    return err;
}

bof_error_t
bbs_list_post_revisions(const bof_list_post_revisions_t *req,
                        bof_list_post_revisions_response_t *out)
{
    bof_error_t err = bof_list_post_revisions(req, out);

    for (int i = 0; err == BOF_OK && out->revisions && i < out->count; i++)
        OUT(out->revisions[i].name);
    return err;
}

int
bbs_comment_width(const char *author_shown, int show_from)
{
    texts_t t = { .n = 0 };
    int w = bof_bbs_comment_width(in(&t, author_shown), show_from);

    done(&t);
    return w;
}

void
bbs_format_comment(char *buf, size_t sz, int vote, const char *author_shown,
                   const char *text, const char *from, int64_t when)
{
    texts_t t = { .n = 0 };
    char tmp[2048];

    bof_bbs_format_comment(tmp, sizeof(tmp), vote, in(&t, author_shown),
                           in(&t, text), in(&t, from), when);
    out_buf(tmp, buf, sz);
    done(&t);
}

/* ------------------------------------------------------------------------
 * Reports
 * ------------------------------------------------------------------------ */

static void
report_out(bof_report_t *r)
{
    OUT(r->original_post_name);
    OUT(r->original_comment_text);
    OUT(r->reason);
    OUT(r->original_post_body);
}

bof_error_t
bbs_create_report(const bof_actor_t *actor, const bof_create_report_t *req,
                  bof_report_t *out)
{
    texts_t t = { .n = 0 };
    bof_actor_t a;
    bof_create_report_t r = *req;

    r.bbs_comment_text = in(&t, req->bbs_comment_text);
    r.reason = in(&t, req->reason);
    r.bbs_lines = in(&t, req->bbs_lines);
    bof_error_t err = bof_create_report(actor_in(&t, actor, &a), &r, out);
    done(&t);
    if (err == BOF_OK && out)
        report_out(out);
    return err;
}

bof_error_t
bbs_list_reports(const bof_actor_t *actor, const bof_list_reports_t *req,
                 bof_list_reports_response_t *out)
{
    texts_t t = { .n = 0 };
    bof_actor_t a;
    bof_error_t err = bof_list_reports(actor_in(&t, actor, &a), req, out);

    done(&t);
    for (int i = 0; err == BOF_OK && out->reports && i < out->count; i++)
        report_out(&out->reports[i]);
    return err;
}

/* ------------------------------------------------------------------------
 * Boards
 * ------------------------------------------------------------------------ */

bof_error_t
bbs_edit_settings(const bof_actor_t *actor, const bof_bbs_edit_settings_t *req)
{
    texts_t t = { .n = 0 };
    bof_actor_t a;
    bof_bbs_edit_settings_t r = *req;

    r.title = in(&t, req->title);
    r.cooldown_reason = in(&t, req->cooldown_reason);
    bof_error_t err = bof_bbs_edit_settings(actor_in(&t, actor, &a), &r);
    done(&t);
    return err;
}

void
bbs_format_policelog(char *title, size_t tsz, char *body, size_t bsz,
                     const char *user, const char *from, const char *bname,
                     const char *atitle, const char *action,
                     const char *reason, int toggle)
{
    texts_t t = { .n = 0 };
    char utitle[512], ubody[2048];

    bbs_format_policelog_utf8(utitle, sizeof(utitle), ubody, sizeof(ubody),
                              user, from, bname, in(&t, atitle), in(&t, action),
                              in(&t, reason), toggle);
    done(&t);
    SERVICE_TO_MB(utitle, title, tsz);
    SERVICE_TO_MB(ubody, body, bsz);
}

const bof_bbs_setting_t *
bbs_get_setting(uint32_t attr)
{
    // The settings are few and fixed: each converted once, kept on demand.
    static bof_bbs_setting_t *kept;
    static int nkept;
    const bof_bbs_setting_t *s = bof_bbs_get_setting(attr);

    if (!s || MB_IS_UTF8)
        return s;
    for (int i = 0; i < nkept; i++)
        if (kept[i].bbs_attr == attr)
            return &kept[i];
    bof_bbs_setting_t *p = realloc(kept, (size_t)(nkept + 1) * sizeof(*p));
    if (!p)
        return s;
    kept = p;
    kept[nkept] = (bof_bbs_setting_t){
        .bbs_attr = s->bbs_attr,
        .label = bbs_text_from_bof_dup(s->label),
        .on = bbs_text_from_bof_dup(s->on),
        .off = bbs_text_from_bof_dup(s->off),
    };
    return &kept[nkept++];
}

char *
bbs_petition_limits(const bof_community_t *community, char *buf, size_t sz)
{
    char tmp[256];

    bof_bbs_petition_limits(community, tmp, sizeof(tmp));
    out_buf(tmp, buf, sz);
    return buf;
}

int
bbs_post_type_name(const char *line, char *out, size_t sz)
{
    texts_t t = { .n = 0 };
    char tmp[sizeof(bof_bbs_post_tag_name_t) * 2];
    int r = bof_bbs_post_tag_name(in(&t, line), tmp, sizeof(tmp));

    out_buf(tmp, out, sz);
    done(&t);
    return r;
}

int
bbs_get_post_types(const char *community, bof_bbs_post_tag_name_t *out)
{
    int n = bof_bbs_get_post_tags(community, out);

    for (int i = 0; i < n; i++)
        OUT(out[i]);
    return n;
}

/* ------------------------------------------------------------------------
 * Accounts
 * ------------------------------------------------------------------------ */

bof_error_t
bbs_set_perms(const bof_actor_t *actor, const bof_bbs_set_perms_t *req,
              uint32_t *after)
{
    texts_t t = { .n = 0 };
    bof_actor_t a;
    bof_bbs_set_perms_t r = *req;

    r.reason = in(&t, req->reason);
    bof_error_t err = site_set_perms(actor_in(&t, actor, &a), &r, after);
    done(&t);
    return err;
}

bof_error_t
bbs_set_roles(const bof_actor_t *actor, const bof_bbs_set_perms_t *req,
              uint32_t *after)
{
    texts_t t = { .n = 0 };
    bof_actor_t a;
    bof_bbs_set_perms_t r = *req;

    r.reason = in(&t, req->reason);
    bof_error_t err = bof_bbs_set_roles(actor_in(&t, actor, &a), &r, after);
    done(&t);
    return err;
}

bof_error_t
bbs_set_registration(const bof_actor_t *actor,
                     const bof_bbs_set_registration_t *req,
                     uint32_t *level_after)
{
    texts_t t = { .n = 0 };
    bof_actor_t a;
    bof_bbs_set_registration_t r = *req;

    r.email = in(&t, req->email);
    r.justify = in(&t, req->justify);
    r.realname = in(&t, req->realname);
    r.address = in(&t, req->address);
    r.career = in(&t, req->career);
    r.reason = in(&t, req->reason);
    bof_error_t err = bof_bbs_set_registration(actor_in(&t, actor, &a), &r,
                                               level_after);
    done(&t);
    return err;
}

bof_error_t
bbs_save_settings(const bof_actor_t *actor, const bof_bbs_save_settings_t *req)
{
    texts_t t = { .n = 0 };
    bof_actor_t a;
    bof_bbs_save_settings_t r = *req;

    r.display_name = in(&t, req->display_name);
    r.myangel = in(&t, req->myangel);
    bof_error_t err = bof_bbs_save_settings(actor_in(&t, actor, &a), &r);
    done(&t);
    return err;
}

bof_error_t
bbs_adjust(const bof_actor_t *actor, const bof_bbs_adjust_t *req,
           bof_bbs_counters_t *out)
{
    texts_t t = { .n = 0 };
    bof_actor_t a;
    bof_bbs_adjust_t r = *req;

    r.lasthost = in(&t, req->lasthost);
    r.reason = in(&t, req->reason);
    bof_error_t err = bof_bbs_adjust(actor_in(&t, actor, &a), &r, out);
    done(&t);
    if (err == BOF_OK && out)
        OUT(out->lasthost);
    return err;
}

bof_error_t
bbs_transfer(const bof_actor_t *actor, const bof_bbs_transfer_t *req,
             int64_t *before, int64_t *after)
{
    texts_t t = { .n = 0 };
    bof_actor_t a;
    bof_bbs_transfer_t r = *req;

    r.reason = in(&t, req->reason);
    bof_error_t err = bof_bbs_transfer(actor_in(&t, actor, &a), &r, before,
                                       after);
    done(&t);
    return err;
}

/* ------------------------------------------------------------------------
 * Mails
 * ------------------------------------------------------------------------ */

static void
private_message_in(texts_t *t, const bof_create_private_message_t *req,
                   bof_create_private_message_t *r)
{
    *r = *req;
    r->bbs_title = in(t, req->bbs_title);
    r->bbs_owner = in(t, req->bbs_owner);
    r->bbs_creator = in(t, req->bbs_creator);
    r->bbs_recipient = in(t, req->bbs_recipient);
}

bof_error_t
bbs_create_private_message(const bof_actor_t *actor,
                           const bof_create_private_message_t *req,
                           bof_private_message_t *out)
{
    texts_t t = { .n = 0 };
    bof_actor_t a;
    bof_create_private_message_t r;

    private_message_in(&t, req, &r);
    bof_error_t err = bof_create_private_message(actor_in(&t, actor, &a), &r,
                                                 out);
    done(&t);
    return err;
}

bof_error_t
bbs_mail_end(bof_bbs_mail_t *m, const bof_actor_t *actor,
             bof_create_private_message_t *req, bof_private_message_t *out)
{
    texts_t t = { .n = 0 };
    bof_actor_t a;
    bof_create_private_message_t r;

    private_message_in(&t, req, &r);
    bof_error_t err = bof_bbs_mail_end(m, actor_in(&t, actor, &a), &r, out);
    done(&t);
    return err;
}

int
bbs_mail_to(bof_bbs_mail_t *m, const char *recipient, const char *owner,
            const char *title, uint16_t filemode)
{
    texts_t t = { .n = 0 };
    int r = bof_bbs_mail_to(m, recipient, in(&t, owner), in(&t, title),
                            filemode);

    done(&t);
    return r;
}

/* ------------------------------------------------------------------------
 * The modlog
 * ------------------------------------------------------------------------ */

// The arguments of the actions (BOF_MODLOG_ACTIONS).
static const char * const action_args[] = {
#define BOF_X(code, name, args) [BOF_MODLOG_##code] = args,
    BOF_MODLOG_ACTIONS(BOF_X)
#undef BOF_X
};

bof_modlog_t *
bbs_modlog_init(bof_modlog_t *m, bof_modlog_action_t action, ...)
{
    texts_t t = { .n = 0 };
    const char *args = (unsigned)action < BOF_MODLOG_NACTIONS ?
        action_args[action] : "";
    const char *s[2] = { NULL, NULL };
    int d[2] = { 0, 0 };
    va_list ap;

    va_start(ap, action);
    for (int i = 0; i < 2 && args[i]; i++) {
        if (args[i] == 's')
            s[i] = in(&t, va_arg(ap, const char *));
        else
            d[i] = va_arg(ap, int);
    }
    va_end(ap);
    if (!strcmp(args, "s"))
        bof_modlog_init(m, action, s[0]);
    else if (!strcmp(args, "d"))
        bof_modlog_init(m, action, d[0]);
    else if (!strcmp(args, "ss"))
        bof_modlog_init(m, action, s[0], s[1]);
    else if (!strcmp(args, "sd"))
        bof_modlog_init(m, action, s[0], d[1]);
    else
        bof_modlog_init(m, action);
    done(&t);
    return m;
}

#define MODLOG_FIELD_SIZE (sizeof(((bof_modlog_t *)0)->fields))

void
bbs_modlog_add(bof_modlog_t *m, const char *label, const char *fmt, ...)
{
    texts_t t = { .n = 0 };
    char value[MODLOG_FIELD_SIZE];
    va_list ap;

    va_start(ap, fmt);
    vsnprintf(value, sizeof(value), fmt, ap);
    va_end(ap);
    bof_modlog_add(m, in(&t, label), "%s", in(&t, value));
    done(&t);
}

void
bbs_modlog_set_field(bof_modlog_t *m, const char *label, const char *fmt, ...)
{
    texts_t t = { .n = 0 };
    char value[MODLOG_FIELD_SIZE];
    va_list ap;

    va_start(ap, fmt);
    vsnprintf(value, sizeof(value), fmt, ap);
    va_end(ap);
    bof_modlog_set_field(m, in(&t, label), "%s", in(&t, value));
    done(&t);
}

void
bbs_modlog_add_audit(bof_modlog_t *m, const char *label, const char *fmt, ...)
{
    texts_t t = { .n = 0 };
    char value[MODLOG_FIELD_SIZE];
    va_list ap;

    va_start(ap, fmt);
    vsnprintf(value, sizeof(value), fmt, ap);
    va_end(ap);
    bof_modlog_add_audit(m, in(&t, label), "%s", in(&t, value));
    done(&t);
}

void
bbs_modlog_add_change(bof_modlog_t *m, const char *label, const char *from,
                      const char *to)
{
    texts_t t = { .n = 0 };

    bof_modlog_add_change(m, in(&t, label), in(&t, from), in(&t, to));
    done(&t);
}

void
bbs_modlog_set_change(bof_modlog_t *m, const char *label, const char *from,
                      const char *to)
{
    texts_t t = { .n = 0 };

    bof_modlog_set_change(m, in(&t, label), in(&t, from), in(&t, to));
    done(&t);
}

typedef void (*flags_fn)(bof_modlog_t *, const char *, uint32_t, uint32_t,
                         const char * const *, int);

static void
modlog_flags(flags_fn fn, bof_modlog_t *m, const char *label, uint32_t from,
             uint32_t to, const char * const *names, int nnames)
{
    texts_t t = { .n = 0 };
    const char *u[32];

    if (nnames > 32)
        nnames = 32;
    // Only those changed are shown.
    for (int i = 0; i < nnames; i++)
        u[i] = ((from ^ to) >> i & 1) ? in(&t, names[i]) : names[i];
    fn(m, in(&t, label), from, to, u, nnames);
    done(&t);
}

void
bbs_modlog_add_flags(bof_modlog_t *m, const char *label, uint32_t from,
                     uint32_t to, const char * const *names, int nnames)
{
    modlog_flags(bof_modlog_add_flags, m, label, from, to, names, nnames);
}

void
bbs_modlog_set_flags(bof_modlog_t *m, const char *label, uint32_t from,
                     uint32_t to, const char * const *names, int nnames)
{
    modlog_flags(bof_modlog_set_flags, m, label, from, to, names, nnames);
}

int
bbs_modlog_format(const bof_actor_t *actor, const char *reason,
                  int reason_audit_only, const bof_modlog_t *m, char **msg,
                  char **amsg)
{
    texts_t t = { .n = 0 };
    bof_actor_t a;
    char *u = NULL, *au = NULL;
    int r = bof_modlog_format(actor_in(&t, actor, &a), in(&t, reason),
                              reason_audit_only, m, &u, &au);

    done(&t);
    if (r < 0 || MB_IS_UTF8) {
        *msg = u;
        *amsg = au;
        return r;
    }
    *msg = bbs_text_from_bof_dup(u);
    *amsg = bbs_text_from_bof_dup(au);
    free(u);
    free(au);
    if ((u && !*msg) || (au && !*amsg)) {
        free(*msg);
        free(*amsg);
        *msg = *amsg = NULL;
        return -1;
    }
    return r;
}

int
bbs_modlog_write(const char *community, const bof_actor_t *actor,
                 const char *reason, int reason_audit_only,
                 const bof_modlog_t *m)
{
    texts_t t = { .n = 0 };
    bof_actor_t a;
    int r = bof_modlog_write(community, actor_in(&t, actor, &a),
                             in(&t, reason), reason_audit_only, m);

    done(&t);
    return r;
}
