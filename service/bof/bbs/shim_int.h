/*
 * shim_int.h - what the C files of the shim share. They are UTF-8, so
 * no header with texts in Big5 may come in (bof_config.h leaves them out).
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#ifndef BOF_SVC_SHIM_INT_H
#define BOF_SVC_SHIM_INT_H

#include "bof_config.h"

#include <assert.h>
#include <errno.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <unistd.h>
#include <sys/stat.h>

#include "ansi.h"
#include "bof_charset.h"
#include "bof_site.h"
#include "bof_util.h"
#include "cleanup.h"
#include "gem_svc.h"
#include "site_notify.h"
#include "site_strings.h"
#include "person_shm.h"
#include "person_svc.h"
#include "register_svc.h"
#include "uflags.h"
#include "bof.h"
#include "common.h"
#include "perm.h"
#include "bof_const.h"
#include "cmbbs.h"
#include "bof_strings.h"
#include "shim.h"

/* Of the BBS (mbbsd/var.c), without the globals of its sessions. */
extern const char * const str_permid[];

/* Who asks, in a board that the person may read. */
typedef struct shim_ctx_t {
    bof_person_t person;
    bof_actor_t actor;
    bof_community_t board;
} shim_ctx_t;

/* A post, and what became of looking for it. */
typedef struct shim_located_t {
    shim_key_t asked;
    int key_err, find_err;      /* bof_error_t */
    bof_post_key_t key;
    bof_found_post_t found;     /* its bbs_header is fh */
    bof_post_t fh;
} shim_located_t;

/* judge.c: those that shim_facts() had, or else looked up. The latter is good
 * until the next call. */
int shim_get_person(const char *user, bof_person_t *out);
const shim_located_t *shim_locate(const shim_key_t *post);
/* Has bof go by the verdicts of shim_judge(). */
void shim_use_verdicts(void);

/* Whether they may, there: a bof_error_t. */
static inline int
shim_can(const shim_ctx_t *x, bof_ability_t ability)
{
    return bof_person_can(&x->person, ability, &x->board, NULL);
}

/* The same for any board, or group of boards: check what they may do. */
int shim_enter_any(shim_ctx_t *x, const char *user, const char *from,
                   const char *board);
/* Without a board, for what is about the site. */
int shim_enter_site(shim_ctx_t *x, const char *user, const char *from);
int shim_enter(shim_ctx_t *x, const char *user, const char *from,
               const char *board);
/* The same, by a post; ref is to it, with its record in fh. */
int shim_enter_post(shim_ctx_t *x, const char *user, const char *from,
                    int32_t post, bof_post_ref_t *ref, bof_post_t *fh);
int shim_enter_key(shim_ctx_t *x, const char *user, const char *from,
                   const shim_key_t *key, bof_post_ref_t *ref,
                   bof_post_t *fh);

/* What a post in board needs of the person (content.c), and what the filter is
 * told of them there (filter.c). */
int shim_enter_new_post(shim_ctx_t *x, const char *user, const char *from,
                        const char *board);
void shim_tell_writer(const shim_ctx_t *x, shim_writer_t *out);

/* A line of FN_USIES, as log_usies() of mbbsd. */
void shim_log_admin(const char *what, const char *user, const char *mesg);

/* A post that the BBS makes for the person, whom the caller checked: with
 * the person as the actor's, BoF would go by the rules for users and drop
 * the modes. */
int shim_system_post(shim_ctx_t *x, const char *owner, uint16_t modes,
                     const char *title, const char *body, char *file,
                     size_t sz);

#endif
