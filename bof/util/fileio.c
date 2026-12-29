/*
 * fileio.c - files: what they are, copies, and lines appended to them.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#ifndef _GNU_SOURCE
#define _GNU_SOURCE  // nftw()
#endif
#include <errno.h>
#include <fcntl.h>
#include <ftw.h>
#include <limits.h>
#include <signal.h>
#include <stdarg.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <strings.h>
#include <unistd.h>
#include <sys/file.h>
#include <sys/stat.h>
#include <sys/wait.h>

#include "bof_config.h"
#include "bof_charset.h"
#include "bof_util.h"
#include "cleanup.h"

int
dashf(const char *path)
{
    struct stat st;

    return stat(path, &st) == 0 && S_ISREG(st.st_mode);
}

int
dashd(const char *path)
{
    struct stat st;

    return stat(path, &st) == 0 && S_ISDIR(st.st_mode);
}

off_t
dashs(const char *path)
{
    struct stat st;

    return stat(path, &st) == 0 ? st.st_size : -1;
}

time_t
dasht(const char *path)
{
    struct stat st;

    return stat(path, &st) == 0 ? st.st_mtime : 0;
}

/**
 * @param path	directory name
 * @return 0	if success
 */
int
Mkdir(const char *path)
{
    return mkdir(path, DEFAULT_FOLDER_CREATE_PERM);
}

/**
 * @param path	directory name
 * @param flags optional parameters
 * @return 0	if success
 */
int
OpenCreate(const char *path, int flags)
{
    return open(path, flags | O_CREAT, DEFAULT_FILE_CREATE_PERM);
}

static int
write_full(int fd, const char *buf, size_t len)
{
    while (len > 0) {
        ssize_t n = write(fd, buf, len);

        if (n < 0 && errno == EINTR)
            continue;
        if (n <= 0)
            return -1;
        buf += n;
        len -= n;
    }
    return 0;
}

int
Copy(const char *src, const char *dst)
{
    char buf[65536];
    int in = open(src, O_RDONLY), out, err = 0;
    ssize_t n = 0;

    if (in < 0)
        return -1;
    if ((out = OpenCreate(dst, O_WRONLY | O_TRUNC)) < 0) {
        close(in);
        return -1;
    }
    while (!err && ((n = read(in, buf, sizeof(buf))) > 0 ||
                    (n < 0 && errno == EINTR)))
        if (n > 0)
            err = write_full(out, buf, n);
    close(in);
    if (close(out) != 0)
        err = -1;
    return err || n < 0 ? -1 : 0;
}

// To another file system (e.g. from tmp/, or a home into purged/), mv does
// it: src may be a directory.
static int
move_by_mv(const char *src, const char *dst)
{
    struct sigaction dfl = { .sa_handler = SIG_DFL }, saved;
    int status = -1;
    pid_t pid, r;

    // Else its exit status may go to a handler, or nowhere.
    sigemptyset(&dfl.sa_mask);
    sigaction(SIGCHLD, &dfl, &saved);
    if ((pid = fork()) == 0) {
        execl("/bin/mv", "mv", "-f", "--", src, dst, (char *)NULL);
        _exit(127);
    }
    while (pid > 0 && (r = waitpid(pid, &status, 0)) < 0 && errno == EINTR)
        ;
    sigaction(SIGCHLD, &saved, NULL);
    return pid > 0 && r == pid && WIFEXITED(status) &&
        WEXITSTATUS(status) == 0 ? 0 : -1;
}

int
Rename(const char *src, const char *dst)
{
    if (rename(src, dst) == 0)
        return 0;
    return errno == EXDEV ? move_by_mv(src, dst) : -1;
}

/**
 * Recursively remove a file or directory tree (pure C, equivalent to rm -rf).
 *
 * @param path Path to file or directory
 * @return 0 on success, -1 on failure
 */
static int
rmtree_nftw_cb(const char *fpath, const struct stat *sb, int typeflag, struct FTW *ftwbuf)
{
    (void)sb; (void)typeflag; (void)ftwbuf;
    return remove(fpath);
}

int
RmTree(const char *path)
{
    if (!path || !*path)
        return -1;
    return nftw(path, rmtree_nftw_cb, 64, FTW_DEPTH | FTW_PHYS);
}

int
file_append_len(const char *file, const char *buf, int len)
{
    if (!file || !*file || !buf || len < 0)
        return -1;
    if (len == 0)
        return 0;

    autoclose int fd = open(file, O_WRONLY | O_CREAT | O_APPEND, DEFAULT_FILE_CREATE_PERM);
    if (fd < 0)
        return -1;

    int res;
    /* Linux / POSIX guarantees O_APPEND write <= 4KB (PIPE_BUF) is atomic without flock */
    if (len <= PIPE_BUF) {
        res = towrite(fd, buf, len);
    } else {
        flock(fd, LOCK_EX);
        res = towrite(fd, buf, len);
        flock(fd, LOCK_UN);
    }

    return (res == len) ? 0 : -1;
}

int file_append(const char *file, const char *string)
{
    if (!string)
        return -1;
    return file_append_len(file, string, strlen(string));
}

int
file_append_utf8(const char *file, const char *utf8)
{
    if (!utf8)
        return -1;
    if (!STORAGE_IS_BIG5)
        return file_append(file, utf8);
    size_t sz = strlen(utf8) + 1;
    autofree char *stored = malloc(sz);
    if (!stored)
        return -1;
    UTF8_TO_STORAGE(utf8, stored, sz);
    return file_append(file, stored);
}

/* Append a format string (with params) to a file. */
int
file_appendv(const char *file, const char *fmt, va_list ap)
{
    AUTO_VSTR(buf, fmt, ap);
    return file_append_len(file, buf, buf_len);
}

int
file_appendf(const char *file, const char *fmt, ...)
{
    va_list ap;
    va_start(ap, fmt);
    int ret = file_appendv(file, fmt, ap);
    va_end(ap);
    return ret;
}

int
file_appendf_utf8(const char *file, const char *fmt, ...)
{
    va_list ap;
    va_start(ap, fmt);
    AUTO_VSTR(buf, fmt, ap);
    va_end(ap);
    return buf_len < 0 ? -1 : file_append_utf8(file, buf);
}

// The line (from 1) whose first word is key, or 0.
int file_find_entry(const char *file, const char *key)
{
    FILE           *fp;
    char            buf[PATH_MAX], *ptr;
    int i = 0;

    if ((fp = fopen(file, "r")) == NULL)
	return 0;

    while (fgets(buf, sizeof(buf), fp)) {
	char *strtok_pos;
	i++;
	if ((ptr = strtok_r(buf, " \t\n\r", &strtok_pos)) && !strcasecmp(ptr, key)) {
	    fclose(fp);
	    return i;
	}
    }
    fclose(fp);
    return 0;
}

// Whether a line has key as its first word.
int file_exist_entry(const char *file, const char *key)
{
    return file_find_entry(file, key) > 0 ? 1 : 0;
}
