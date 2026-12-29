/*
 * person.c - bof (Birds Of Feather): the person.svc backend of the
 * accounts (bof_person_svc).
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 * person.svc keeps the accounts and writes the person SHM, which the BBS
 * reads; each change is one request to it.
 */

#include "../bof_int.h"
#include "bof_storage.h"

// The bof error for what person.svc answered (person_svc_last_error()).
static bof_error_t
svc_error(void)
{
    const char *e = person_svc_last_error();
    if (!strcmp(e, "couldnt_find_person"))
        return BOF_ERR_COULDNT_FIND_PERSON;
    if (!strcmp(e, "invalid_body_field") || !strcmp(e, "bad_request"))
        return BOF_ERR_INVALID_BODY_FIELD;
    if (!strcmp(e, "bbs_person_unavailable"))
        return BOF_ERR_BBS_PERSON_UNAVAILABLE;
    if (!strcmp(e, "bbs_insufficient_money"))
        return BOF_ERR_BBS_INSUFFICIENT_MONEY;
    if (!strcmp(e, "user_already_exists"))
        return BOF_ERR_USER_ALREADY_EXISTS;
    if (!strcmp(e, "incorrect_totp_token"))
        return BOF_ERR_INCORRECT_TOTP_TOKEN;
    if (!strcmp(e, "bbs_no_2fa"))
        return BOF_ERR_BBS_NO_2FA;
    if (!strcmp(e, "bbs_registration_limit"))
        return BOF_ERR_BBS_REGISTRATION_LIMIT;
    if (!strcmp(e, "bbs_too_many_users"))
        return BOF_ERR_BBS_TOO_MANY_USERS;
    if (!strcmp(e, "email_already_exists"))
        return BOF_ERR_EMAIL_ALREADY_EXISTS;
    if (!strcmp(e, "bbs_email_blocked"))
        return BOF_ERR_BBS_EMAIL_BLOCKED;
    return BOF_ERR_COULDNT_UPDATE_USER;
}

static bof_error_t
svc_set_perms(void *ctx GCC_UNUSED, const bof_person_t *who, uint32_t set, uint32_t clear,
              const char *reason, uint32_t *after)
{
    uint32_t b;
    return person_svc_perms((uint32_t)who->id, set, clear, reason, &b, after) < 0 ?
           svc_error() : BOF_OK;
}

static bof_error_t
svc_set_roles(void *ctx GCC_UNUSED, const bof_person_t *who, uint32_t set, uint32_t clear,
              uint32_t *after)
{
    return person_svc_change_role((uint32_t)who->id, set, clear, after) < 0 ?
           svc_error() : BOF_OK;
}

static bof_error_t
svc_set_2fa(void *ctx GCC_UNUSED, const bof_person_t *who, uint8_t mode)
{
    return person_svc_set_2fa((uint32_t)who->id, mode) < 0 ? svc_error() : BOF_OK;
}

static const char *
to_storage(const char *s, char *buf, size_t sz)
{
    if (!s || !NEED_STORAGE_CONV)
        return s;
    mb_to_storage(s, buf, sz);
    return buf;
}

static bof_error_t
svc_set_registration(void *ctx GCC_UNUSED, const bof_person_t *who,
                     const bof_bbs_set_registration_t *r, uint32_t *level_after)
{
    char justify[sizeof(((userec_t *)0)->justify)];
    char realname[sizeof(((userec_t *)0)->realname)];
    char address[sizeof(((userec_t *)0)->address)];
    char career[sizeof(((userec_t *)0)->career)];
    person_registration_t p = {
        .email = r->email,
        .justify = to_storage(r->justify, justify, sizeof(justify)),
        .realname = to_storage(r->realname, realname, sizeof(realname)),
        .address = to_storage(r->address, address, sizeof(address)),
        .career = to_storage(r->career, career, sizeof(career)),
        .ua_version = r->ua_version, .perm_set = r->perm_set,
        .perm_clear = r->perm_clear,
    };
    // The bits of the two are the same, field by field.
    _Static_assert(BOF_BBS_REG_EMAIL == PERSON_REG_EMAIL &&
                   BOF_BBS_REG_UA_VERSION == PERSON_REG_UA_VERSION &&
                   BOF_BBS_REG_EMAIL_VERIFIED == PERSON_REG_EMAIL_VERIFIED, "reg");
    p.set = r->set;
    return person_svc_set_registration((uint32_t)who->id, &p, r->reason, level_after) < 0 ?
           svc_error() : BOF_OK;
}

static bof_error_t
svc_save_settings(void *ctx GCC_UNUSED, const bof_person_t *who,
                  const bof_bbs_save_settings_t *s)
{
    char nickname[sizeof(((userec_t *)0)->nickname)];
    person_settings_t p = {
        .set = s->set,
        .nickname = to_storage(s->display_name, nickname, sizeof(nickname)),
        .myangel = s->myangel,
        .uflag_set = s->uflag_set, .uflag_clear = s->uflag_clear,
        .loginview = s->loginview, .show_nsfw = s->show_nsfw,
        .signature = s->signature,
        .comment_theme = s->comment_theme, .pager = s->pager,
        .invisible = s->invisible, .timesetangel = s->timesetangel,
        .timeplayangel = s->timeplayangel,
        .chess_elo_rating = s->chess_elo_rating, .exmailbox = s->exmailbox,
    };
    _Static_assert(BOF_BBS_ST_DISPLAY_NAME == PERSON_ST_NICKNAME &&
                   BOF_BBS_ST_ELO == PERSON_ST_ELO, "settings");
    memcpy(p.five, s->five, sizeof(p.five));
    memcpy(p.chc, s->chc, sizeof(p.chc));
    return person_svc_set_settings((uint32_t)who->id, &p) < 0 ? svc_error() : BOF_OK;
}

static bof_error_t
svc_adjust(void *ctx GCC_UNUSED, const bof_person_t *who, const bof_bbs_adjust_t *a,
           bof_bbs_counters_t *out)
{
    person_adjust_t p = {
        .money = a->money, .clamp = a->clamp, .badpost = a->badpost,
        .vl_count = a->vl_count, .numposts = a->numposts,
        .numlogindays = a->numlogindays, .set = a->set, .money_v = a->money_v,
        .badpost_v = a->badpost_v, .vl_count_v = a->vl_count_v,
        .numposts_v = a->numposts_v, .numlogindays_v = a->numlogindays_v,
        .timeviolatelaw = a->timeviolatelaw,
        .timeremovebadpost = a->timeremovebadpost,
        .lastlogin = a->lastlogin, .lastseen = a->lastseen,
        .lasthost = a->lasthost,
    };
    _Static_assert(BOF_BBS_SET_MONEY == PERSON_SET_MONEY &&
                   BOF_BBS_SET_LASTHOST == PERSON_SET_LASTHOST, "adjust");
    userec_t u = { 0 };
    int64_t before = 0;
    if (person_svc_adjust((uint32_t)who->id, &p, a->reason, &u, &before) < 0)
        return svc_error();
    if (out) {
        bof_counters_of(&u, out);
        out->money_before = before;
    }
    return BOF_OK;
}

static bof_error_t
svc_get_counters(void *ctx GCC_UNUSED, const bof_person_t *who, bof_bbs_counters_t *out)
{
    userec_t u = { 0 };
    if (person_svc_counters((uint32_t)who->id, &u) < 0)
        return svc_error();
    bof_counters_of(&u, out);
    out->money_before = out->money;
    return BOF_OK;
}

static bof_error_t
svc_set_password(void *ctx GCC_UNUSED, const bof_person_t *who, const char *userid,
                 const char *fhash, const char *bhash)
{
    return person_svc_set_password((uint32_t)who->id, userid, fhash, bhash) < 0 ?
           svc_error() : BOF_OK;
}

static bof_error_t
svc_rename_account(void *ctx GCC_UNUSED, const bof_person_t *who, const char *from,
                   const char *to, unsigned flags)
{
    int f = ((flags & BOF_BBS_RENAME_LOOKALIKE) ? PERSON_RENAME_LOOKALIKE : 0) |
            ((flags & BOF_BBS_RENAME_RELEASE) ? PERSON_RENAME_RELEASE : 0);
    return person_svc_rename((uint32_t)who->id, from, to, f) < 0 ?
           svc_error() : BOF_OK;
}

static bof_error_t
svc_register_account(void *ctx GCC_UNUSED, const userec_t *u, const char *ip,
                     int *person_id)
{
    userec_t su;
    uint32_t id = 0;

    if (NEED_STORAGE_CONV) {
        su = *u;
        userec_mem_to_storage(&su);
        u = &su;
    }
    if (person_svc_register(u, ip, &id) < 0)
        return svc_error();
    *person_id = (int)id;
    return BOF_OK;
}

static bof_error_t
svc_enable_2fa(void *ctx GCC_UNUSED, const bof_person_t *who, const char *userid GCC_UNUSED,
               const bof_bbs_enable_2fa_t *req)
{
    int n = 0;
    while (n < BOF_BBS_BACKUP_CODES && req->bbs_backup_codes[n])
        n++;
    return person_svc_enable_2fa((uint32_t)who->id, req->mode, req->totp_secret,
                                 req->bbs_backup_codes, n) < 0 ?
           svc_error() : BOF_OK;
}

static bof_error_t
svc_verify_2fa(void *ctx GCC_UNUSED, const bof_person_t *who, const char *userid GCC_UNUSED,
               const char *code)
{
    return person_svc_verify_2fa((uint32_t)who->id, code) < 0 ? svc_error() : BOF_OK;
}

static bof_error_t
svc_restore_account(void *ctx GCC_UNUSED, const bof_person_t *who, const userec_t *backup)
{
    return person_svc_restore((uint32_t)who->id, backup) < 0 ? svc_error() : BOF_OK;
}

static bof_error_t
svc_transfer(void *ctx GCC_UNUSED, const bof_person_t *from,
             const bof_person_t *to, int count, const bof_bbs_transfer_t *req,
             int64_t *before, int64_t *after)
{
    uint32_t *ids = malloc(sizeof(*ids) * count);
    int r;
    if (!ids)
        return BOF_ERR_UNKNOWN;
    for (int i = 0; i < count; i++)
        ids[i] = (uint32_t)to[i].id;
    r = person_svc_transfer((uint32_t)from->id, req->debit, ids, count,
                            req->credit, req->reason, before, after);
    free(ids);
    return r < 0 ? svc_error() : BOF_OK;
}

static bof_error_t
svc_blocks(void *ctx GCC_UNUSED, bof_person_id_t person_id,
           char names[][16], int max, int *count)
{
    char (*buf)[IDLEN + 1] = calloc((size_t)max, sizeof(*buf));
    if (!buf)
        return BOF_ERR_UNKNOWN;
    int n = person_svc_blocks((uint32_t)person_id, buf, max);
    if (n < 0) {
        free(buf);
        return svc_error();
    }
    for (int i = 0; i < n; i++)
        strlcpy(names[i], buf[i], 16);
    free(buf);
    if (count)
        *count = n;
    return BOF_OK;
}

static bof_error_t
svc_block(void *ctx GCC_UNUSED, bof_person_id_t person_id,
          bof_person_id_t target_id, int block)
{
    return person_svc_block((uint32_t)person_id, (uint32_t)target_id, block) < 0 ?
           svc_error() : BOF_OK;
}

const bof_person_ops_t bof_person_svc = {
    .name = "person.svc",
    .set_perms = svc_set_perms,
    .set_roles = svc_set_roles,
    .set_2fa = svc_set_2fa,
    .set_registration = svc_set_registration,
    .save_settings = svc_save_settings,
    .adjust = svc_adjust,
    .get_counters = svc_get_counters,
    .set_password = svc_set_password,
    .rename_account = svc_rename_account,
    .register_account = svc_register_account,
    .enable_2fa = svc_enable_2fa,
    .verify_2fa = svc_verify_2fa,
    .restore_account = svc_restore_account,
    .transfer = svc_transfer,
    .blocks = svc_blocks,
    .block = svc_block,
};
