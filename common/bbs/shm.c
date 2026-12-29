/*
 * shm.c - POSIX SHM helpers (Linux + FreeBSD, optional CONFIG_HUGEPAGES)
 *         and main BBS SHM attach/create.
 */

#include <assert.h>
#include <ctype.h>
#include <errno.h>
#include <fcntl.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/stat.h>
#include <sys/types.h>
#include <unistd.h>
#include "cmsys.h"
#include "cmbbs.h"
#include "common.h"
#include "var.h"

static SHM_t *
open_main_shm(const char *name, int *is_created)
{
    int create = !!is_created;
    int is_new = 0;
    autoclose int fd = -1;
    size_t map_size;
    struct stat st;

    if (create) {
        fd = bbs_shm_open(name, O_CREAT | O_EXCL | O_RDWR, 0666);
        if (fd >= 0)
            is_new = 1;
        else if (errno == EEXIST)
            fd = bbs_shm_open(name, O_RDWR, 0);
    } else {
        fd = bbs_shm_open(name, O_RDWR, 0);
    }
    if (fd < 0) {
        fprintf(stderr, "[shm open error] name = %s, errno = %d: %s\n",
                name, errno, strerror(errno));
        return NULL;
    }

    map_size = bbs_shm_round(fd, sizeof(SHM_t));
    if (is_new) {
        if (ftruncate(fd, (off_t)map_size) < 0) {
            fprintf(stderr, "[shm ftruncate error] name = %s, size = %zu, "
                    "errno = %d: %s\n", name, map_size, errno, strerror(errno));
            bbs_shm_unlink(name);
            return NULL;
        }
    } else if (fstat(fd, &st) < 0) {
        fprintf(stderr, "[shm fstat error] name = %s, errno = %d: %s\n",
                name, errno, strerror(errno));
        return NULL;
    } else if (st.st_size < (off_t)sizeof(SHM_t)) {
        fprintf(stderr, "[shm error] %s is too small (%lld < %zu). "
                "Remove it and run shmctl init again.\n",
                name, (long long)st.st_size, sizeof(SHM_t));
        return NULL;
    } else {
        map_size = (size_t)st.st_size;
    }

    void *shmptr = bbs_shm_map(fd, map_size, PROT_READ | PROT_WRITE);
    if (shmptr == MAP_FAILED) {
        fprintf(stderr, "[shm mmap error] name = %s, size = %zu, errno = %d: %s\n",
                name, map_size, errno, strerror(errno));
        if (IS_ENABLED(CONFIG_HUGEPAGES))
            fprintf(stderr, "Check HugePages_Free in /proc/meminfo "
                    "(vm.nr_hugepages) or FreeBSD largepage availability.\n");
        if (is_new)
            bbs_shm_unlink(name);
        return NULL;
    }
    if (is_created)
        *is_created = is_new;
    return (SHM_t *)shmptr;
}

static void
shm_error(void)
{
    fprintf(stderr,
            "Shared Memory [name: %s, version: %d] ERROR!!\n"
            "System is not initialized. Run initbbs first.\n",
            SHM_NAME, SHM_VERSION);
}

SHM_t *
create_shm(int *is_created)
{
    return open_main_shm(SHM_NAME, is_created);
}

SHM_t *
attach_shm(void)
{
    return create_shm(NULL);
}

SHM_t *
attach_check_SHM(void)
{
    SHM = attach_shm();
    if (!SHM) {
        return NULL;
    }

    if (SHM->version != SHM_VERSION || SHM->size != sizeof(SHM_t) || !SHM->loaded) {
        SHM = NULL;
        return NULL;
    }

    bcache = SHM->bcache;
    board_rt_init();
    // Not there before services start: callers re-check when needed.
    attach_utmp_shm();
    person_shm_ready();

    if (SHM->Ptouchtime == 0) {
        SHM->Ptouchtime = 1;
    }

    return SHM;
}

void
attach_SHM(void)
{
    if (!attach_check_SHM()) {
        shm_error();
        exit(1);
    }
}


/* Return the index of uentp (in uinfo). */
int
get_utmp_slot(const userinfo_t *uentp)
{
    if (!uentp || !UTMP)
        return -1;
    return (int)(uentp - &UTMP->uinfo[0]);
}

#ifdef CPU_STATS
void
cleanup_stat(stat_scope_t *ss)
{
    if (ss && ss->id >= 0) {
        struct rusage end;
        getrusage(RUSAGE_SELF, &end);
        STATADD(ss->scpu, TVALDIFF_TO_MS(ss->start.ru_stime, end.ru_stime));
        STATADD(ss->ucpu, TVALDIFF_TO_MS(ss->start.ru_utime, end.ru_utime));
        STATINC(ss->id);
    }
}
#endif
