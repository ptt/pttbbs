/*
 * register.c - bof (Birds Of Feather): new accounts, what every way into the
 * BBS checks and sets up alike.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "bof_int.h"

#ifndef MIN_ALLOWED_ID_LEN
#define MIN_ALLOWED_ID_LEN 1
#endif

int
bof_bbs_registration_open(void)
{
    char *mode;
    int open;

    if (bof_get_field(BOF_FIELD_SITE_REGISTRATION_MODE, NULL, 0,
                      &mode) != BOF_OK)
        return -1;
    // Any other mode is not open to all.
    open = !mode || strcmp(mode, "open") == 0;
    free(mode);
    return open;
}

// 1 if name is the first word of a line of the reserved ones, 0, or -1.
static int
is_reserved(const char *name)
{
    char *text, *next, *line, *word, *rest;
    int r = 0;

    if (bof_get_field(BOF_FIELD_SITE_RESERVED_USERNAMES, NULL, 0,
                      &text) != BOF_OK)
        return -1;
    for (next = text; !r && (line = strsep(&next, "\n")); )
        r = (word = strtok_r(line, " \t\r", &rest)) &&
            strcasecmp(word, name) == 0;
    free(text);
    return r;
}

bof_error_t
bof_bbs_check_new_name(const char *name, int *too_near)
{
    int taken, reserved;

    if (too_near)
        *too_near = 0;
    if (!name || !is_validuserid(name) || bof_site_is_system_username(name))
        return BOF_ERR_INVALID_BODY_FIELD;
    if (strlen(name) < MIN_ALLOWED_ID_LEN)
        return BOF_ERR_INVALID_BODY_FIELD;
    if ((reserved = is_reserved(name)))
        return reserved < 0 ? BOF_ERR_UNKNOWN : BOF_ERR_BBS_NOT_ALLOWED;
    // Names are never given again, even of deleted accounts.
    if ((taken = person_svc_name_available(name, 0)) < 0)
        return BOF_ERR_BBS_PERSON_UNAVAILABLE;
    if (too_near)
        *too_near = taken == 2;
    return taken ? BOF_ERR_USER_ALREADY_EXISTS : BOF_OK;
}

// The home of an account of this name before, and what the services kept of
// it, if it was not cleaned up.
static bof_error_t
clear_old_home(const bof_actor_t *actor, const char *name, int person_id)
{
    char old[PATHLEN];

    if (bof_site_purge_person_files(name, old, sizeof(old)) != 0) {
        bof_bbs_set_registration_t lock = {
            .person = { .id = person_id }, .perm_clear = PERM_BASIC,
        };
        bof_bbs_set_registration(actor, &lock, NULL);
        return BOF_ERR_COULDNT_UPDATE_USER;
    }
    bof_bbs_purge_person_t req = {
        .name = name, .bbs_person = person_find(name, NULL),
        .bbs_home = *old ? old : NULL,
    };
    bof_bbs_purge_person(actor, &req);
    return BOF_OK;
}

bof_error_t
bof_bbs_create_account(const bof_actor_t *actor, const bof_bbs_account_t *a,
                       const char *ip, int *person_id, int *approved)
{
    char now[32], justify[sizeof(a->bbs_justify)];
    bool contact = false, approve = false;
    bof_error_t err;
    int id = 0, open;

    *approved = 0;
    if ((open = bof_bbs_registration_open()) <= 0)
        return open < 0 ? BOF_ERR_UNKNOWN : BOF_ERR_BBS_NOT_ALLOWED;
    if ((err = bof_bbs_check_new_name(a->name, NULL)) != BOF_OK ||
        (err = bof_bbs_register(actor, a, ip, &id)) != BOF_OK)
        return err;
    if (person_id)
        *person_id = id;
    log_account_event("CREATE", id, a, ip);
    // uquery.svc takes the address of new accounts from REGISTER.
    char uid[32];
    snprintf(uid, sizeof(uid), "uid %d", id);
    bof_person_note("APPLY", a->name, uid);
    bof_person_note("REGISTER", a->name, ip);
    if ((err = clear_old_home(actor, a->name, id)) != BOF_OK)
        return err;
    // For the logs in it, before the first login to mbbsd.
    bof_site_create_person_files(a->name);

    // Only some mails approve an account; the others are to write to it.
    if (!a->email[0] ||
        register_svc_email_policy(a->email, &contact, &approve) < 0 ||
        !contact || !approve)
        return BOF_OK;
    time_t t = time(NULL);
    struct tm tm;
    localtime_r(&t, &tm);
    strftime(now, sizeof(now), "%m/%d/%Y %H:%M:%S", &tm);
    snprintf(justify, sizeof(justify), "<E-Mail>: %s", now);
    bof_bbs_set_registration_t reg = {
        .person = { .id = id },
        .set = BOF_BBS_REG_EMAIL | BOF_BBS_REG_EMAIL_VERIFIED |
            BOF_BBS_REG_JUSTIFY,
        .email = a->email, .justify = justify,
        .perm_set = PERM_ACCEPTED | PERM_POST,
    };
    // The account is there without it, to be approved later.
    *approved = bof_bbs_set_registration(actor, &reg, NULL) == BOF_OK ? 1 : -1;
    return BOF_OK;
}
