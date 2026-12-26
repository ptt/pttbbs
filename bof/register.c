/*
 * register.c - bof (Birds Of Feather): new accounts, what every way into the
 * BBS checks and sets up alike.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "bof_int.h"

#define FN_NO_REG "NO_REG"

int
bof_bbs_registration_open(void)
{
    return !dashf(FN_NO_REG);
}

bof_error_t
bof_bbs_check_new_name(const char *name, int *too_near)
{
    int taken;

    if (too_near)
        *too_near = 0;
    // SYSOP is for the mails of the system; admins are made by
    // person.ctl enable-sysop.
    if (!name || !is_validuserid(name) ||
        strcasecmp(name, STR_REGNEW) == 0 ||
        strcasecmp(name, STR_GUEST) == 0 || strcasecmp(name, BN_SYSOP) == 0)
        return BOF_ERR_INVALID_BODY_FIELD;
#ifdef MIN_ALLOWED_ID_LEN
    if (strlen(name) < MIN_ALLOWED_ID_LEN)
        return BOF_ERR_INVALID_BODY_FIELD;
#endif
    if (file_exist_entry(FN_CONF_RESERVED_ID, name))
        return BOF_ERR_BBS_NOT_ALLOWED;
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
    char home[PATHLEN], old[PATHLEN], as[IDLEN + 16];

    sethomepath(home, name);
    snprintf(as, sizeof(as), "%s.%u", name, (unsigned)time(NULL));
    purged_path(old, sizeof(old), DIR_PURGED_HOME, as);
    if (dashd(home) && Rename(home, old) != 0) {
        bof_bbs_set_registration_t lock = {
            .person = { .id = person_id }, .perm_clear = PERM_BASIC,
        };
        bof_bbs_set_registration(actor, &lock, NULL);
        log_filef("log/home_fail.log", "%s: failed to remove.\n", name);
        return BOF_ERR_COULDNT_UPDATE_USER;
    }
    bof_bbs_purge_person_t req = {
        .name = name, .bbs_person = person_find(name, NULL), .bbs_home = old,
    };
    bof_bbs_purge_person(actor, &req);
    return BOF_OK;
}

bof_error_t
bof_bbs_create_account(const bof_actor_t *actor, const userec_t *u,
                       const char *ip, int *person_id, int *approved)
{
    char now[32], justify[sizeof(u->justify)];
    bool contact = false, approve = false;
    bof_error_t err;
    int id = 0;

    *approved = 0;
    if (!bof_bbs_registration_open())
        return BOF_ERR_BBS_NOT_ALLOWED;
    if ((err = bof_bbs_check_new_name(u->userid, NULL)) != BOF_OK ||
        (err = bof_bbs_register(actor, u, ip, &id)) != BOF_OK)
        return err;
    if (person_id)
        *person_id = id;
    log_account_event("CREATE", id, u, ip);
    if ((err = clear_old_home(actor, u->userid, id)) != BOF_OK)
        return err;

    // Only some mails approve an account; the others are to write to it.
    if (!u->email[0] ||
        register_svc_email_policy(u->email, &contact, &approve) < 0 ||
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
        .email = u->email, .justify = justify,
        .perm_set = PERM_ACCEPTED | PERM_POST,
    };
    // The account is there without it, to be approved later.
    *approved = bof_bbs_set_registration(actor, &reg, NULL) == BOF_OK ? 1 : -1;
    return BOF_OK;
}
