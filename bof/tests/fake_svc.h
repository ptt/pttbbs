/*
 * A service for the tests of its clients: speaks the protocol of the services
 * (svcmsg.h) in a thread, answering as the test says.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#ifndef BOF_FAKE_SVC_H
#define BOF_FAKE_SVC_H

#include <pthread.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <sys/un.h>

#include "svcmsg.h"

// Gives the head of the reply (OK or ERR), and its fields in *reply.
typedef const char *(*fake_svc_fn)(const char *cmd, const svcmsg_t *req,
                                   svcmsg_t *reply);

typedef struct {
    int fd;
    fake_svc_fn answer;
} fake_svc_t;

// Splits the fields that were read into m, as svcmsg_call() does.
static void
fake_svc_split(svcmsg_t *m)
{
    for (char *p = m->buf; p < m->buf + m->len;) {
        char *nl = strchr(p, '\n'), *sp = strchr(p, ' ');
        size_t n = strtoul(sp + 1, NULL, 10);
        *sp = *nl = nl[1 + n] = '\0';
        p = nl + 1 + n + 1;
    }
}

static void
fake_svc_answer(FILE *fp, fake_svc_fn answer)
{
    char cmd[64], line[128];
    svcmsg_t req = { 0 }, reply = { 0 };
    size_t size;

    if (!fgets(line, sizeof(line), fp) ||
        sscanf(line, "%63s %zu", cmd, &size) != 2)
        return;
    req.buf = malloc(size + 1);
    req.len = fread(req.buf, 1, size, fp);
    if (req.len == size) {
        fake_svc_split(&req);
        const char *head = answer(cmd, &req, &reply);
        fprintf(fp, "%s %zu\n", head, reply.len);
        if (reply.len)
            fwrite(reply.buf, 1, reply.len, fp);
    }
    svcmsg_free(&reply);
    svcmsg_free(&req);
}

static void *
fake_svc_serve(void *arg)
{
    const fake_svc_t *s = arg;
    int fd;

    while ((fd = accept(s->fd, NULL, NULL)) >= 0) {
        FILE *fp = fdopen(fd, "r+");
        fake_svc_answer(fp, s->answer);
        fclose(fp);
    }
    return NULL;
}

// One in a program.
static void
fake_svc_start(const char *path, fake_svc_fn answer)
{
    struct sockaddr_un addr = { .sun_family = AF_UNIX };
    static fake_svc_t s;
    pthread_t t;

    s.answer = answer;
    snprintf(addr.sun_path, sizeof(addr.sun_path), "%s", path);
    s.fd = socket(AF_UNIX, SOCK_STREAM, 0);
    if (s.fd < 0 || bind(s.fd, (struct sockaddr *)&addr, sizeof(addr)) != 0 ||
        listen(s.fd, 8) != 0 ||
        pthread_create(&t, NULL, fake_svc_serve, &s) != 0) {
        perror(path);
        exit(1);
    }
    pthread_detach(t);
}

#endif
