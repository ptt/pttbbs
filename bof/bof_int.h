/*
 * bof_int.h - what the sources of bof (Birds Of Feather) include.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 * bof is below the user interface: it uses the common libraries, the
 * structures and texts of the BBS, and its own headers, but not those of
 * mbbsd (proto.h, var.h, the UI toolkits), so that it cannot reach the
 * globals of a session (the current user, board, SHM) by accident.
 */

#ifndef BOF_BOF_INT_H
#define BOF_BOF_INT_H

#include "osdep.h"

#include <assert.h>
#include <ctype.h>
#include <errno.h>
#include <fcntl.h>
#include <stdarg.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <unistd.h>
#include <sys/file.h>
#include <sys/stat.h>
#include <sys/types.h>

#include "config.h"
#include "cmsys.h"
#include "cmbbs.h"
#include "ansi.h"
#include "pttstruct.h"
#include "perm.h"
#include "common.h"
#include "bof.h"
#include "bof_files.h"
#include "fnv_hash.h"

/* Whether the account of p may be a moderator at all (verified), as
 * bof_bbs_is_moderator() and bof_bbs_is_moderator_at() check first. */
int bof_moderator_account(const bof_person_t *p);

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

/* Notes in usies that what (e.g. MAILBOX_DROP_FAIL) of what the services
 * keep of userid did not follow it, and why; couldnt_update_user. */
bof_error_t bof_person_fail(const char *what, const char *userid,
                            const char *why);

/* The person ID of p, what the utmp, friend.svc and the moderators of
 * boards know it by; 0 if none. Callers that fill only bbs_local_user
 * (mbbsd once did) still name the account by its low 32 bits. */
static inline uint32_t
bof_person_key(const bof_person_t *p)
{
    if (!p)
        return 0;
    if (p->id > 0)
        return (uint32_t)p->id;
    return (uint32_t)(p->bbs_local_user & 0xffffffffu);
}

/* Mails (mail.c). */
static inline const char *
bof_actor_name(const bof_actor_t *actor)
{
    return (actor && actor->name) ? actor->name : "";
}
/* The record of a mail in the .DIR of its mailbox (dir): at pm->bbs_index if
 * still there, else by its file name. Returns its index, or 0. */
int bof_find_mail_record(const bof_private_message_ref_t *pm, char *dir,
                         size_t dirsz, fileheader_t *fh);

/* Whether the post is hidden as its list has it now (storage.c). */
int bof_post_hidden_now(const bof_post_ref_t *post);

// The counters of the record u (bof_bbs_counters_into() backwards).
void bof_counters_of(const userec_t *u, bof_bbs_counters_t *c);

#endif /* BOF_BOF_INT_H */
