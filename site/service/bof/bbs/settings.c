/*
 * settings.c - what a person changes of oneself. See shim.h.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "shim_int.h"

int
shim_password_hashes(const char *user, shim_hashes_t *out)
{
    bof_bbs_account_t u;

    memset(out, 0, sizeof(*out));
    if (bof_site_find_account(user, &u) <= 0)
        return BOF_ERR_COULDNT_FIND_PERSON;
    strlcpy(out->fhash, u.bbs_fhash, sizeof(out->fhash));
    strlcpy(out->bhash, u.bbs_bhash, sizeof(out->bhash));
    explicit_bzero(&u, sizeof(u));
    return BOF_OK;
}

int
shim_check_password(const shim_hashes_t *h, char *plain)
{
    return bof_site_check_password(h->fhash, h->bhash, plain);
}

int
shim_hash_password(char *plain, shim_hashes_t *out)
{
    char fhash[BOF_SITE_FHASH_SIZE], bhash[BOF_SITE_BHASH_SIZE];

    if (!*plain)
        return BOF_ERR_INVALID_BODY_FIELD;
    bof_site_hash_password(plain, fhash, bhash);
    strlcpy(out->fhash, fhash, sizeof(out->fhash));
    strlcpy(out->bhash, bhash, sizeof(out->bhash));
    explicit_bzero(plain, strlen(plain));
    return BOF_OK;
}

// The flow checked that it is the person's own.
int
shim_set_password(const char *user, const char *from, const char *fhash,
                  const char *bhash)
{
    bof_actor_t actor = { .name = user, .from = from };
    bof_bbs_set_password_t req = {
        .person = { .name = user }, .bbs_fhash = fhash, .bbs_bhash = bhash,
    };
    return bof_bbs_set_password(&actor, &req);
}

int
shim_generate_totp(const char *user, const char *from, shim_totp_t *out)
{
    shim_ctx_t x;
    bof_totp_secret_t t;
    int err;

    if ((err = shim_enter_site(&x, user, from)) != BOF_OK ||
        (err = bof_generate_totp_secret(&x.actor, &t)) != BOF_OK)
        return err;
    strlcpy(out->url, t.totp_secret_url, sizeof(out->url));
    strlcpy(out->secret, t.bbs_secret, sizeof(out->secret));
    for (int i = 0; i < BOF_BBS_BACKUP_CODES; i++)
        strlcpy(out->backup_codes[i], t.bbs_backup_codes[i],
                sizeof(out->backup_codes[i]));
    explicit_bzero(&t, sizeof(t));
    return BOF_OK;
}

int
shim_update_totp(const char *user, const char *from, const char *token,
                 int enabled)
{
    shim_ctx_t x;
    // The mode mbbsd offers first; the web always asks for a code.
    bof_update_totp_t req = {
        .totp_token = token, .enabled = enabled, .bbs_mode = U_2FA_NEWIP,
    };
    int err;

    if ((err = shim_enter_site(&x, user, from)) != BOF_OK ||
        (err = bof_update_totp(&x.actor, &req)) != BOF_OK)
        return err;
    log_user_security(x.person.name, "%s 2FA %s.\n", from,
                      enabled ? "Enabled" : "Disabled");
    return BOF_OK;
}

int
shim_verify_totp(const char *user, const char *from, const char *token)
{
    shim_ctx_t x;
    int err = shim_enter_site(&x, user, from);

    if (err != BOF_OK)
        return err;
    bof_person_ref_t me = { .name = x.person.name,
                            .bbs_local_user = x.person.bbs_local_user };
    return bof_bbs_verify_2fa(&x.actor, &me, token);
}

int
shim_save_settings(const char *user, const char *from,
                   const char *display_name, int show_nsfw)
{
    shim_ctx_t x;
    bof_save_user_settings_t req = { .display_name = display_name };
    int err = shim_enter_site(&x, user, from);

    if (show_nsfw >= 0)
        req.show_nsfw = &show_nsfw;
    return err ? err : (int)bof_save_user_settings(&x.actor, &req);
}

// home/<c>/<user>/plans, which mbbsd edits too.
int
shim_set_bio(const char *user, const char *bio)
{
    char path[PATHLEN], tmp[PATHLEN + 8];
    bof_person_t p;
    char *stored;
    size_t sz, len;
    FILE *fp;
    int err, bad;

    if ((err = bof_get_person(user, &p)) != BOF_OK)
        return err;
    sethomefile(path, p.name, "plans");
    if (!*bio)
        return unlink(path) == 0 || errno == ENOENT ? BOF_OK : BOF_ERR_UNKNOWN;
    // Who never logged in to mbbsd has no home.
    sethomepath(tmp, p.name);
    mkdir(tmp, 0755);

    sz = strlen(bio) * 2 + 16;
    if (!(stored = malloc(sz)))
        return BOF_ERR_UNKNOWN;
    UTF8_TO_STORAGE(bio, stored, sz);
    len = strlen(stored);
    snprintf(tmp, sizeof(tmp), "%s.new", path);
    bad = !(fp = fopen(tmp, "wb"));
    if (fp) {
        bad = fwrite(stored, 1, len, fp) != len;
        bad |= fclose(fp) != 0;
        if (bad || rename(tmp, path) != 0) {
            unlink(tmp);
            bad = 1;
        }
    }
    free(stored);
    return bad ? BOF_ERR_UNKNOWN : BOF_OK;
}

static int
set_registration(const char *user, const char *from,
                 bof_bbs_set_registration_t *req)
{
    bof_actor_t actor = { .name = user, .from = from };

    req->person = (bof_person_ref_t){ .name = user };
    return bof_bbs_set_registration(&actor, req, NULL);
}

int
shim_set_agreement(const char *user, const char *from, int version)
{
    bof_bbs_set_registration_t req = {
        .set = BOF_BBS_REG_UA_VERSION, .ua_version = (uint8_t)version,
    };
    return set_registration(user, from, &req);
}

int
shim_set_email(const char *user, const char *from, const char *email)
{
    bof_bbs_set_registration_t req = {
        .set = BOF_BBS_REG_EMAIL, .email = email,
    };
    return set_registration(user, from, &req);
}

int
shim_log_unlocked(const char *user, const char *from)
{
    return log_user_security(user, "%s (Unlock) by email\n", from) == 0 ?
        BOF_OK : BOF_ERR_UNKNOWN;
}

int
shim_check_new_name(const char *name)
{
    return bof_bbs_registration_open() > 0 ? (int)bof_bbs_check_new_name(name, NULL) :
                                         BOF_ERR_BBS_NOT_ALLOWED;
}
