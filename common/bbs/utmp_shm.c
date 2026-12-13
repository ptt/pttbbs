/*
 * utmp_shm.c - the SHM of the sessions online (see utmp_shm.h).
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include <errno.h>
#include <fcntl.h>
#include <stddef.h>
#include <stdio.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/stat.h>
#include <time.h>
#include <stdlib.h>
#include <unistd.h>
#include "cmbbs.h"
#include "utmp_shm.h"

utmp_shm_t *UTMP = NULL;

static const char *shm_name = UTMP_SHM_NAME;
static size_t map_size;
// No new try to map before this, after one failed.
static time_t retry_at;

static void
unmap(void)
{
    if (UTMP)
        munmap(UTMP, map_size);
    UTMP = NULL;
}

void
utmp_shm_set_name(const char *name)
{
    shm_name = name ? name : UTMP_SHM_NAME;
    unmap();
    retry_at = 0;
}

void
utmp_shm_retry(void)
{
    retry_at = 0;
}

// FNV-1a of the sizes and offsets: a layout change without a version bump.
static uint32_t
layout_hash(void)
{
#define U(m) offsetof(userinfo_t, m)
#define S(m) offsetof(utmp_shm_t, m)
    static const size_t f[] = {
        sizeof(utmp_shm_t), sizeof(userinfo_t), USHM_SIZE, UTMP_HEADS,
        U(person_id), U(pid), U(userlevel), U(userid), U(nickname), U(from),
        U(from_ip), U(friendtotal), U(friend_online), U(msgcount),
        U(invisible), U(mode), U(chatmsg), U(destmode), U(angelpause),
        U(lastact), U(destperson), U(chatid),
        U(lockmode), U(brc_id),
        S(made), S(uinfo), S(utmp_user.user_head), S(utmp_user.next_session),
        S(utmp_user.session_user), S(currsorted), S(UTMPuptime),
        S(UTMPnumber), S(UTMPneedupdate), S(UTMPbusystate),
    };
#undef U
#undef S
    uint32_t v = 2166136261u;
    for (size_t i = 0; i < sizeof(f) / sizeof(f[0]); i++)
        v = (v ^ (uint32_t)f[i]) * 16777619u;
    return v;
}

static int
compatible(const utmp_shm_t *u)
{
    return u->version == UTMP_SHM_VERSION && u->size == sizeof(utmp_shm_t) &&
           u->layout == layout_hash();
}

static int
do_attach(void)
{
    struct stat st;
    void *p = MAP_FAILED;
    int fd;

    if ((fd = bbs_shm_open(shm_name, O_RDWR, 0)) < 0)
        return -1;
    if (fstat(fd, &st) == 0 && (size_t)st.st_size >= sizeof(utmp_shm_t))
        p = bbs_shm_map(fd, st.st_size, PROT_READ | PROT_WRITE);
    close(fd);
    if (p == MAP_FAILED)
        return -1;
    utmp_shm_t *u = p;
    if (!compatible(u) || !__atomic_load_n(&u->ready, __ATOMIC_ACQUIRE) ||
        __atomic_load_n(&u->retired, __ATOMIC_ACQUIRE)) {
        munmap(p, st.st_size);
        return -1;
    }
    UTMP = u;
    map_size = st.st_size;
    return 0;
}

int
attach_utmp_shm(void)
{
    time_t t;

    if (UTMP)
        return 0;
    // Without utmp.svc, try at most once a second, not every call.
    if ((t = time(NULL)) < retry_at)
        return -1;
    if (do_attach() == 0)
        return 0;
    retry_at = t + 1;
    return -1;
}

int utmp_shm_follow = 1;

int
utmp_shm_ready(void)
{
    if (utmp_shm_follow && utmp_shm_retired())
        unmap();
    return UTMP || attach_utmp_shm() == 0;
}

void
require_utmp_shm(void)
{
    if (!utmp_shm_ready()) {
        fprintf(stderr, "No utmp SHM (%s): start utmp.svc first.\n",
                UTMP_SHM_NAME);
        exit(1);
    }
}

int
utmp_shm_retired(void)
{
    return UTMP && __atomic_load_n(&UTMP->retired, __ATOMIC_ACQUIRE);
}

// Marks the SHM there retired (its sessions end), even one of another
// layout, and removes it; 1 if there was one.
static int
retire_any(void)
{
    struct stat st;
    int fd, found = 0;

    if (UTMP)
        __atomic_store_n(&UTMP->retired, 1, __ATOMIC_RELEASE);
    unmap();
    if ((fd = bbs_shm_open(shm_name, O_RDWR, 0)) >= 0) {
        found = 1;
        if (fstat(fd, &st) == 0 &&
            (size_t)st.st_size >= offsetof(utmp_shm_t, uinfo)) {
            utmp_shm_t *u = bbs_shm_map(fd, st.st_size, PROT_READ | PROT_WRITE);
            if (u != MAP_FAILED) {
                __atomic_store_n(&u->retired, 1, __ATOMIC_RELEASE);
                munmap(u, st.st_size);
            }
        }
        close(fd);
    }
    bbs_shm_unlink(shm_name);
    return found;
}

int
utmp_shm_make(void)
{
    int fd;

    // Reuse the existing SHM in-place if its layout matches so restarting
    // utmp.svc keeps sessions and allocates no extra memory.
    if (!UTMP)
        do_attach();
    if (UTMP && compatible(UTMP) &&
        __atomic_load_n(&UTMP->ready, __ATOMIC_ACQUIRE) &&
        !__atomic_load_n(&UTMP->retired, __ATOMIC_ACQUIRE))
        return 0;

    retire_any();
    if ((fd = bbs_shm_open(shm_name, O_CREAT | O_EXCL | O_RDWR, 0644)) < 0)
        return -1;
    size_t fsize = bbs_shm_round(fd, sizeof(utmp_shm_t));
    if (ftruncate(fd, (off_t)fsize) < 0) {
        close(fd);
        bbs_shm_unlink(shm_name);
        return -1;
    }
    void *p = bbs_shm_map(fd, fsize, PROT_READ | PROT_WRITE);
    close(fd);
    if (p == MAP_FAILED) {
        bbs_shm_unlink(shm_name);
        return -1;
    }
    // ftruncate gave zeros: no sessions.
    UTMP = p;
    map_size = fsize;
    UTMP->version = UTMP_SHM_VERSION;
    UTMP->size = sizeof(utmp_shm_t);
    UTMP->layout = layout_hash();
    UTMP->made = (uint64_t)time(NULL);
    init_utmp_user();
    __atomic_store_n(&UTMP->ready, 1, __ATOMIC_RELEASE);
    retry_at = 0;
    return 0;
}

int
utmp_shm_reset(void)
{
    // Not made here: shmctl may run as root, and utmp.svc must own it.
    return retire_any();
}
