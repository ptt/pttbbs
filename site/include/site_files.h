/*
 * site_files.h - where this BBS keeps the long text fields of bof (bof_site.h).
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#ifndef INCLUDE_SITE_FILES_H
#define INCLUDE_SITE_FILES_H

#include "site_common.h"

/* X(field, file): of a board, in its directory; of the site, in BBSHOME.
 * site/siteconst has them for Go (FieldFiles). */
#define SITE_FIELD_FILES(X) \
    X(COMMUNITY_SIDEBAR, "notes") \
    X(COMMUNITY_SUBMIT_TEXT, FN_POST_NOTE) \
    X(COMMUNITY_POST_TAGS, FN_POSTTYPE) \
    X(POST_TAG_TOPIC_TEMPLATE, "postsample") \
    X(COMMUNITY_ALLOWED_USERS, FN_VISABLE) \
    X(COMMUNITY_POLL_ALLOWED_USERS, FN_POLL_VOTERS) \
    X(COMMUNITY_BBS_MODLOG_TEXT, FN_MODLOG) \
    X(SITE_RESERVED_USERNAMES, FN_CONF_RESERVED_ID) \
    X(SITE_REGISTRATION_MODE, "NO_REG")  /* closed if it is there */

#endif
