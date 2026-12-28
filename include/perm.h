#ifndef INCLUDE_PERM_H
#define INCLUDE_PERM_H

#include "site_perm.h"

#define MENU_UNREGONLY (-1)	    // 特殊值: 在 menu 裡表示未註冊完成
				    // (但仍有 PERM_BASIC) 的帳號才看得到

#define HasUserPerm(x)  ((cuser.userlevel & (x)) != 0)
#define HasBasicUserPerm(x)  (HasUserPerm(PERM_BASIC) && HasUserPerm(x))

// In place of permissions in a menu or a table of commands: who may do this
// (bof_ability_t), by the rules in bof.svc. No mix of permissions is like it.
#define PERM_CAN(ability)    (-(256 + (int)BOF_CAN_##ability))
#define PERM_IS_CAN(perm)    ((perm) < -256 && (perm) > -512)
#define PERM_CAN_WHAT(perm)  ((bof_ability_t)(-(perm) - 256))

#define HasUserRole(x)  ((cuser.role & (x)) != 0)

#endif
