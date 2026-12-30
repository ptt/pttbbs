/*
 * bof_int.h - what the sources of bof (Birds Of Feather) include.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 * Only its own headers: what it calls of the BBS is in bof_site.h. No
 * others (cmbbs.h, proto.h, var.h, ...), so that it cannot reach the rest
 * of the BBS, or the globals of a session, by accident.
 */

#ifndef BOF_BOF_INT_H
#define BOF_BOF_INT_H

#include "bof_config.h"

#include <assert.h>
#include <ctype.h>
#include <errno.h>
#include <fcntl.h>
#include <stdarg.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <strings.h>
#include <time.h>
#include <unistd.h>
#include <sys/file.h>
#include <sys/stat.h>
#include <sys/types.h>

#include "ansi.h"
#include "bof_charset.h"
#include "bof_site.h"
#include "bof_storage.h"
#include "bof_const.h"
#include "bof.h"
#include "bof_strings.h"
#include "bof_util.h"
#include "cleanup.h"
#include "person_shm.h"
#include "person_svc.h"
#include "register_svc.h"
#include "svc.h"

/* The read marks readmark.svc keeps of an account deleted, or renamed
 * (readmarks.c): 0, or -1 if readmark.svc did not take it. */
int rdmk_drop_person(const char *userid);
int rdmk_rename_person(const char *from, const char *to);
/* Where readmark.svc is; NULL: the default. For tests. */
void rdmk_set_socket(const char *path);

/* The backend of the mailboxes (mail.c) and the context of its
 * operations. */
struct bof_mailbox_ops_t;
const struct bof_mailbox_ops_t *bof_mailbox_get(void **ctx);

/* Until when the backend says that username is banned from community (0: it is
 * not); bbs_storage_not_supported if it cannot. */
bof_error_t bof_get_ban_expires(const char *community, const char *username,
                                int64_t *expires);

/* Notes what became of the account userid, and more of it (may be NULL), in
 * the log of accounts. */
void bof_person_note(const char *what, const char *userid, const char *more);
/* The same, that what (e.g. MAILBOX_DROP_FAIL) of what the services
 * keep of userid did not follow it, and why; couldnt_update_user. */
bof_error_t bof_person_fail(const char *what, const char *userid,
                            const char *why);

/* The rules of bof itself (policy.c), for a site that has none. */
bof_error_t bof_default_can(const bof_actor_t *actor, bof_ability_t ability,
                            const bof_target_t *target, bof_denial_t *why);
int bof_default_is_moderator(const bof_person_t *person,
                             const bof_community_t *community);

#endif /* BOF_BOF_INT_H */
