/*
 * site_perm.h - sets of the permissions of accounts (PERM_*, bbs_const.h), and
 * roles.
 * From the headers of pttbbs, see its LICENSE.
 */

#ifndef INCLUDE_BOF_PERM_H
#define INCLUDE_BOF_PERM_H

#include "struct.h"

#define PERM_MANAGER    (PERM_ACCTREG | PERM_ACTION | PERM_PAINT)
#define PERM_ADMIN      (PERM_ACCOUNTS | PERM_BOARDS | PERM_SYSOP | \
                         PERM_GROUP_OP | PERM_GROUP_LEAD | PERM_MANAGER)
#define PERM_LOGINCLOAK (PERM_SYSOP | PERM_ACCOUNTS)
#define PERM_SEEULEVELS (PERM_SYSOP)
#define PERM_SEEBLEVELS (PERM_SYSOP | PERM_BM)
#define PERM_NOTIMEOUT  (PERM_SYSOP)
#define PERM_FORWARD    (PERM_ACCEPTED)    /* to do the forwarding */
#define PERM_INTERNET   (PERM_ACCEPTED)

/* Staff levels, highest first: PERM_LEVEL_N is any permission of level N or
 * above. 2 is registered (PERM_ACCEPTED), 1 everyone else; see perm_level(). */
#define PERM_LEVEL_6    (PERM_SYSOP | PERM_BBSADM | PERM_BOARDS | \
                         PERM_ACCOUNTS | PERM_POLICE_MAN)
#define PERM_LEVEL_5    (PERM_LEVEL_6 | PERM_GROUP_LEAD | PERM_POLICE | \
                         PERM_ACCTREG)
#define PERM_LEVEL_4    (PERM_LEVEL_5 | PERM_GROUP_OP | PERM_ACTION | PERM_PAINT | \
                         PERM_CHATROOM | PERM_PRG | PERM_OLDSYSOP | \
                         PERM_VIEWSYSOP)
#define PERM_LEVEL_3    (PERM_LEVEL_4 | PERM_BM | PERM_ANGEL)
#define PERM_LEVEL_2    (PERM_LEVEL_3 | PERM_ACCEPTED)

static inline int
perm_level(unsigned int userlevel)
{
    return (userlevel & PERM_LEVEL_6) ? 6 : (userlevel & PERM_LEVEL_5) ? 5 :
           (userlevel & PERM_LEVEL_4) ? 4 : (userlevel & PERM_LEVEL_3) ? 3 :
           (userlevel & PERM_LEVEL_2) ? 2 : 1;
}

#define PERM_HIDE(u)    (u && (u)->userlevel & PERM_SYSOPHIDE)

#define ROLE_ANGEL_CIA          0x00000001  /* Angel: CIA. */
#define ROLE_ANGEL_ACTIVITY     0x00000002  /* Angel: For activities, no assign. */
#define ROLE_ANGEL_ARCHANGEL    0x00000080  /* Angel: Arch-Angel */
#define ROLE_POLICE_ANONYMOUS   0x00000100  /* Police: Anonymous account. */

#define ROLE_HIDE_FROM          (ROLE_ANGEL_CIA | ROLE_POLICE_ANONYMOUS)

#define IS_BOARD(bptr)   ((bptr)->brdname[0] && \
                          !((bptr)->brdattr & BRD_GROUPBOARD))
#define IS_GROUP(bptr)   ((bptr)->brdname[0] && \
                          ((bptr)->brdattr & BRD_GROUPBOARD))
/* A group whose list shows the boards in it: entering the hot board group
 * shows the hot boards instead. */
#define GROUP_LISTS_BOARDS(bptr) (IS_GROUP(bptr) && \
                          !((bptr)->brdattr & BRD_TOP))

#define IS_OPENBRD(bptr) \
   (!(((bptr)->brdattr & (BRD_HIDE | BRD_TOP)) ||             \
      ((bptr)->level && !((bptr)->brdattr & BRD_POSTMASK) &&  \
       ((bptr)->level &                                       \
        ~(PERM_BASIC|PERM_CHAT|PERM_PAGE|PERM_POST|PERM_ACCEPTED)))))

#endif /* INCLUDE_BOF_PERM_H */
