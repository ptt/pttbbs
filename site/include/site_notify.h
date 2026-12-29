/*
 * site_notify.h - tells a person who is online that something of theirs
 * changed.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#ifndef INCLUDE_SITE_NOTIFY_H
#define INCLUDE_SITE_NOTIFY_H

typedef enum {
    SITE_NOTICE_NEW_MAIL,
    SITE_NOTICE_ACCOUNT_CHANGED,    /* permissions, money, ... */
} site_notice_t;

/* To every session of username. It is lost if they are not online, or if
 * ipc.svc is not running. */
void site_notify_person(const char *username, site_notice_t notice);

#endif
