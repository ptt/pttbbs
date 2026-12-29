/*
 * records.c - files of fixed size records, which count from 1.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include <errno.h>
#include <fcntl.h>
#include <unistd.h>
#include <sys/stat.h>

#include "bof_util.h"

int
get_num_records(const char *path, size_t size)
{
    off_t len = dashs(path);

    return len > 0 ? (int)(len / (off_t)size) : 0;
}

int
get_records(const char *path, void *out, size_t size, int id, size_t number)
{
    ssize_t n;
    int fd;

    if (id < 1 || (fd = open(path, O_RDONLY)) < 0)
        return -1;
    do {
        n = pread(fd, out, size * number, (off_t)size * (id - 1));
    } while (n < 0 && errno == EINTR);
    close(fd);
    return n < 0 ? -1 : (int)(n / (ssize_t)size);
}
