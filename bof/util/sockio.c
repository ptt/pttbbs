/*
 * sockio.c - connections, and reading and writing all of a buffer.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include <arpa/inet.h>
#include <errno.h>
#include <fcntl.h>
#include <limits.h>
#include <netinet/in.h>
#include <poll.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <sys/time.h>
#include <sys/un.h>
#include <unistd.h>

#include "bof_util.h"

/* "host:port" (host empty or "*": this machine), or else the path of a UNIX
 * socket. Returns the length of the address, 0 if there is none. */
static socklen_t
parse_address(const char *addr, struct sockaddr_storage *ss)
{
    memset(ss, 0, sizeof(*ss));
    if ((*addr < '0' || *addr > '9') && *addr != ':' && *addr != '*') {
        struct sockaddr_un *un = (struct sockaddr_un *)ss;

        un->sun_family = AF_UNIX;
        if (!*addr || strlcpy(un->sun_path, addr, sizeof(un->sun_path)) >=
            sizeof(un->sun_path))
            return 0;
        return sizeof(*un);
    }

    struct sockaddr_in *in = (struct sockaddr_in *)ss;
    char host[INET_ADDRSTRLEN];
    const char *colon = strchr(addr, ':');
    long port = colon ? strtol(colon + 1, NULL, 10) : 0;

    if (port <= 0 || port > 65535 || (size_t)(colon - addr) >= sizeof(host))
        return 0;
    memcpy(host, addr, colon - addr);
    host[colon - addr] = 0;
    in->sin_family = AF_INET;
    in->sin_port = htons((uint16_t)port);
    if (!*host || *host == '*')
        in->sin_addr.s_addr = htonl(INADDR_LOOPBACK);
    else if (inet_pton(AF_INET, host, &in->sin_addr) != 1)
        return 0;
    return sizeof(*in);
}

static void
set_timeout(int fd, int option, int sec, int usec)
{
    struct timeval tv = { .tv_sec = sec, .tv_usec = usec };
    setsockopt(fd, SOL_SOCKET, option, &tv, sizeof(tv));
}

/* connect() in ms milliseconds, for TCP: not every system goes by
 * SO_SNDTIMEO there. */
static int
connect_within(int fd, const struct sockaddr *sa, socklen_t len, int ms)
{
    int flags = fcntl(fd, F_GETFL), error = 0;
    socklen_t sz = sizeof(error);

    if (flags < 0 || fcntl(fd, F_SETFL, flags | O_NONBLOCK) < 0)
        return -1;
    if (connect(fd, sa, len) < 0) {
        struct pollfd p = { .fd = fd, .events = POLLOUT };

        if (errno != EINPROGRESS)
            return -1;
        if (poll(&p, 1, ms) <= 0 ||
            getsockopt(fd, SOL_SOCKET, SO_ERROR, &error, &sz) < 0 || error)
            return -1;
    }
    return fcntl(fd, F_SETFL, flags);
}

int
toconnect_timed(const char *addr, int timeout, int microseconds, int io_timeout)
{
    struct sockaddr_storage ss;
    const struct sockaddr *sa = (const struct sockaddr *)&ss;
    socklen_t len = parse_address(addr, &ss);
    int timed = timeout > 0 || (timeout == 0 && microseconds > 0);
    int fd, r;

    if (!len) {
        errno = EINVAL;
        return -1;
    }
    if ((fd = socket(ss.ss_family, SOCK_STREAM, 0)) < 0)
        return -1;
#ifdef SO_NOSIGPIPE
    setsockopt(fd, SOL_SOCKET, SO_NOSIGPIPE, &(int){ 1 }, sizeof(int));
#endif
    if (!timed) {
        r = connect(fd, sa, len);
    } else if (ss.ss_family == AF_UNIX) {
        /* Without blocking it would fail at once as the server is busy. */
        set_timeout(fd, SO_SNDTIMEO, timeout, microseconds);
        r = connect(fd, sa, len);
        set_timeout(fd, SO_SNDTIMEO, 0, 0);
    } else {
        int64_t ms = (int64_t)timeout * 1000 + (microseconds + 999) / 1000;
        r = connect_within(fd, sa, len, ms > INT_MAX ? INT_MAX : (int)ms);
    }
    if (r < 0) {
        close(fd);
        return -1;
    }
    if (io_timeout > 0) {
        set_timeout(fd, SO_RCVTIMEO, io_timeout, 0);
        set_timeout(fd, SO_SNDTIMEO, io_timeout, 0);
    }
    return fd;
}

int
toconnect3(const char *addr, int timeout, int microseconds)
{
    return toconnect_timed(addr, timeout, microseconds, 0);
}

/* Whether to try again after read() or write() gave r. */
static int
again(ssize_t r)
{
    if (r >= 0 || (errno != EINTR && errno != EAGAIN))
        return 0;
    if (errno == EAGAIN)
        usleep(10);
    return 1;
}

int
toread(int fd, void *buf, int len)
{
    int done = 0;

    while (done < len) {
        ssize_t r = read(fd, (char *)buf + done, len - done);
        if (r > 0)
            done += r;
        else if (!again(r))
            return -1;
    }
    return done;
}

int
towrite(int fd, const void *buf, int len)
{
    int done = 0;

    while (done < len) {
        ssize_t r = write(fd, (const char *)buf + done, len - done);
        if (r > 0)
            done += r;
        else if (!again(r))
            return -1;
    }
    return done;
}
