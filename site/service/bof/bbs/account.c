/*
 * account.c - new accounts. See shim.h.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "shim_int.h"

static uint8_t
user_agreement_version(void)
{
    unsigned v = 0;
    FILE *fp = fopen("etc/UserAgreementVersion", "r");

    if (!fp)
        return 0;
    if (fscanf(fp, "%u", &v) != 1 || v > 255)
        v = 0;
    fclose(fp);
    return (uint8_t)v;
}

int
shim_create_account(const char *name, const char *from, const char *fhash,
                    const char *bhash, const char *email, int over_18,
                    uint32_t uflag, int *id, int *approved)
{
    const time_t now = time(NULL);
    bof_bbs_account_t u;
    uint32_t cleared;
    int err;

    memset(&u, 0, sizeof(u));
    if (strlen(name) > (size_t)bof_site_limits.actor_name_max_length ||
        strlen(email) > (size_t)bof_site_limits.bbs_email_max_length ||
        strlen(fhash) >= sizeof(u.bbs_fhash) || strlen(bhash) >= sizeof(u.bbs_bhash))
        return BOF_ERR_INVALID_BODY_FIELD;
    strlcpy(u.name, name, sizeof(u.name));
    strlcpy(u.bbs_fhash, fhash, sizeof(u.bbs_fhash));
    strlcpy(u.bbs_bhash, bhash, sizeof(u.bbs_bhash));
    strlcpy(u.email, email, sizeof(u.email));
    strlcpy(u.bbs_counters.lasthost, from, sizeof(u.bbs_counters.lasthost));
    u.show_nsfw = !!over_18;
    u.published_at = u.bbs_counters.lastlogin = u.bbs_counters.lastseen = now;
    if (!bof_site_person_action(BOF_PERSON_REGISTER, NULL, &u.bbs_perms,
                                &cleared))
        return BOF_ERR_BBS_STORAGE_NOT_SUPPORTED;
    u.bbs_uflag = UF_BRDSORT | UF_ADBANNER | uflag;
    u.bbs_pager = CHATMSG_ON;
    u.bbs_counters.numlogindays = 1;
    u.bbs_ua_version = user_agreement_version();

    err = bof_bbs_create_account(NULL, &u, from, id, approved);
    explicit_bzero(&u, sizeof(u));
    return err;
}

// Not in shim_create_account(): person.svc takes them as changes.
int
shim_save_profile(int id, const char *nickname, const char *realname,
                  const char *career, const char *address)
{
    bof_bbs_set_registration_t r = {
        .person = { .id = id },
        .set = BOF_BBS_REG_REALNAME | BOF_BBS_REG_CAREER | BOF_BBS_REG_ADDRESS,
        .realname = realname, .career = career, .address = address,
    };
    bof_bbs_save_settings_t s = {
        .person = { .id = id },
        .set = BOF_BBS_ST_DISPLAY_NAME, .display_name = nickname,
    };
    int err = bof_bbs_set_registration(NULL, &r, NULL);
    int err2 = *nickname ? bof_bbs_save_settings(NULL, &s) : BOF_OK;

    return err ? err : err2;
}
