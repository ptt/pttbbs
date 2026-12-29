/*
 * shm.c - POSIX SHM, in huge pages if the site asks (CONFIG_HUGEPAGES).
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include <errno.h>
#include <fcntl.h>
#include <stdio.h>
#include <string.h>
#include <unistd.h>
#include <sys/mman.h>
#include <sys/stat.h>

#include "bof_config.h"
#include "bof_util.h"

// What a system has for huge pages: huge_open, huge_unlink and huge_page_size,
// and map_advise, which hints that a mapping may use them.
#ifdef __linux__
#include <linux/magic.h>
#include <sys/vfs.h>

static const char *
hugetlb_path(const char *name, char *buf, size_t sz)
{
    snprintf(buf, sz, "%s/%s", HUGEPAGES_PATH,
             name[0] == '/' ? name + 1 : name);
    return buf;
}

static int
huge_open(const char *name, int flags, mode_t mode)
{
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
    errno = 0;
    if (fstatfs(fd, &sfs) < 0 ||
        (unsigned long)sfs.f_type != HUGETLBFS_MAGIC || sfs.f_bsize <= 0) {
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
}

static int
huge_unlink(const char *name)
{
    char path[PATHLEN];
    return unlink(hugetlb_path(name, path, sizeof(path)));
}

static size_t
huge_page_size(int fd)
{
    struct statfs sfs;
    if (fd >= 0 && fstatfs(fd, &sfs) == 0 && sfs.f_bsize > 0)
        return (size_t)sfs.f_bsize;
    return 2UL * 1024 * 1024;
}

#define MAP_FLAGS           MAP_SHARED
#define map_advise(p, size) madvise((p), (size), MADV_HUGEPAGE)

#else // FreeBSD 13+

static int
huge_open(const char *name, int flags, mode_t mode)
{
    if (flags & O_CREAT)
        return shm_create_largepage(name, flags, 1 /* 2MB superpage */,
                                    SHM_LARGEPAGE_ALLOC_DEFAULT, mode);
    return shm_open(name, flags, mode);
}

#define huge_unlink(name)   shm_unlink(name)
#define huge_page_size(fd)  ((void)(fd), 2UL * 1024 * 1024)
#define MAP_FLAGS           (MAP_SHARED | MAP_ALIGNED_SUPER)
#define map_advise(p, size) ((void)0)

#endif

int
bbs_shm_open(const char *name, int flags, mode_t mode)
{
    return IS_ENABLED(CONFIG_HUGEPAGES) ? huge_open(name, flags, mode) :
                                          shm_open(name, flags, mode);
}

int
bbs_shm_unlink(const char *name)
{
    return IS_ENABLED(CONFIG_HUGEPAGES) ? huge_unlink(name) : shm_unlink(name);
}

size_t
bbs_shm_round(int fd, size_t size)
{
    if (!IS_ENABLED(CONFIG_HUGEPAGES))
        return size;
    size_t page = huge_page_size(fd);
    return ((size + page - 1) / page) * page;
}

void *
bbs_shm_map(int fd, size_t size, int prot)
{
    void *p = mmap(NULL, size, prot, MAP_FLAGS, fd, 0);
    if (!IS_ENABLED(CONFIG_HUGEPAGES) && p != MAP_FAILED)
        map_advise(p, size);
    return p;
}
