// The client of poll.svc (service/poll/daemon): one command per connection,
// a header line and its payload, then "OK <n>" and n bytes, or
// "ERR <code>". See include/pollsvc.h.

#include "bbs.h"
#include "poll_svc.h"

#include <poll.h>

#define POLLSVC_TIMEOUT_MS  (3000)
#define POLLSVC_MAX_REPLY   (4 << 20)

static char last_error[128];  // only read right after the failed call
static const char *poll_socket = GET_SVC_SOCKET(poll);

void
pollsvc_set_socket(const char *path)
{
    poll_socket = path ? path : GET_SVC_SOCKET(poll);
}

const char *
pollsvc_last_error(void)
{
    return last_error;
}

int
pollsvc_last_error_is(const char *code)
{
    size_t n = strlen(code);
    return strncmp(last_error, code, n) == 0 &&
           (last_error[n] == '\0' || last_error[n] == ' ');
}

static void
set_error(const char *fmt, ...) GCC_CHECK_FORMAT(1, 2);

static void
set_error(const char *fmt, ...)
{
    va_list ap;
    va_start(ap, fmt);
    vsnprintf(last_error, sizeof(last_error), fmt, ap);
    va_end(ap);
}

// --------------------------------------------------------------------------
// Text

// To the service: mbbsd's encoding (a line).
static void
to_service(const char *s, char *out, size_t sz)
{
    MB_TO_SERVICE(s ? s : "", out, sz);
    for (char *p = out; *p; p++)
        if (*p == '\t' || *p == '\r' || *p == '\n')
            *p = ' ';
}

// From the service: a line into mbbsd's encoding.
static void
from_service(const char *s, char *out, size_t sz)
{
    SERVICE_TO_MB(s, out, sz);
}

// To the service: text of the files, as a malloc'd string.
static char *
text_to_service(const char *s, size_t len, size_t *outlen)
{
    size_t sz = len * 4 + 1;
    char *out = malloc(sz);
    if (!out)
        return NULL;
    if (len == 0)
        out[0] = '\0';
    else
        STORAGE_TO_SERVICE_N(s, len, out, sz);
    *outlen = strlen(out);
    return out;
}

// From the service: n bytes into the encoding of the files, malloc'd.
// Dual-color characters stay SGR 66, as the site keeps them.
static char *
text_from_service(const char *s, size_t n)
{
    char *out = malloc(n + 1);
    if (!out)
        return NULL;
#if STORAGE_IS_BIG5
    service_to_big5_n(s, n, out, n + 1);
#else
    memcpy(out, s, n);
    out[n] = '\0';
#endif
    return out;
}

// --------------------------------------------------------------------------
// IPC

static int
wait_read(int fd)
{
    struct pollfd pfd = { .fd = fd, .events = POLLIN };
    int pr;
    do {
        pr = poll(&pfd, 1, POLLSVC_TIMEOUT_MS);
    } while (pr < 0 && errno == EINTR);
    return pr > 0 ? 0 : -1;
}

// Sends hdr (a line, without its newline) and the payload; the reply
// payload, malloc'd and NUL terminated, in *out (if given) and its length in
// *outlen. Returns 0 on OK, else -1 with the error set.
static int
call(const char *hdr, const void *payload, size_t len, char **out,
     size_t *outlen)
{
    char line[256], head[64];
    size_t hl = 0, want = 0;
    char *buf = NULL;
    int fd, n;

    if (out)
        *out = NULL;
    n = snprintf(line, sizeof(line), "%s\n", hdr);
    if (n < 0 || n >= (int)sizeof(line)) {
        set_error("bad_request too long");
        return -1;
    }
    if ((fd = toconnect3(poll_socket, 0, SVC_CONNECT_TIMEOUT_US * 10)) < 0) {
        set_error(POLLSVC_ERR_UNAVAILABLE " cannot connect to poll.svc");
        return -1;
    }
    if (towrite(fd, line, n) != n ||
        (payload && len && towrite(fd, payload, len) != (int)len)) {
        set_error(POLLSVC_ERR_UNAVAILABLE " cannot write to poll.svc");
        close(fd);
        return -1;
    }
    // The reply line, a byte at a time: it is short.
    for (;;) {
        char c;
        if (wait_read(fd) < 0 || read(fd, &c, 1) != 1) {
            set_error(POLLSVC_ERR_UNAVAILABLE " no reply from poll.svc");
            close(fd);
            return -1;
        }
        if (c == '\n')
            break;
        if (hl < sizeof(head) - 1)
            head[hl++] = c;
    }
    head[hl] = '\0';
    if (strncmp(head, "ERR ", 4) == 0) {
        set_error("%s", head + 4);
        close(fd);
        return -1;
    }
    if (sscanf(head, "OK %zu", &want) != 1 || want > POLLSVC_MAX_REPLY) {
        set_error(POLLSVC_ERR_UNAVAILABLE " bad reply");
        close(fd);
        return -1;
    }
    if (!(buf = malloc(want + 1))) {
        set_error(POLLSVC_ERR_UNAVAILABLE " out of memory");
        close(fd);
        return -1;
    }
    for (size_t got = 0; got < want;) {
        ssize_t r;
        if (wait_read(fd) < 0 || (r = read(fd, buf + got, want - got)) <= 0) {
            set_error(POLLSVC_ERR_UNAVAILABLE " short reply");
            free(buf);
            close(fd);
            return -1;
        }
        got += r;
    }
    close(fd);
    buf[want] = '\0';
    last_error[0] = '\0';
    if (outlen)
        *outlen = want;
    if (out)
        *out = buf;
    else
        free(buf);
    return 0;
}

// A growing payload.
typedef struct {
    char  *p;
    size_t len, cap;
    int    failed;
} buf_t;

static void
buf_add(buf_t *b, const void *s, size_t n)
{
    if (b->failed)
        return;
    if (b->len + n + 1 > b->cap) {
        size_t cap = (b->len + n + 1) * 2;
        char *p = realloc(b->p, cap);
        if (!p) {
            b->failed = 1;
            return;
        }
        b->p = p;
        b->cap = cap;
    }
    memcpy(b->p + b->len, s, n);
    b->len += n;
    b->p[b->len] = '\0';
}

static void
buf_printf(buf_t *b, const char *fmt, ...) GCC_CHECK_FORMAT(2, 3);

static void
buf_printf(buf_t *b, const char *fmt, ...)
{
    char tmp[1024];
    va_list ap;
    va_start(ap, fmt);
    int n = vsnprintf(tmp, sizeof(tmp), fmt, ap);
    va_end(ap);
    if (n > 0)
        buf_add(b, tmp, n < (int)sizeof(tmp) ? (size_t)n : sizeof(tmp) - 1);
}

// "<key> <m>\n" and the text of the files, converted.
static void
buf_block(buf_t *b, const char *key, const char *text, size_t len)
{
    size_t n = 0;
    char *u = text_to_service(text ? text : "", text ? len : 0, &n);
    if (!u) {
        b->failed = 1;
        return;
    }
    buf_printf(b, "%s %zu\n", key, n);
    buf_add(b, u, n);
    free(u);
}

// Sends a command with the payload b (freed) and its header prefix.
static int
call_payload(const char *prefix, buf_t *b, char **out, size_t *outlen)
{
    char hdr[128];
    int r;

    if (b->failed) {
        free(b->p);
        set_error("bad_request out of memory");
        return -1;
    }
    snprintf(hdr, sizeof(hdr), "%s %zu", prefix, b->len);
    r = call(hdr, b->p, b->len, out, outlen);
    free(b->p);
    return r;
}

// --------------------------------------------------------------------------
// Parsing

// The next line of [*p, end) (its newline cut), or NULL at the end.
static char *
next_line(char **p, char *end)
{
    char *s = *p, *nl;
    if (s >= end)
        return NULL;
    nl = memchr(s, '\n', end - s);
    if (nl) {
        *nl = '\0';
        *p = nl + 1;
    } else {
        *p = end;
    }
    return s;
}

// Splits s at tabs into at most max fields; returns how many.
static int
split_tabs(char *s, char **f, int max)
{
    int n = 0;
    f[n++] = s;
    while (n < max && (s = strchr(s, '\t'))) {
        *s++ = '\0';
        f[n++] = s;
    }
    return n;
}

static int
parse_brief(char *line, pollsvc_brief_t *b)
{
    char *f[6];
    if (split_tabs(line, f, 6) != 6)
        return -1;
    memset(b, 0, sizeof(*b));
    b->id = atoll(f[0]);
    b->close_at = atoll(f[1]);
    b->max_choices = atoi(f[2]);
    b->voted = strchr(f[3], 'v') != NULL;
    b->skipped = strchr(f[3], 's') != NULL;
    b->is_private = strchr(f[3], 'p') != NULL;
    b->post_id = atoi(f[4]);
    from_service(f[5], b->title, sizeof(b->title));
    return 0;
}

// Parses the reply of GET_POLL or GET_POLL_RESULTS into out.
static int
parse_poll(char *buf, size_t len, pollsvc_poll_t *out, int with_votes)
{
    char *p = buf, *end = buf + len, *line;
    int got_brief = 0;

    memset(out, 0, sizeof(*out));
    out->max_badpost = -1;
    while ((line = next_line(&p, end))) {
        char *sp = strchr(line, ' ');
        char *val = sp ? sp + 1 : NULL;
        size_t klen = sp ? (size_t)(sp - line) : strlen(line);

#define KEY(k) (klen == strlen(k) && strncmp(line, k, klen) == 0)
        if (KEY("poll") && val) {
            char status[16] = "", board[32] = "";
            unsigned long long creator = 0;
            int removed = 0;
            long long published = 0, closed = 0;
            sscanf(val, "%d %llu %15s %d %lld %lld %31s",
                   &out->community_id, &creator, status, &removed,
                   &published, &closed, board);
            if (strcmp(board, "-") != 0)
                strlcpy(out->board, board, sizeof(out->board));
            out->creator = creator;
            out->closed_status = strcmp(status, "open") != 0;
            out->removed = removed;
            out->published = published;
            out->closed = closed;
        } else if (KEY("limits") && val) {
            int priv = 0;
            long long reg = 0;
            sscanf(val, "%d %lld %d", &priv, &reg, &out->min_login_days);
            out->b.is_private = priv;
            out->registered_before = reg;
        } else if (KEY("log") && val) {
            int a = 0, b = 0, c = 0, d = 0;
            sscanf(val, "%d %d %d %d", &a, &b, &c, &d);
            out->log_voter = a;
            out->log_ip = b;
            out->log_time = c;
            out->log_choice = d;
        } else if (KEY("kind") && val) {
            sscanf(val, "%15s %d", out->kind, &out->max_badpost);
        } else if (KEY("petition_type") && val) {
            strlcpy(out->petition_type, val, sizeof(out->petition_type));
        } else if (KEY("option") && val) {
            char *f[3];
            int n = split_tabs(val, f, with_votes ? 3 : 2);
            pollsvc_option_t *o = realloc(out->options,
                                          sizeof(*o) * (out->noptions + 1));
            if (!o || n != (with_votes ? 3 : 2))
                goto fail;
            out->options = o;
            o += out->noptions++;
            memset(o, 0, sizeof(*o));
            o->id = atoll(f[0]);
            if (with_votes)
                o->votes = atoi(f[1]);
            from_service(f[n - 1], o->text, sizeof(o->text));
        } else if (KEY("voters") && val) {
            out->voters = atoi(val);
        } else if (KEY("voter") && val) {
            char *f[4];
            pollsvc_voter_t *v = realloc(out->logged,
                                         sizeof(*v) * (out->nlogged + 1));
            if (!v || split_tabs(val, f, 4) != 4)
                goto fail;
            out->logged = v;
            v += out->nlogged++;
            memset(v, 0, sizeof(*v));
            v->person = strtoull(f[0], NULL, 10);
            v->time = atoll(f[1]);
            from_service(f[2], v->ip, sizeof(v->ip));
            for (char *c = f[3], *save = NULL, *t;
                 (t = strtok_r(c, ",", &save)); c = NULL) {
                int64_t *ch = realloc(v->choices,
                                      sizeof(*ch) * (v->nchoices + 1));
                if (!ch)
                    goto fail;
                v->choices = ch;
                ch[v->nchoices++] = atoll(t);
            }
        } else if (KEY("comment") && val) {
            unsigned long long person = 0;
            size_t m = 0;
            pollsvc_comment_t *c;
            if (sscanf(val, "%llu %zu", &person, &m) != 2 ||
                m > (size_t)(end - p))
                goto fail;
            c = realloc(out->comments, sizeof(*c) * (out->ncomments + 1));
            if (!c)
                goto fail;
            out->comments = c;
            c += out->ncomments++;
            c->person = person;
            c->text = text_from_service(p, m);
            p += m;
            if (!c->text)
                goto fail;
        } else if (KEY("body") && val) {
            size_t m = strtoul(val, NULL, 10);
            if (m > (size_t)(end - p))
                goto fail;
            free(out->body);
            out->body = text_from_service(p, m);
            p += m;
            if (!out->body)
                goto fail;
        } else if (!got_brief && klen > 0 && isdigit((unsigned char)line[0])) {
            uint8_t priv = out->b.is_private;
            if (parse_brief(line, &out->b) < 0)
                goto fail;
            out->b.is_private |= priv;
            got_brief = 1;
        }
#undef KEY
    }
    if (!got_brief)
        goto fail;
    if (!out->body)
        out->body = strdup("");
    return 0;

fail:
    pollsvc_poll_free(out);
    set_error(POLLSVC_ERR_UNAVAILABLE " bad reply");
    return -1;
}

void
pollsvc_poll_free(pollsvc_poll_t *p)
{
    if (!p)
        return;
    free(p->options);
    for (int i = 0; i < p->nlogged; i++)
        free(p->logged[i].choices);
    free(p->logged);
    for (int i = 0; i < p->ncomments; i++)
        free(p->comments[i].text);
    free(p->comments);
    free(p->body);
    memset(p, 0, sizeof(*p));
}

// --------------------------------------------------------------------------
// Calls

int
pollsvc_create(int32_t community, uint64_t creator, const pollsvc_new_t *p,
               int64_t *id)
{
    char prefix[96], line[POLLSVC_TITLE_SIZE * 3], *out = NULL;
    buf_t b = {0};

    to_service(p->board, line, sizeof(line));
    buf_printf(&b, "board %s\n", line);
    if (p->post_id > 0)
        buf_printf(&b, "post_id %d\n", p->post_id);
    if (p->kind && *p->kind)
        buf_printf(&b, "kind %s\n", p->kind);
    if (p->petition_type && *p->petition_type)
        buf_printf(&b, "petition_type %s\n", p->petition_type);
    if (p->has_max_badpost)
        buf_printf(&b, "max_badpost %d\n", p->max_badpost);
    to_service(p->title, line, sizeof(line));
    buf_printf(&b, "title %s\n", line);
    buf_printf(&b, "close_at %lld\nmax_choices %d\nprivate %d\n",
               (long long)p->close_at, p->max_choices, p->is_private ? 1 : 0);
    buf_printf(&b, "registered_before %lld\nmin_login_days %d\n",
               (long long)p->registered_before, p->min_login_days);
    buf_printf(&b, "log %d %d %d %d\n", !!p->log_voter, !!p->log_ip,
               !!p->log_time, !!p->log_choice);
    for (int i = 0; i < p->noptions; i++) {
        to_service(p->options[i], line, sizeof(line));
        buf_printf(&b, "option %s\n", line);
    }
    buf_block(&b, "body", p->body, p->body_len);
    snprintf(prefix, sizeof(prefix), "CREATE_POLL %d %llu", community,
             (unsigned long long)creator);
    if (call_payload(prefix, &b, &out, NULL) < 0)
        return -1;
    if (id)
        *id = atoll(out);
    free(out);
    return 0;
}

int
pollsvc_remove_community(int32_t community)
{
    char hdr[64], *buf;
    int n;

    snprintf(hdr, sizeof(hdr), "REMOVE_COMMUNITY_POLLS %d", community);
    if (call(hdr, NULL, 0, &buf, NULL) < 0)
        return -1;
    n = atoi(buf);
    free(buf);
    return n;
}

int
pollsvc_set_post(int64_t id, int32_t post_id)
{
    char hdr[96];
    snprintf(hdr, sizeof(hdr), "SET_POLL_POST %lld %d", (long long)id, post_id);
    return call(hdr, NULL, 0, NULL, NULL);
}

int
pollsvc_list(int32_t community, uint64_t person, pollsvc_brief_t *out, int max)
{
    char hdr[96], *buf, *p, *line;
    size_t len;
    int n = 0;

    snprintf(hdr, sizeof(hdr), "GET_POLLS %d %llu", community,
             (unsigned long long)person);
    if (call(hdr, NULL, 0, &buf, &len) < 0)
        return -1;
    p = buf;
    while (n < max && (line = next_line(&p, buf + len)))
        if (parse_brief(line, &out[n]) == 0)
            n++;
    free(buf);
    return n;
}

int
pollsvc_has_unvoted(int32_t community, uint64_t person)
{
    char hdr[96], *buf;
    int r;

    snprintf(hdr, sizeof(hdr), "HAS_UNVOTED %d %llu", community,
             (unsigned long long)person);
    if (call(hdr, NULL, 0, &buf, NULL) < 0)
        return -1;
    r = buf[0] == '1';
    free(buf);
    return r;
}

int
pollsvc_get(int64_t id, uint64_t person, pollsvc_poll_t *out)
{
    char hdr[96], *buf;
    size_t len;
    int r;

    snprintf(hdr, sizeof(hdr), "GET_POLL %lld %llu", (long long)id,
             (unsigned long long)person);
    if (call(hdr, NULL, 0, &buf, &len) < 0)
        return -1;
    r = parse_poll(buf, len, out, 0);
    free(buf);
    return r;
}

int
pollsvc_get_by_post(int32_t post_id, uint64_t person, pollsvc_poll_t *out)
{
    char hdr[96], *buf;
    size_t len;
    int r;

    snprintf(hdr, sizeof(hdr), "GET_POLL_BY_POST %d %llu", post_id,
             (unsigned long long)person);
    if (call(hdr, NULL, 0, &buf, &len) < 0)
        return -1;
    r = parse_poll(buf, len, out, 1);
    free(buf);
    return r;
}

int
pollsvc_results(int64_t id, pollsvc_poll_t *out)
{
    char hdr[96], *buf;
    size_t len;
    int r;

    snprintf(hdr, sizeof(hdr), "GET_POLL_RESULTS %lld", (long long)id);
    if (call(hdr, NULL, 0, &buf, &len) < 0)
        return -1;
    r = parse_poll(buf, len, out, 1);
    free(buf);
    return r;
}

int
pollsvc_vote(int64_t id, uint64_t person, const int64_t *choices, int n,
             const char *ip, const char *comment)
{
    char prefix[96], line[POLLSVC_IP_SIZE * 3];
    buf_t b = {0};

    for (int i = 0; i < n; i++)
        buf_printf(&b, "choice %lld\n", (long long)choices[i]);
    if (ip && *ip) {
        to_service(ip, line, sizeof(line));
        buf_printf(&b, "ip %s\n", line);
    }
    if (comment && *comment)
        buf_block(&b, "comment", comment, strlen(comment));
    snprintf(prefix, sizeof(prefix), "CREATE_POLL_VOTE %lld %llu",
             (long long)id, (unsigned long long)person);
    return call_payload(prefix, &b, NULL, NULL);
}

int
pollsvc_skip(int64_t id, uint64_t person)
{
    char hdr[96];
    snprintf(hdr, sizeof(hdr), "SKIP_POLL %lld %llu", (long long)id,
             (unsigned long long)person);
    return call(hdr, NULL, 0, NULL, NULL);
}

int
pollsvc_close(int64_t id)
{
    char hdr[64];
    snprintf(hdr, sizeof(hdr), "CLOSE_POLL %lld", (long long)id);
    return call(hdr, NULL, 0, NULL, NULL);
}

int
pollsvc_remove(int64_t id)
{
    char hdr[64];
    snprintf(hdr, sizeof(hdr), "REMOVE_POLL %lld", (long long)id);
    return call(hdr, NULL, 0, NULL, NULL);
}

int
pollsvc_due_reports(int64_t *ids, int max)
{
    char *buf, *p, *line;
    size_t len;
    int n = 0;

    if (call("LIST_DUE_REPORTS", NULL, 0, &buf, &len) < 0)
        return -1;
    p = buf;
    while (n < max && (line = next_line(&p, buf + len)))
        if (*line)
            ids[n++] = atoll(line);
    free(buf);
    return n;
}

int
pollsvc_ack_report(int64_t id, int32_t post_id)
{
    char hdr[96];
    snprintf(hdr, sizeof(hdr), "ACK_POLL_REPORT %lld %d", (long long)id,
             post_id);
    return call(hdr, NULL, 0, NULL, NULL);
}
