/*
 * email.c - contact emails. See shim.h.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "shim_int.h"

int
shim_contact(const char *user, shim_contact_t *out)
{
    bof_person_t p;
    bof_bbs_account_t u;
    int err;

    memset(out, 0, sizeof(*out));
    if ((err = shim_get_person(user, &p)) != BOF_OK)
        return err;
    if (person_svc_account((uint32_t)p.bbs_local_user, &u) < 0)
        return BOF_ERR_BBS_PERSON_UNAVAILABLE;
    strlcpy(out->email, u.email, sizeof(out->email));
    // As person.svc has it now.
    p.bbs_perms = u.bbs_perms;
    p.published = u.published_at;
    out->may_accept = bof_person_can(&p, BOF_CAN_BBS_REGISTER_BY_EMAIL, NULL,
                                     NULL) == BOF_OK;
    return BOF_OK;
}

int
shim_email_accepts(const char *email, int *accepts)
{
    bool contact = false, approve = false;

    if (register_svc_email_policy(email, &contact, &approve) < 0)
        return BOF_ERR_BBS_PERSON_UNAVAILABLE;
    *accepts = contact && approve;
    return BOF_OK;
}

int
shim_set_contact(const char *user, const char *from, const char *email,
                 const char *justify)
{
    bof_person_t p;
    bof_actor_t actor = { .name = user, .from = from };
    int err;

    if ((err = shim_get_person(user, &p)) != BOF_OK)
        return err;
    bof_bbs_set_registration_t req = {
        .person = { .name = p.name, .bbs_local_user = p.bbs_local_user },
    };
    if (email && *email) {
        req.set |= BOF_BBS_REG_EMAIL | BOF_BBS_REG_EMAIL_VERIFIED;
        req.email = email;
    }
    if (*justify) {
        req.set |= BOF_BBS_REG_JUSTIFY;
        req.justify = justify;
        req.action = BOF_PERSON_APPROVE_REGISTRATION_APPLICATION;
    }
    return bof_bbs_set_registration(&actor, &req, NULL);
}

int
shim_contact_changed(const char *user, const char *from, const char *tag,
                     const char *old, const char *email)
{
    char title[BOF_TEXT_SIZE * 2], home[PATHLEN];

    // Who never logged in to mbbsd has no home.
    sethomepath(home, user);
    mkdir(home, 0755);
    log_user_security(user, "%s (%s) %s -> %s\n", from, tag, old, email);
    if (!strchr(old, '@'))
        return BOF_OK;
    snprintf(title, sizeof(title), " %s - %s (%s) - 聯絡信箱已變更", bof_str_site_name,
             user, from);
    return mail_internet("etc/emailchanged", title, old, "non-exist") < 0 ?
        BOF_ERR_UNKNOWN : BOF_OK;
}
