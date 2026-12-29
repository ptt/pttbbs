// The messages of services. See include/svcmsg.h.

#include "bbs.h"
#include "svcmsg.h"

#include <poll.h>

#define SVCMSG_MAX_REPLY (4 << 20)

static int
reserve(svcmsg_t *m, size_t n)
{
    if (m->failed)
        return -1;
    if (n > m->cap - m->len) {
        size_t cap = (m->len + n) * 2;
        char *buf = realloc(m->buf, cap);
        if (!buf) {
            m->failed = 1;
            return -1;
        }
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
    free(m->buf);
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

static ssize_t
read_some(int fd, char *buf, size_t sz, int timeout_ms)
{
    struct pollfd pfd = { .fd = fd, .events = POLLIN };
    int r;

    do {
        r = poll(&pfd, 1, timeout_ms);
    } while (r < 0 && errno == EINTR);
    return r > 0 ? read(fd, buf, sz) : -1;
}

static int
read_reply(int fd, char *head, size_t head_sz, svcmsg_t *m, int timeout_ms)
{
    char line[128], *sp, *e;
    size_t n = 0, want;

    // A byte at a time: it is short, and what follows is not to be taken.
    for (;;) {
        if (n == sizeof(line) || read_some(fd, line + n, 1, timeout_ms) != 1)
            return -1;
        if (line[n] == '\n')
            break;
        n++;
    }
    line[n] = '\0';
    if (!(sp = strchr(line, ' ')) || !isdigit((unsigned char)sp[1]))
        return -1;
    *sp = '\0';
    want = strtoul(sp + 1, &e, 10);
    if (*e || want > SVCMSG_MAX_REPLY || strlcpy(head, line, head_sz) >= head_sz ||
        reserve(m, want + 1) < 0)
        return -1;
    while (m->len < want) {
        ssize_t r = read_some(fd, m->buf + m->len, want - m->len, timeout_ms);
        if (r <= 0)
            return -1;
        m->len += r;
    }
    return split_fields(m);
}

int
svcmsg_call(const char *socket, const char *command, svcmsg_t *req,
            char *head, size_t head_sz, svcmsg_t *reply, int timeout_ms)
{
    char line[128];
    int fd = -1, r = -1;
    int n = snprintf(line, sizeof(line), "%s %zu\n", command, req->len);

    memset(reply, 0, sizeof(*reply));
    if (!req->failed && n > 0 && n < (int)sizeof(line) &&
        (fd = toconnect3(socket, 0, SVC_CONNECT_TIMEOUT_US * 10)) >= 0 &&
        towrite(fd, line, n) == n &&
        (!req->len || towrite(fd, req->buf, req->len) == (int)req->len))
        r = read_reply(fd, head, head_sz, reply, timeout_ms);
    if (fd >= 0)
        close(fd);
    svcmsg_free(req);
    if (r < 0)
        svcmsg_free(reply);
    return r;
}
