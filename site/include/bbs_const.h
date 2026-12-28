/*
 * bbs_const.h - sizes and bits of the records of the BBS (fileheader_t,
 * boardheader_t, userec_t). bof asks for the sizes (bof_site_limits), and has
 * names of its own for the bits of posts and mails, with the same values
 * (adapter/convert.c checks them). What bof still looks at of boards is in
 * bof_const.h.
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
#define BRD_NOCREDIT          0x00000100    /* posts earn nothing */
#define BRD_WARNEL            0x00000400    /* to be closed */
#define BRD_ANGELANONYMOUS    0x00002000
#define BRD_NOREG_CAN_POST    0x00080000
#define BRD_COOLDOWN          0x00100000    /* slow mode */
#define BRD_CPLOG             0x00200000    /* a post tells of crossposts */
#define BRD_NO_FAST_COMMENT   0x00400000
#define BRD_BM_MASK_CONTENT   0x10000000    /* moderators mask text */

/* userec_t.userlevel and boardheader_t.level. All 32 are taken. */
#define PERM_BASIC            0x00000001    /* log in */
#define PERM_CHAT             0x00000002
#define PERM_PAGE             0x00000004    /* talk to others */
#define PERM_POST             0x00000008
#define PERM_ACCEPTED         0x00000010    /* verified */
#define PERM_MAILLIMIT        0x00000020    /* no quota of mails */
#define PERM_CLOAK            0x00000040
#define PERM_SEECLOAK         0x00000080
#define PERM_XEMPT            0x00000100    /* never expires */
#define PERM_SYSOPHIDE        0x00000200    /* not shown as a sysop */
#define PERM_BM               0x00000400    /* may be a moderator */
#define PERM_ACCOUNTS         0x00000800    /* admin of accounts */
#define PERM_CHATROOM         0x00001000    /* admin of chat rooms */
#define PERM_BOARDS           0x00002000    /* admin of boards */
#define PERM_SYSOP            0x00004000
#define PERM_BBSADM           0x00008000
#define PERM_NOTOP            0x00010000    /* not ranked */
#define PERM_VIOLATELAW       0x00020000    /* being punished */
#define PERM_ANGEL            0x00040000
#define PERM_NEED_APPROVAL    0x00080000    /* accepted by hand only */
#define PERM_VIEWSYSOP        0x00100000    /* shown as a sysop */
#define PERM_LOGUSER          0x00200000    /* watched by the logs */
#define PERM_NOCITIZEN        0x00400000    /* no votes */
#define PERM_GROUP_LEAD       0x00800000
#define PERM_ACCTREG          0x01000000    /* reviews accounts */
#define PERM_PRG              0x02000000    /* programs the BBS */
#define PERM_ACTION           0x04000000    /* runs events */
#define PERM_PAINT            0x08000000    /* draws */
#define PERM_POLICE_MAN       0x10000000    /* leads the police */
#define PERM_GROUP_OP         0x20000000    /* moderates a group */
#define PERM_OLDSYSOP         0x40000000
#define PERM_POLICE           0x80000000
#define NUMPERMS 32

/* What a person is to a board, for lists of boards (site/policy, as asked by
 * bofsvc_get_community_access()). */
#define ACCESS_SEE          0x01
#define ACCESS_SEE_HIDDEN   0x02    /* only as a hidden board that is shown */
#define ACCESS_SEE_BY_ROLE  0x04    /* not without PERM_SYSOP */
#define ACCESS_MODERATOR    0x08    /* listed as one */
#define ACCESS_GROUP_OP     0x10    /* of it, or of one that it is in */
#define ACCESS_GROUP_LEAD   0x20    /* the same */

/* What an account begins with; what reads mails. */
#define PERM_DEFAULT (PERM_BASIC | PERM_CHAT | PERM_PAGE)
#define PERM_READMAIL PERM_BASIC
/* What Lemmy's AddAdmin gives, and what it takes back: not what every user
 * may have. */
#define PERM_ADMIN_ONLY \
    (PERM_CLOAK | PERM_SEECLOAK | PERM_XEMPT | PERM_SYSOPHIDE | \
     PERM_ACCOUNTS | PERM_CHATROOM | PERM_BOARDS | PERM_SYSOP | PERM_BBSADM)
#define PERM_SITE_ADMIN \
    (PERM_ADMIN_ONLY | PERM_DEFAULT | PERM_POST | PERM_ACCEPTED | \
     PERM_MAILLIMIT | PERM_BM)

#endif
