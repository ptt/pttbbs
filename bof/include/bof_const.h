/*
 * bof_const.h - what bof and the BBS it is built into agree on: the flags of
 * posts, and the bits of boards and accounts that bof looks at. The names of
 * files and of special boards, and how much its records have room for, are only
 * the BBS's: ask it (bof_site.h).
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 * The bits are as the BBS keeps them in its records: never change them.
 */

#ifndef BOF_CONST_H
#define BOF_CONST_H

#include <stddef.h>

#include "bof_config.h"

/* Buffers of short texts, and of a line with its colors. */
#define BOF_TEXT_SIZE 80
#define BOF_LINE_SIZE 511
/* Discourse's max_password_length; what bcrypt takes. */
#define BOF_MAX_PASSWORD_LENGTH 72

/* bof_post_t.bbs_modes, as kept by the services too (bof/lib/flags in Go):
 * their values never change. Names are Lemmy's or Discourse's, else BBS. */
#define BOF_POST_FLAG_LOCAL_ONLY           0x0001   /* not sent elsewhere */
#define BOF_POST_FLAG_BBS_MARKED           0x0002   /* kept */
#define BOF_POST_FLAG_BBS_DIGEST           0x0004   /* old ones only */
#define BOF_POST_FLAG_FEATURED             0x0008
#define BOF_POST_FLAG_SOLVED               0x0010
#define BOF_POST_FLAG_HIDDEN               0x0020
#define BOF_POST_FLAG_BBS_PETITION         0x0040
#define BOF_POST_FLAG_BBS_LEGACY_ANONYMOUS 0x0080   /* old ones only */
#define BOF_POST_FLAG_BBS_SUSPICIOUS       0x0100
/* Posts whose money is something else, or none. */
#define BOF_POST_FLAGS_BBS_NO_MONEY \
    (BOF_POST_FLAG_BBS_DIGEST | BOF_POST_FLAG_BBS_PETITION)
/* The same of private messages. */
#define BOF_PRIVATE_MESSAGE_FLAG_READ        0x0001
#define BOF_PRIVATE_MESSAGE_FLAG_BBS_MARKED  0x0002
#define BOF_PRIVATE_MESSAGE_FLAG_BBS_REPLIED 0x0004
#define BOF_PRIVATE_MESSAGE_FLAG_BBS_MULTI   0x0008     /* to many */

/* bof_community_t.bbs_attr: what bof looks at (the others: include/pttstruct.h). */
#define BRD_GROUPBOARD        0x00000008
#define BRD_HIDE              0x00000010    /* read by its members only */
#define BRD_POSTMASK          0x00000020    /* bbs_level is to post, not read */
#define BRD_ANONYMOUS         0x00000040
#define BRD_DEFAULTANONYMOUS  0x00000080
#define BRD_NOCREDIT          0x00000100    /* posts earn nothing */
#define BRD_PETITION          0x00000200
#define BRD_TOP               0x00000800    /* the group of hot boards */
#define BRD_NO_COMMENTS       0x00001000
#define BRD_BMCOUNT           0x00004000
#define BRD_SYMBOLIC          0x00008000    /* unused */
#define BRD_NO_DOWNVOTE       0x00010000
#define BRD_RESTRICTEDPOST    0x00040000    /* its members only post */
#define BRD_NOREG_CAN_POST    0x00080000
#define BRD_COMMENT_SHOWIP    0x00800000
#define BRD_OVER18            0x01000000
#define BRD_NOREPLY           0x02000000
#define BRD_ALIGNEDCMT        0x04000000
#define BRD_NOSELFDELPOST     0x08000000    /* authors do not delete */
#define BRD_SCORE             0x20000000
#define BRD_COMMENT_READONLY  0x40000000

/* bbs_perms of a person, and bbs_level of a board: what bof looks at. */
#define PERM_BASIC        000000000001
#define PERM_CHAT         000000000002
#define PERM_PAGE         000000000004
#define PERM_POST         000000000010
#define PERM_ACCEPTED     000000000020
#define PERM_MAILLIMIT    000000000040
#define PERM_CLOAK        000000000100
#define PERM_SEECLOAK     000000000200
#define PERM_XEMPT        000000000400
#define PERM_SYSOPHIDE    000000001000
#define PERM_BM           000000002000
#define PERM_ACCOUNTS     000000004000
#define PERM_CHATROOM     000000010000
#define PERM_BOARDS       000000020000
#define PERM_SYSOP        000000040000
#define PERM_BBSADM       000000100000
#define PERM_VIOLATELAW   000000400000
#define PERM_NEED_APPROVAL    000002000000
#define PERM_VIEWSYSOP    000004000000
#define PERM_NOCITIZEN    000020000000
#define PERM_GROUP_LEAD   000040000000
#define PERM_ACCTREG      000100000000
#define PERM_POLICE_MAN   002000000000
#define PERM_GROUP_OP     004000000000
#define PERM_POLICE       020000000000
#define NUMPERMS        32

#define PERM_DEFAULT    (PERM_BASIC | PERM_CHAT | PERM_PAGE )
#define PERM_SITE_ADMIN (PERM_BASIC | PERM_CHAT | PERM_PAGE | PERM_POST | \
                         PERM_ACCEPTED | PERM_MAILLIMIT | PERM_CLOAK |     \
                         PERM_SEECLOAK | PERM_XEMPT | PERM_SYSOPHIDE |    \
                         PERM_BM | PERM_ACCOUNTS | PERM_CHATROOM |        \
                         PERM_BOARDS | PERM_SYSOP | PERM_BBSADM)
#define PERM_ADMIN_ONLY (PERM_SITE_ADMIN & ~(PERM_DEFAULT | PERM_POST |     \
                                             PERM_ACCEPTED | PERM_MAILLIMIT | \
                                             PERM_BM))
#define PERM_READMAIL   (PERM_BASIC)

/* bbs_2fa: when a code is asked. */
typedef enum {
    U_2FA_OFF = 0,
    U_2FA_ALWAYS = 1,
    U_2FA_NEWIP = 2,            /* from another address than the last */
} U_2FA;

/* bbs_pager: whose chat messages are taken. */
#define CHATMSG_OFF           0
#define CHATMSG_ON            1             /* all but the reject list */
#define CHATMSG_FRIENDONLY    4

/* Who asks for an account to be made, to bof.svc. */
#define STR_REGNEW "new"

/* Kinds of titles, see subject_ex(). */
enum {
    SUBJECT_NORMAL,
    SUBJECT_REPLY,
    SUBJECT_FORWARD,
    SUBJECT_HIDDEN,
    SUBJECT_BLOCKED,
};

/* Where a service listens. */
#ifndef GET_SVC_SOCKET
#define GET_SVC_SOCKET(name) (BBSHOME "/run/" #name ".svc.sock")
#endif

/* The indent of the fields of a modlog record; what begins each comment that
 * nest.svc writes, which no one can type. */
#define MODLOG_INDENT "  "
#define COMMENT_LINE_MARK '\x1e'

#define DAY_SECONDS 86400

#ifndef MIN
#define MIN(a, b) ((a) < (b) ? (a) : (b))
#endif
#ifndef MAX
#define MAX(a, b) ((a) > (b) ? (a) : (b))
#endif
#ifndef ARRAY_SIZE
#define ARRAY_SIZE(x) (sizeof(x) / sizeof((x)[0]))
#endif

#endif
