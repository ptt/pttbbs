/*
 * bof_convert.h - the records of the BBS (bof_struct.h) from and to those of
 * bof (bof.h): the only place that knows both (site/adapter/convert.c).
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 * Import fills all of the struct of bof. Export changes a record of the BBS
 * (zeroed first if new): fields that say the same already keep their bytes,
 * and what bof does not know (reserved bytes) stays.
 */

#ifndef INCLUDE_SITE_CONVERT_H
#define INCLUDE_SITE_CONVERT_H

#include "bof.h"
#include "pttstruct.h"

#ifdef __cplusplus
extern "C" {
#endif

/* What was too long for the record, as export returns: text is cut to fit
 * (between characters), but a file name is left as it was. */
#define BOF_CUT_NAME          (1u << 0)
#define BOF_CUT_CREATOR_NAME  (1u << 1)
#define BOF_CUT_DATE          (1u << 2)
#define BOF_CUT_POST_FILE     (1u << 3)
#define BOF_CUT_COUNTS        (1u << 4)   /* out of int16_t: the nearest */

/* A fileheader_t in memory, its texts in the encoding of the program. */
bof_post_t *bof_post_import(bof_post_t *p, const fileheader_t *fh);
unsigned bof_post_export(fileheader_t *fh, const bof_post_t *p);

/* A fileheader_t as it is in the file, its texts in that of the files: in
 * UTF-8 builds, without cutting long titles as those in memory are. */
bof_post_t *bof_post_import_stored(bof_post_t *p, const fileheader_t *fh);
unsigned bof_post_export_stored(fileheader_t *fh, const bof_post_t *p);
/* Only filename and numeric/mode fields, without decoding title/owner/date. */
bof_post_t *bof_post_import_meta(bof_post_t *p, const fileheader_t *fh);

/* fh as a const bof_post_t * for a call of bof, until the end of the block;
 * NULL if fh is. */
#define BOF_POST(fh) bof_post_import(&(bof_post_t){ .bbs_modes = 0 }, (fh))

/* The text field src of a record (sz bytes, maybe without a NUL) into dst,
 * and text into the field dst, unless it says so already; 1 if it was cut.
 * stored: the record is as stored, not in the encoding of the program. */
void bof_text_import(char *dst, size_t dstsz, const char *src, size_t sz,
                     int stored);
int bof_text_export(char *dst, size_t sz, const char *text, int stored);

/* The record of an account, in memory or as stored. An export changes what a
 * says and keeps the rest of u; 1 if a text was cut. */
bof_bbs_account_t *bof_account_import(bof_bbs_account_t *a, const userec_t *u);
bof_bbs_account_t *bof_account_import_stored(bof_bbs_account_t *a,
                                             const userec_t *u);
int bof_account_export(userec_t *u, const bof_bbs_account_t *a);
int bof_account_export_stored(userec_t *u, const bof_bbs_account_t *a);
void bof_counters_export(userec_t *u, const bof_bbs_counters_t *c);

/* u as a const bof_bbs_account_t * for a call of bof, as BOF_POST(). */
#define BOF_ACCOUNT(u) bof_account_import(&(bof_bbs_account_t){ .id = 0 }, (u))

/* A board header, that of slot bid. */
bof_community_t *bof_community_import_stored(bof_community_t *c,
                                             const boardheader_t *bh, int bid);
/* Only what the rules of reading look at (bof_site_get_community()). */
void bof_community_import_access(bof_community_t *c, const boardheader_t *bh,
                                 int bid);
/* The fields in set (BOF_COMMUNITY_*, attr_mask as in bof_edit_community_t)
 * into the header as stored. Returns those cut. */
unsigned bof_community_export_stored(boardheader_t *bh,
                                     const bof_community_t *c, uint32_t set,
                                     uint32_t attr_mask);

/* bof_edit_community() with what bh (in memory) says other than the board
 * list on disk, for the slot bid; and bof_create_community() of bh, into slot
 * bid, or a new one (0), given in *new_bid (may be NULL). */
bof_error_t bof_edit_board_header(const bof_actor_t *actor, int bid,
                                  const boardheader_t *bh);
bof_error_t bof_create_board_header(const bof_actor_t *actor, int bid,
                                    const boardheader_t *bh, int *new_bid);

#ifdef __cplusplus
}
#endif

#endif /* INCLUDE_SITE_CONVERT_H */
