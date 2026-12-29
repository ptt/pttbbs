#ifndef INCLUDE_PERM_H
#define INCLUDE_PERM_H

#include "site_perm.h"

#define MENU_UNREGONLY (-1)	    // 特殊值: 在 menu 裡表示未註冊完成
				    // (但仍有 PERM_BASIC) 的帳號才看得到

#define HasUserPerm(x)  ((cuser.userlevel & (x)) != 0)
#define HasBasicUserPerm(x)  (HasUserPerm(PERM_BASIC) && HasUserPerm(x))

#define HasUserRole(x)  ((cuser.role & (x)) != 0)

#endif
