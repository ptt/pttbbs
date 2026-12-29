/*
 * bbs_const.h - sizes and bits of the records of the BBS (fileheader_t,
 * boardheader_t, userec_t). bof asks for the sizes (bof_site_limits), and has
 * names of its own for the bits of posts and mails, with the same values
 * (adapter/convert.c checks them). What bof still looks at of boards and
 * accounts is in bof_const.h.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#ifndef INCLUDE_BBS_CONST_H
#define INCLUDE_BBS_CONST_H

#include "bof_const.h"

/* Sizes ("SIZE" with the NUL) of the names of persons and boards, passwords
 * and addresses; IDLEN is also made into a string, so it is only a number. */
#define IDLEN 12
#define BRDNAME_SIZE (IDLEN + 1)
#define IPV4LEN 15
#define EMAILSZ 50
#define PW_PLAIN_LEN BOF_MAX_PASSWORD_LENGTH
#define PW_PLAIN_SIZE (PW_PLAIN_LEN + 1)
/* Titles of boards and posts, and the file name of a post. */
#define BTLEN 41
#define TTLEN 64
#define FNSIZE 22
#define FNLEN (FNSIZE - 1)
/* Buffers of short texts, and of a line with its colors. */
#define STRLEN 80
#define ANSILINELEN 511

/* fileheader_t.filemode. Mails and gem entries give some bits a meaning of
 * their own. */
#define FILE_LOCAL            0x0001    /* posts: not sent elsewhere */
#define FILE_READ             0x0001    /* mails */
#define FILE_MARKED           0x0002
#define FILE_DIGEST           0x0004    /* posts: old ones only */
#define FILE_REPLIED          0x0004    /* mails */
#define FILE_BOTTOM           0x0008    /* posts: a pinned copy */
#define FILE_MULTI            0x0008    /* mails: to many */
#define FILE_SOLVED           0x0010
#define FILE_HIDE             0x0020    /* posts: locked; gem: hidden */
#define FILE_PETITION         0x0040
#define FILE_BM               0x0040    /* gem: for moderators */
#define FILE_LEGACY_ANONYMOUS 0x0080    /* old ones only */
#define FILE_SUSPICIOUS       0x0100
/* Posts whose money is something else, or none. */
#define INVALIDMONEY_MODES (FILE_DIGEST | FILE_PETITION)

/* boardheader_t.brdattr; those not here are in bof_const.h, and three more
 * were used long ago. */
#define BRD_NOCOUNT           0x00000002    /* not in statistics */
#define BRD_WARNEL            0x00000400    /* to be closed */
#define BRD_ANGELANONYMOUS    0x00002000
#define BRD_COOLDOWN          0x00100000    /* slow mode */
#define BRD_CPLOG             0x00200000    /* a post tells of crossposts */
#define BRD_NO_FAST_COMMENT   0x00400000
#define BRD_BM_MASK_CONTENT   0x10000000    /* moderators mask text */

/* userec_t.userlevel and boardheader_t.level; the others are in bof_const.h.
 * All 32 are taken. */
#define PERM_NOTOP            0x00010000    /* not ranked */
#define PERM_ANGEL            0x00040000
#define PERM_LOGUSER          0x00200000    /* watched by the logs */
#define PERM_PRG              0x02000000    /* programs the BBS */
#define PERM_ACTION           0x04000000    /* runs events */
#define PERM_PAINT            0x08000000    /* draws */
#define PERM_OLDSYSOP         0x40000000

#endif
