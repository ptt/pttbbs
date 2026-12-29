/*
 * regform.c - reviews of registration forms. See shim.h.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "shim_int.h"

// mbbsd shows it before the next form is sent (u_register).
#define FN_REJECT_NOTIFY "justify.reject"

int
shim_can_review_regform(const char *user)
{
    bof_person_t p;
    int err;

    if ((err = bof_get_person(user, &p)) != BOF_OK)
        return err;
    return p.bbs_perms & (PERM_SYSOP | PERM_ACCOUNTS | PERM_ACCTREG) ?
        BOF_OK : BOF_ERR_BBS_NOT_ALLOWED;
}

int
shim_regform_decided(const char *person, const char *rejection)
{
    char home[PATHLEN], path[PATHLEN], *stored;
    const size_t sz = strlen(rejection) + 1;
    FILE *fp;
    int ok;

    // Who is online gets the new permissions.
    site_notify_person(person, SITE_NOTICE_ACCOUNT_CHANGED);
    sethomefile(path, person, FN_REJECT_NOTIFY);
    if (!*rejection) {
        unlink(path);
        return BOF_OK;
    }
    if (!(stored = malloc(sz)))
        return BOF_ERR_UNKNOWN;
    UTF8_TO_STORAGE(rejection, stored, sz);
    // Who never logged in has no home.
    sethomepath(home, person);
    mkdir(home, 0755);
    ok = (fp = fopen(path, "w")) != NULL;
    if (ok) {
        ok = fputs(stored, fp) >= 0;
        ok = fclose(fp) == 0 && ok;
    }
    free(stored);
    return ok ? BOF_OK : BOF_ERR_UNKNOWN;
}
