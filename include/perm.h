#ifndef INCLUDE_PERM_H
#define INCLUDE_PERM_H

#include "bof_const.h"

#define MENU_UNREGONLY (-1)	    // 特殊值: 在 menu 裡表示未註冊完成
				    // (但仍有 PERM_BASIC) 的帳號才看得到

#define PERM_BASIC        000000000001 /* 基本權力       */
#define PERM_CHAT         000000000002 /* 進入聊天室     */
#define PERM_PAGE         000000000004 /* 找人聊天       */
#define PERM_POST         000000000010 /* 發表文章       */
#define PERM_ACCEPTED     000000000020 /* 帳號已認證     */
#define PERM_MAILLIMIT    000000000040 /* 信件無上限     */
#define PERM_CLOAK        000000000100 /* 目前隱形中     */
#define PERM_SEECLOAK     000000000200 /* 看見忍者       */
#define PERM_XEMPT        000000000400 /* 永久保留帳號   */
#define PERM_SYSOPHIDE    000000001000 /* 站長隱身術     */
#define PERM_BM           000000002000 /* 板主           */
#define PERM_ACCOUNTS     000000004000 /* 帳號總管       */
#define PERM_CHATROOM     000000010000 /* 聊天室總管     */
#define PERM_BOARDS       000000020000 /* 看板總管       */
#define PERM_SYSOP        000000040000 /* 站長           */
#define PERM_BBSADM       000000100000 /* BBSADM         */
#define PERM_NOTOP        000000200000 /* 不列入排行榜   */
#define PERM_VIOLATELAW   000000400000 /* 違法通緝中     */
#define PERM_ANGEL        000001000000 /* 有資格擔任小天使 */
#define PERM_NEED_APPROVAL    000002000000 /* 強制人工審核   */
#define PERM_VIEWSYSOP    000004000000 /* 視覺站長       */
#define PERM_LOGUSER      000010000000 /* 觀察使用者行蹤 */
#define PERM_NOCITIZEN    000020000000 /* 搋奪公權       */
#define PERM_GROUP_LEAD   000040000000 /* 群組長         */
#define PERM_ACCTREG      000100000000 /* 帳號審核組     */
#define PERM_PRG          000200000000 /* 程式組         */
#define PERM_ACTION       000400000000 /* 活動組         */
#define PERM_PAINT        001000000000 /* 美工組         */
#define PERM_POLICE_MAN   002000000000 /* 警察總管       */
#define PERM_GROUP_OP     004000000000 /* 小組長         */
#define PERM_OLDSYSOP     010000000000 /* 退休站長       */
#define PERM_POLICE       020000000000 /* 警察 */
// 32 個已經全部用光了。 後面沒有了。

#define NUMPERMS        32

#define PERM_DEFAULT    (PERM_BASIC | PERM_CHAT | PERM_PAGE )
#define PERM_MANAGER    (PERM_ACCTREG | PERM_ACTION | PERM_PAINT)
#define PERM_ADMIN      (PERM_ACCOUNTS | PERM_BOARDS | PERM_SYSOP | \
                         PERM_GROUP_OP | PERM_GROUP_LEAD | PERM_MANAGER)
#define PERM_LOGINCLOAK (PERM_SYSOP | PERM_ACCOUNTS)
/* A site admin (Lemmy's local_user.admin), see person.ctl enable-sysop. */
#define PERM_SITE_ADMIN (PERM_BASIC | PERM_CHAT | PERM_PAGE | PERM_POST | \
                         PERM_ACCEPTED | PERM_MAILLIMIT | PERM_CLOAK |     \
                         PERM_SEECLOAK | PERM_XEMPT | PERM_SYSOPHIDE |    \
                         PERM_BM | PERM_ACCOUNTS | PERM_CHATROOM |        \
                         PERM_BOARDS | PERM_SYSOP | PERM_BBSADM)
/* What taking an admin away removes: not what every user has. */
#define PERM_ADMIN_ONLY (PERM_SITE_ADMIN & ~(PERM_DEFAULT | PERM_POST |     \
                                             PERM_ACCEPTED | PERM_MAILLIMIT | \
                                             PERM_BM))
#define PERM_SEEULEVELS (PERM_SYSOP)
#define PERM_SEEBLEVELS (PERM_SYSOP | PERM_BM)
#define PERM_NOTIMEOUT  (PERM_SYSOP)
#define PERM_READMAIL   (PERM_BASIC)
#define PERM_FORWARD    (PERM_ACCEPTED)    /* to do the forwarding */
#define PERM_INTERNET   (PERM_ACCEPTED)  /* 身份認證過關的才能寄信到 Internet */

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

#define HasUserPerm(x)  ((cuser.userlevel & (x)) != 0)
#define HasBasicUserPerm(x)  (HasUserPerm(PERM_BASIC) && HasUserPerm(x))

// In place of permissions in a menu or a table of commands: who may do this
// (bof_ability_t), by the rules in bof.svc. No mix of permissions is like it.
#define PERM_CAN(ability)    (-(256 + (int)BOF_CAN_##ability))
#define PERM_IS_CAN(perm)    ((perm) < -256 && (perm) > -512)
#define PERM_CAN_WHAT(perm)  ((bof_ability_t)(-(perm) - 256))
#define PERM_HIDE(u)    (u && (u)->userlevel & PERM_SYSOPHIDE)

#define ROLE_ANGEL_CIA          0x00000001  /* Angel: CIA. */
#define ROLE_ANGEL_ACTIVITY     0x00000002  /* Angel: For activities, no assign. */
#define ROLE_ANGEL_ARCHANGEL    0x00000080  /* Angel: Arch-Angel */
#define ROLE_POLICE_ANONYMOUS   0x00000100  /* Police: Anonymous account. */

#define ROLE_HIDE_FROM          (ROLE_ANGEL_CIA | ROLE_POLICE_ANONYMOUS)

#define HasUserRole(x)  ((cuser.role & (x)) != 0)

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
#endif
