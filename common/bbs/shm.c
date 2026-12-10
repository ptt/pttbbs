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
#include <sys/ipc.h>
#include <sys/mman.h>
#include <sys/shm.h>
#include <sys/stat.h>
#include <sys/types.h>
#include <unistd.h>
#include "cmsys.h"
#include "cmbbs.h"
#include "common.h"
#include "var.h"

#ifdef USE_POSIX_SHM
static const bool use_posix_shm = true;
#else
static const bool use_posix_shm = false;
#endif

#if IS_ENABLED(CONFIG_HUGEPAGES)
#define HUGEPAGE_DEFAULT_ALIGN (2UL * 1024 * 1024)

#if defined(__linux__)
#include <sys/vfs.h>
#ifndef HUGEPAGES_PATH
#define HUGEPAGES_PATH "/dev/hugepages"
#endif
#ifndef HUGETLBFS_MAGIC
#define HUGETLBFS_MAGIC 0x958458f6
#endif

static const char *
hugetlb_path(const char *name, char *buf, size_t sz)
{
    snprintf(buf, sz, "%s/%s", HUGEPAGES_PATH,
             name[0] == '/' ? name + 1 : name);
    return buf;
}
#elif defined(__FreeBSD__)
#ifndef SHM_LARGEPAGE_ALLOC_DEFAULT
#error "CONFIG_HUGEPAGES needs largepage SHM (FreeBSD 13+)."
#endif
#else
#error "CONFIG_HUGEPAGES is only supported on Linux and FreeBSD."
#endif
#endif /* CONFIG_HUGEPAGES */

int
bbs_shm_open(const char *name, int flags, mode_t mode)
{
#if IS_ENABLED(CONFIG_HUGEPAGES)
#if defined(__linux__)
    char path[PATHLEN];
    struct statfs sfs;

    hugetlb_path(name, path, sizeof(path));
    int fd = open(path, flags, mode);
    if (fd < 0) {
        if ((flags & O_CREAT) && errno != EEXIST)
            fprintf(stderr, "[shm] CONFIG_HUGEPAGES needs hugetlbfs mounted on "
                    "%s and writable by the BBS user: %s\n",
                    HUGEPAGES_PATH, strerror(errno));
        return -1;
    }
    if (fstatfs(fd, &sfs) < 0 ||
        (unsigned long)sfs.f_type != (unsigned long)HUGETLBFS_MAGIC ||
        sfs.f_bsize <= 0) {
        int saved = errno;
        fprintf(stderr, "[shm] %s is not on hugetlbfs (mount hugetlbfs on %s)\n",
                path, HUGEPAGES_PATH);
        close(fd);
        if ((flags & (O_CREAT | O_EXCL)) == (O_CREAT | O_EXCL))
            unlink(path);
        errno = saved ? saved : EINVAL;
        return -1;
    }
    return fd;
#elif defined(__FreeBSD__)
    if (flags & O_CREAT)
        return shm_create_largepage(name, flags, 1 /* 2MB superpage */,
                                    SHM_LARGEPAGE_ALLOC_DEFAULT, mode);
    return shm_open(name, flags, mode);
#endif
#else
    return shm_open(name, flags, mode);
#endif
}

int
bbs_shm_unlink(const char *name)
{
#if IS_ENABLED(CONFIG_HUGEPAGES) && defined(__linux__)
    char path[PATHLEN];
    return unlink(hugetlb_path(name, path, sizeof(path)));
#else
    return shm_unlink(name);
#endif
}

size_t
bbs_shm_round(int fd, size_t size)
{
#if IS_ENABLED(CONFIG_HUGEPAGES)
    size_t page = HUGEPAGE_DEFAULT_ALIGN;
#ifdef __linux__
    struct statfs sfs;
    if (fd >= 0 && fstatfs(fd, &sfs) == 0 && sfs.f_bsize > 0)
        page = (size_t)sfs.f_bsize;
#else
    (void)fd;
#endif
    return ((size + page - 1) / page) * page;
#else
    (void)fd;
    return size;
#endif
}

void *
bbs_shm_map(int fd, size_t size, int prot)
{
    int flags = MAP_SHARED;
#ifdef MAP_ALIGNED_SUPER
    flags |= MAP_ALIGNED_SUPER;
#endif
    void *p = mmap(NULL, size, prot, flags, fd, 0);
#if !IS_ENABLED(CONFIG_HUGEPAGES) && defined(MADV_HUGEPAGE)
    if (p != MAP_FAILED)
        madvise(p, size, MADV_HUGEPAGE);
#endif
    return p;
}

static SHM_t *
posix_open_shm(const char *name, int *is_created)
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
posix_shm_error(void)
{
    fprintf(stderr,
            "Shared Memory [name: %s, version: %d] ERROR!!\n"
            "System is not initialized. Run initbbs first.\n",
            SHM_NAME, SHM_VERSION);
}

static SHM_t *
sysv_open_shm(int shmkey, int *is_created)
{
    void *shmptr = NULL;
    int shmid = -1;
    int is_new = 0;
    int create = !!is_created;

    int flags = 0;

#if IS_ENABLED(CONFIG_HUGEPAGES)
    flags |= SHM_HUGETLB;
#endif

    if (create) {
        flags |= 0600 | IPC_CREAT;
        shmid = shmget(shmkey, sizeof(SHM_t), flags | IPC_EXCL);
        if (shmid >= 0) {
            is_new = 1;
        } else if (errno == EEXIST) {
            shmid = shmget(shmkey, sizeof(SHM_t), flags);
        }
    } else {
        shmid = shmget(shmkey, sizeof(SHM_t), flags);
    }

    if (shmid < 0) {
        fprintf(stderr, "[shmget error] key = 0x%x (%d), size = %zu, errno = %d: %s\n",
                shmkey, shmkey, sizeof(SHM_t), errno, strerror(errno));
        return NULL;
    }

    if (is_created) {
        *is_created = is_new;
    }

    shmptr = shmat(shmid, NULL, 0);
    if (shmptr == (void *)-1) {
        fprintf(stderr, "[shmat error] key = 0x%x (%d), shmid = %d, errno = %d: %s\n",
                shmkey, shmkey, shmid, errno, strerror(errno));
        return NULL;
    }
    return (SHM_t *)shmptr;
}

static void
sysv_shm_error(void)
{
    fprintf(stderr,
            "Shared Memory [key: 0x%x (%d), version: %d] ERROR!!\n"
            "System is not initialized. Run initbbs first.\n",
            SHM_KEY, SHM_KEY, SHM_VERSION);
}

static void
shm_error(void)
{
    if (use_posix_shm) {
        posix_shm_error();
        return;
    }
    sysv_shm_error();
}

SHM_t *
create_shm(int *is_created)
{
    if (use_posix_shm)
        return posix_open_shm(SHM_NAME, is_created);
    return sysv_open_shm(SHM_KEY, is_created);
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
    if (!uentp)
        return -1;
    return (int)(uentp - &SHM->uinfo[0]);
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
