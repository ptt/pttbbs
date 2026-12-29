/*
 * shim_int.h - what the C files of the shim share.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#ifndef BOF_SVC_SHIM_INT_H
#define BOF_SVC_SHIM_INT_H

#include "bbs.h"
#include "bof.h"
#include "shim.h"

/* Who asks, in a board that the person may read. */
typedef struct shim_ctx_t {
    bof_person_t person;
    bof_actor_t actor;
    bof_community_t board;
} shim_ctx_t;

/* The same for any board, or group of boards: check what they may do. */
int shim_enter_any(shim_ctx_t *x, const char *user, const char *from,
                   const char *board);
int shim_enter(shim_ctx_t *x, const char *user, const char *from,
               const char *board);
/* The same, by a post; ref is to it, with its record in fh. */
int shim_enter_post(shim_ctx_t *x, const char *user, const char *from,
                    int32_t post, bof_post_ref_t *ref, struct fileheader_t *fh);
int shim_enter_key(shim_ctx_t *x, const char *user, const char *from,
                   const shim_key_t *key, bof_post_ref_t *ref,
                   struct fileheader_t *fh);

/* A post that the BBS makes for the person, whom the caller checked: with
 * the person as the actor's, BoF would go by the rules for users and drop
 * the modes. */
int shim_system_post(shim_ctx_t *x, const char *owner, uint16_t modes,
                     const char *title, const char *body, char *file,
                     size_t sz);

#endif
