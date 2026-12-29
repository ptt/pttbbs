/*
 * Tests of the files, times and text below bof (bof/util/).
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include <errno.h>
#include <fcntl.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/un.h>
#include <arpa/inet.h>
#include <netinet/in.h>

#include "bof_util.h"
#include "bof_test.h"

int bof_test_failures;

static char dir[] = "/tmp/bof_test_XXXXXX";

static void
put(const char *path, const char *text, size_t len)
{
    FILE *fp = fopen(path, "w");

    fwrite(text, 1, len, fp);
    fclose(fp);
}

static void
test_stat(void)
{
    put("f", "12345", 5);
    mkdir("d", 0755);
    EXPECT(symlink("f", "l") == 0);
    EXPECT_INT(dashf("f"), 1);
    EXPECT_INT(dashf("l"), 1);
    EXPECT_INT(dashf("d"), 0);
    EXPECT_INT(dashf("none"), 0);
    EXPECT_INT(dashd("d"), 1);
    EXPECT_INT(dashd("f"), 0);
    EXPECT_INT(dashd("none"), 0);
    EXPECT_INT(dashs("f"), 5);
    EXPECT_INT(dashs("none"), -1);
    EXPECT(dasht("f") > 1700000000);
    EXPECT_INT(dasht("none"), 0);
}

static void
test_copy(void)
{
    size_t len = 200001;
    char *a = malloc(len), *b = malloc(len);
    FILE *fp;

    for (size_t i = 0; i < len; i++)
        a[i] = (char)(i * 7);
    put("big", a, len);
    put("over", "longer than what is copied over it", 34);
    EXPECT_INT(Copy("big", "copy"), 0);
    EXPECT_INT(dashs("copy"), (long)len);
    fp = fopen("copy", "r");
    EXPECT_INT(fread(b, 1, len, fp), (long)len);
    fclose(fp);
    EXPECT(memcmp(a, b, len) == 0);
    EXPECT_INT(Copy("f", "over"), 0);
    EXPECT_INT(dashs("over"), 5);
    EXPECT_INT(Copy("none", "copy2"), -1);
    EXPECT_INT(dashf("copy2"), 0);
    EXPECT_INT(Copy("f", "none/copy"), -1);
    // Not taken for done if it cannot be written, or read.
    if (access("/dev/full", W_OK) == 0)
        EXPECT_INT(Copy("f", "/dev/full"), -1);
    EXPECT_INT(Copy("d", "copy3"), -1);
    free(a);
    free(b);
}

static void
test_rename(void)
{
    char shm[] = "/dev/shm/bof_test_XXXXXX", to[64];
    struct stat here, there;

    put("r", "abc", 3);
    EXPECT_INT(Rename("r", "r2"), 0);
    EXPECT_INT(dashf("r"), 0);
    EXPECT_INT(dashs("r2"), 3);
    EXPECT_INT(Rename("none", "r3"), -1);
    if (!mkdtemp(shm))
        return;
    if (stat(".", &here) == 0 && stat(shm, &there) == 0 &&
        here.st_dev != there.st_dev) {
        // A directory, with a name that a shell or mv would take otherwise,
        // and children that nobody waits for.
        signal(SIGCHLD, SIG_IGN);
        mkdir("-x;y", 0755);
        put("-x;y/in", "1", 1);
        snprintf(to, sizeof(to), "%s/moved", shm);
        EXPECT_INT(Rename("-x;y", to), 0);
        EXPECT_INT(dashd("-x;y"), 0);
        strlcat(to, "/in", sizeof(to));
        EXPECT_INT(dashs(to), 1);
        EXPECT(signal(SIGCHLD, SIG_DFL) == SIG_IGN);
        snprintf(to, sizeof(to), "%s/none/moved", shm);
        EXPECT_INT(Rename("r2", to), -1);
        EXPECT_INT(dashs("r2"), 3);
    }
    EXPECT_INT(RmTree(shm), 0);
    EXPECT_INT(dashd(shm), 0);
}

static void
test_records(void)
{
    int out[8] = { 0 };
    const int in[5] = { 10, 20, 30, 40, 50 };

    put("rec", (const char *)in, sizeof(in));
    EXPECT_INT(get_num_records("rec", sizeof(int)), 5);
    EXPECT_INT(get_num_records("none", sizeof(int)), 0);
    EXPECT_INT(get_records("rec", out, sizeof(int), 2, 3), 3);
    EXPECT(out[0] == 20 && out[2] == 40 && out[3] == 0);
    EXPECT_INT(get_records("rec", out, sizeof(int), 5, 8), 1);
    EXPECT_INT(get_records("rec", out, sizeof(int), 6, 1), 0);
    EXPECT_INT(get_records("rec", out, sizeof(int), 0, 1), -1);
    EXPECT_INT(get_records("none", out, sizeof(int), 1, 1), -1);
    // A record not written whole is none.
    put("rec", (const char *)in, sizeof(in) - 1);
    EXPECT_INT(get_num_records("rec", sizeof(int)), 4);
    EXPECT_INT(get_records("rec", out, sizeof(int), 4, 2), 1);
}

static void
test_time(void)
{
    time4_t t = 0, late = (time4_t)2200000000u;
    time_t now = time(NULL);
    struct tm tm;

    EXPECT(time4_diff(time4(&t), time_to_time4(now)) <= 1);
    EXPECT(time4_diff(time4(NULL), t) <= 1);
    // Past 2038.
    setenv("TZ", "UTC", 1);
    tzset();
    EXPECT_STR(Cdatelite4(&late), "09/18/2039 23:06:40");
    EXPECT_INT(localtime4_r(&late, &tm)->tm_year, 139);
    EXPECT_STR(CdateHM(4000000000), "10/02/2096 07:06");
}

/* A listening socket at sa. */
static int
serve(int family, const void *sa, socklen_t len, int backlog)
{
    int fd = socket(family, SOCK_STREAM, 0);

    EXPECT(fd >= 0 && bind(fd, sa, len) == 0 && listen(fd, backlog) == 0);
    return fd;
}

/* What is written to fd gets to who accepts it, and then its end. */
static void
exchange(int server, int fd)
{
    char buf[8] = "";
    int peer = accept(server, NULL, NULL);

    EXPECT(fd >= 0 && peer >= 0);
    EXPECT(!(fcntl(fd, F_GETFL) & O_NONBLOCK));
    EXPECT_INT(towrite(fd, "hello", 5), 5);
    EXPECT_INT(toread(peer, buf, 2), 2);
    EXPECT_INT(toread(peer, buf + 2, 3), 3);
    EXPECT_STR(buf, "hello");
    close(fd);
    EXPECT_INT(toread(peer, buf, 1), -1);
    close(peer);
}

static void
test_sockets(void)
{
    struct sockaddr_un un = { .sun_family = AF_UNIX, .sun_path = "sock" };
    struct sockaddr_in in = { .sin_family = AF_INET };
    socklen_t len = sizeof(in);
    char addr[32], name[200];
    int server, fds[8], n = 0;

    server = serve(AF_UNIX, &un, sizeof(un), 1);
    exchange(server, toconnect3("sock", -1, 0));
    exchange(server, toconnect3("sock", 1, 0));
    exchange(server, toconnect_timed("sock", 0, 50000, 1));
    /* No one accepts: it gives up in time once the queue is full. */
    while (n < 8 && (fds[n] = toconnect3("sock", 0, 50000)) >= 0)
        n++;
    EXPECT(n < 8);
    while (n > 0)
        close(fds[--n]);
    close(server);
    EXPECT_INT(toconnect3("sock", 0, 50000), -1);

    in.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
    server = serve(AF_INET, &in, sizeof(in), 5);
    EXPECT(getsockname(server, (struct sockaddr *)&in, &len) == 0);
    snprintf(addr, sizeof(addr), "127.0.0.1:%d", ntohs(in.sin_port));
    exchange(server, toconnect3(addr, -1, 0));
    exchange(server, toconnect3(addr, 1, 0));
    exchange(server, toconnect3(addr + 9, 1, 0)); /* ":port" */
    close(server);
    EXPECT_INT(toconnect3(addr, 1, 0), -1);

    EXPECT_INT(toconnect3("", 1, 0), -1);
    EXPECT_INT(toconnect3("127.0.0.1", 1, 0), -1);
    EXPECT_INT(toconnect3("127.0.0.1:0", 1, 0), -1);
    EXPECT_INT(toconnect3("127.0.0.999:80", 1, 0), -1);
    memset(name, 'x', sizeof(name) - 1);
    name[sizeof(name) - 1] = 0;
    EXPECT_INT(toconnect3(name, 1, 0), -1);
}

int
main(void)
{
    if (!mkdtemp(dir) || chdir(dir) != 0)
        return 1;
    RUN(test_stat);
    RUN(test_copy);
    RUN(test_rename);
    RUN(test_records);
    RUN(test_time);
    RUN(test_sockets);
    if (chdir("/") != 0 || RmTree(dir) != 0)
        fprintf(stderr, "could not remove %s\n", dir);
    return bof_test_report();
}
