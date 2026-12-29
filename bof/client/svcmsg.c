/*
 * svcmsg.c - the messages of services. See bof/include/svcmsg.h.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "client_int.h"
#include "svcmsg.h"

#include <sys/uio.h>

#define SVCMSG_MAX_REPLY (64 << 20)  // e.g. a mail

// Frees buf, which may have a password.
static void
wipe(char *buf, size_t len)
{
    if (buf)
        explicit_bzero(buf, len);
    free(buf);
}

static int
reserve(svcmsg_t *m, size_t n)
{
    if (m->failed)
        return -1;
    if (n > m->cap - m->len) {
        size_t cap = (m->len + n) * 2;
        char *buf = malloc(cap);
        if (!buf) {
            m->failed = 1;
            return -1;
        }
        if (m->len)
            memcpy(buf, m->buf, m->len);
        wipe(m->buf, m->len);
        m->buf = buf;
        m->cap = cap;
    }
    return 0;
}

void
svcmsg_add(svcmsg_t *m, const char *key, const void *value, size_t len)
{
    size_t klen = strlen(key);

    // The key, a space, the length, two newlines, and a NUL.
    if (reserve(m, klen + len + 32) < 0)
        return;
    m->len += sprintf(m->buf + m->len, "%s %zu\n", key, len);
    if (len)
        memcpy(m->buf + m->len, value, len);
    m->len += len;
    m->buf[m->len++] = '\n';
}

void
svcmsg_add_str(svcmsg_t *m, const char *key, const char *value)
{
    svcmsg_add(m, key, value, strlen(value));
}

void
svcmsg_add_int(svcmsg_t *m, const char *key, int64_t value)
{
    char s[32];
    svcmsg_add(m, key, s, snprintf(s, sizeof(s), "%lld", (long long)value));
}

void
svcmsg_free(svcmsg_t *m)
{
    wipe(m->buf, m->len);
    memset(m, 0, sizeof(*m));
}

// Splits the fields in place: a NUL after each key and value, their lengths
// staying as text. Returns 0, or -1 if they are bad.
static int
split_fields(svcmsg_t *m)
{
    char *p = m->buf, *end = p + m->len;

    while (p < end) {
        char *nl = memchr(p, '\n', end - p), *sp, *e;
        if (!nl)
            return -1;
        *nl = '\0';
        if (!(sp = strchr(p, ' ')) || sp == p || !isdigit((unsigned char)sp[1]))
            return -1;
        errno = 0;
        unsigned long long n = strtoull(sp + 1, &e, 10);
        if (errno || *e || n >= (unsigned long long)(end - nl - 1) ||
            nl[1 + n] != '\n')
            return -1;
        *sp = '\0';
        nl[1 + n] = '\0';
        p = nl + 1 + n + 1;
    }
    return 0;
}

const char *
svcmsg_next(const svcmsg_t *m, size_t *pos, const char **key, size_t *len)
{
    if (*pos >= m->len)
        return NULL;
    const char *k = m->buf + *pos, *n = k + strlen(k) + 1;
    const char *value = n + strlen(n) + 1;
    size_t sz = strtoull(n, NULL, 10);

    *pos = value + sz + 1 - m->buf;
    if (key)
        *key = k;
    if (len)
        *len = sz;
    return value;
}

const char *
svcmsg_get(const svcmsg_t *m, const char *key, size_t *len)
{
    size_t pos = 0;
    const char *k, *v;

    while ((v = svcmsg_next(m, &pos, &k, len)))
        if (strcmp(k, key) == 0)
            return v;
    return NULL;
}

int64_t
svcmsg_get_int(const svcmsg_t *m, const char *key, int64_t fallback)
{
    const char *v = svcmsg_get(m, key, NULL);
    char *e;

    if (!v || !*v)
        return fallback;
    int64_t n = strtoll(v, &e, 10);
    return *e ? fallback : n;
}

static int64_t
now_ms(void)
{
    struct timespec ts;

    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (int64_t)ts.tv_sec * 1000 + ts.tv_nsec / 1000000;
}

// Reads until the time deadline.
static ssize_t
read_some(int fd, char *buf, size_t sz, int64_t deadline)
{
    struct pollfd pfd = { .fd = fd, .events = POLLIN };
    int r;

    do {
        r = poll(&pfd, 1, MAX(0, deadline - now_ms()));
    } while (r < 0 && errno == EINTR);
    return r > 0 ? read(fd, buf, sz) : -1;
}

static int
read_reply(int fd, char *head, size_t head_sz, svcmsg_t *m, int64_t deadline)
{
    char buf[4096], *nl = NULL, *sp, *e;
    size_t n = 0, want;
    ssize_t r;

    // It is all that will come, so what follows the head is of it.
    while (!nl) {
        if (n == sizeof(buf) ||
            (r = read_some(fd, buf + n, sizeof(buf) - n, deadline)) <= 0)
            return -1;
        nl = memchr(buf + n, '\n', r);
        n += r;
    }
    *nl++ = '\0';
    n -= nl - buf;
    if (!(sp = strchr(buf, ' ')) || !isdigit((unsigned char)sp[1]))
        return -1;
    *sp = '\0';
    want = strtoul(sp + 1, &e, 10);
    if (*e || want > SVCMSG_MAX_REPLY || n > want ||
        strlcpy(head, buf, head_sz) >= head_sz || reserve(m, want + 1) < 0)
        return -1;
    memcpy(m->buf, nl, n);
    m->len = n;
    while (m->len < want) {
        if ((r = read_some(fd, m->buf + m->len, want - m->len, deadline)) <= 0)
            return -1;
        m->len += r;
    }
    return split_fields(m);
}

// Sends the head line and the fields, together if they fit.
static int
send_request(int fd, char *line, size_t n, const svcmsg_t *req)
{
    struct iovec v[2] = { { line, n }, { req->buf, req->len } };
    ssize_t r;

    do {
        r = writev(fd, v, req->len ? 2 : 1);
    } while (r < 0 && errno == EINTR);
    if (r < (ssize_t)n)
        return -1;
    r -= n;
    return (size_t)r == req->len ||
           towrite(fd, req->buf + r, req->len - r) == (int)(req->len - r) ? 0 : -1;
}

int
svcmsg_call(const char *socket, const char *command, svcmsg_t *req,
            char *head, size_t head_sz, svcmsg_t *reply, int timeout_ms)
{
    char line[128];
    int64_t deadline = now_ms() + timeout_ms;
    int fd = -1, r = -1;
    int n = snprintf(line, sizeof(line), "%s %zu\n", command, req->len);

    memset(reply, 0, sizeof(*reply));
    if (!req->failed && n > 0 && n < (int)sizeof(line)) {
        fd = toconnect3(socket, 0, MIN(SVC_CONNECT_TIMEOUT_US * 10,
                                       timeout_ms * 1000));
        if (fd < 0)
            r = -2;
        else if (send_request(fd, line, n, req) == 0)
            r = read_reply(fd, head, head_sz, reply, deadline);
    }
    if (fd >= 0)
        close(fd);
    svcmsg_free(req);
    if (r < 0)
        svcmsg_free(reply);
    return r;
}

const char svc_nothing[] = "";

void
svc_keep(const char **kept, const char *text)
{
    char *buf;

    if (*kept == svc_nothing) {
        if (!*text || !(buf = malloc(SVC_KEPT_SIZE)))
            return;
        *kept = buf;
    }
    strlcpy((char *)*kept, text, SVC_KEPT_SIZE);
}

int
svcmsg_ask(const char *socket, const char *command, svcmsg_t *req,
           svcmsg_t *reply, const char **error, int timeout_ms)
{
    svcmsg_t local;
    char head[16];
    const char *v;

    if (!reply)
        reply = &local;
    if (error)
        svc_keep(error, "");
    if (svcmsg_call(socket, command, req, head, sizeof(head), reply,
                    timeout_ms) < 0)
        return -1;
    if (strcmp(head, "OK") != 0) {
        v = svcmsg_get(reply, "error", NULL);
        if (error)
            svc_keep(error, v && *v ? v : "unknown");
        svcmsg_free(reply);
        return -1;
    }
    if (reply == &local)
        svcmsg_free(reply);
    return 0;
}
