/*
 * utmp_shm.h - the SHM of the sessions online (utmp), kept by utmp.svc.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 * utmp.svc makes it (POSIX SHM UTMP_SHM_NAME) when it starts; everyone
 * else maps it read-write and reaches it as UTMP, attached with SHM. A
 * session writes its own entry; utmp.svc sorts, counts and cleans them.
 * utmp.svc restarted reuses it in-place if its layout matches; made again
 * (or reset), the old one is retired: its sessions are dropped.
 */

#ifndef INCLUDE_UTMP_SHM_H
#define INCLUDE_UTMP_SHM_H

#include <stdint.h>
#include "pttstruct.h"

#define UTMP_SHM_VERSION 1

typedef struct utmp_shm_t {
    uint32_t version;           /* UTMP_SHM_VERSION */
    uint32_t ready;             /* made: may be used */
    uint64_t size;              /* sizeof(utmp_shm_t) */
    uint32_t retired;           /* made again: the sessions here are gone */
    uint32_t layout;            /* hash of the struct layouts: reused if same */
    uint64_t made;              /* when made (Unix seconds) */

    userinfo_t      uinfo[USHM_SIZE];
    struct {
        int     user_head[UTMP_HEADS];
        int     next_session[USHM_SIZE];
        int     session_user[USHM_SIZE];
    } utmp_user;
    int     currsorted;
    time4_t UTMPuptime;
    int     UTMPnumber;
    char    UTMPneedupdate;
    char    UTMPbusystate;
} utmp_shm_t;

extern utmp_shm_t *UTMP;

/* Maps the SHM as UTMP: 0, or -1 if not there, not ready or retired. */
int  attach_utmp_shm(void);
/* Whether UTMP is there, mapped again if retired and utmp_shm_follow
 * (0 for sessions, which keep pointers into it and end instead). */
int  utmp_shm_ready(void);
extern int utmp_shm_follow;
/* Exits unless UTMP is there, for programs that use it. */
void require_utmp_shm(void);
/* Whether utmp.svc made the SHM again since this process mapped it. */
int  utmp_shm_retired(void);
/* utmp.svc: attaches and reuses the existing SHM if its layout matches,
 * otherwise retires any old one and makes a new UTMP. */
int  utmp_shm_make(void);
/* shmctl reset: retires and removes the SHM (its sessions end); utmp.svc
 * makes a new one. 1 if there was one, else 0. */
int  utmp_shm_reset(void);
/* Another name for the SHM (tests); NULL: UTMP_SHM_NAME. */
void utmp_shm_set_name(const char *name);
/* Lets the next attach try at once (a forked child). */
void utmp_shm_retry(void);

#endif /* INCLUDE_UTMP_SHM_H */
