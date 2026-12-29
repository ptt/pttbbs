/*
 * friend_svc.h - the client of friend.svc (bof/service/friend).
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#ifndef INCLUDE_FRIEND_SVC_H
#define INCLUDE_FRIEND_SVC_H

#include <stdint.h>
#include <sys/types.h>

int friend_svc_login(const char *userid, pid_t pid, int sid);
int friend_svc_logout(const char *userid, pid_t pid);
int friend_svc_reload(const char *userid);
int friend_svc_sync(const char *userid, uint32_t person, pid_t pid, int sid);
int friend_svc_hbfl_reload(int bid, const char *brdname);
int friend_svc_is_hidden_board_friend(int bid, uint32_t person);

#endif
