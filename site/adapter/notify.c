/*
 * notify.c - tells persons who are online, by ipc.svc.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "files_int.h"
#include "ipc.h"
#include "site_notify.h"

void
site_notify_person(const char *username, site_notice_t notice)
{
    static const int alerts[] = {
        [SITE_NOTICE_NEW_MAIL] = ALERT_NEW_MAIL,
        [SITE_NOTICE_ACCOUNT_CHANGED] = ALERT_PWD_PERM,
    };

    ipc_alert_send(username, alerts[notice], 0);
}
