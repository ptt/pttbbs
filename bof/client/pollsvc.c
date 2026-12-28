/*
 * pollsvc.c - the client of poll.svc. See bof/include/poll_svc.h, and
 * bof/service/poll/daemon for the commands.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "client_int.h"
#include "poll_svc.h"
#include "svcjson.h"
#include "svcmsg.h"

#define POLLSVC_TIMEOUT_MS  (3000)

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
    return strcmp(last_error, code) == 0;
}

static int
unavailable(void)
{
    strlcpy(last_error, POLLSVC_ERR_UNAVAILABLE, sizeof(last_error));
    return -1;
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

// From the service: a string of JSON into mbbsd's encoding.
static void
from_service(const char *value, char *out, size_t sz)
{
    char *s = svcjson_str(value, NULL);

    out[0] = '\0';
    if (s)
        SERVICE_TO_MB(s, out, sz);
    free(s);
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
    if (STORAGE_IS_BIG5) {
        service_to_big5_n(s, n, out, n + 1);
    } else {
        memcpy(out, s, n);
        out[n] = '\0';
    }
    return out;
}

// --------------------------------------------------------------------------
// IPC

// Does a command; reply (NULL: not wanted) is to free if it returns 0.
static int
call(const char *command, svcmsg_t *req, svcmsg_t *reply)
{
    int r = svcmsg_ask(poll_socket, command, req, reply, last_error,
                       sizeof(last_error), POLLSVC_TIMEOUT_MS);
    return r < 0 && !last_error[0] ? unavailable() : r;
}

// Does a command whose reply is the number key.
static int
call_int(const char *command, svcmsg_t *req, const char *key, int64_t *out)
{
    svcmsg_t reply;

    if (call(command, req, &reply) < 0)
        return -1;
    *out = svcmsg_get_int(&reply, key, 0);
    svcmsg_free(&reply);
    return 0;
}

static void
add_person(svcmsg_t *m, const char *key, uint64_t person)
{
    char s[32];

    snprintf(s, sizeof(s), "%llu", (unsigned long long)person);
    svcmsg_add_str(m, key, s);
}

// A line in mbbsd's encoding.
static void
add_line(svcmsg_t *m, const char *key, const char *s)
{
    char line[POLLSVC_TITLE_SIZE * 3];

    to_service(s, line, sizeof(line));
    svcmsg_add_str(m, key, line);
}

// Text of the files.
static void
add_text(svcmsg_t *m, const char *key, const char *text, size_t len)
{
    size_t n = 0;
    char *u = text_to_service(text ? text : "", text ? len : 0, &n);

    if (!u) {
        m->failed = 1;
        return;
    }
    svcmsg_add(m, key, u, n);
    free(u);
}

// The start of a request on a poll.
static svcmsg_t
on_poll(int64_t id)
{
    svcmsg_t m = { 0 };

    svcmsg_add_int(&m, "poll_id", id);
    return m;
}

// --------------------------------------------------------------------------
// Parsing

static void
parse_brief(const char *js, pollsvc_brief_t *b)
{
    memset(b, 0, sizeof(*b));
    b->id = svcjson_int(svcjson_get(js, "id"));
    b->close_at = svcjson_int(svcjson_get(js, "close_at"));
    b->max_choices = svcjson_int(svcjson_get(js, "max_choices"));
    b->voted = svcjson_int(svcjson_get(js, "voted"));
    b->skipped = svcjson_int(svcjson_get(js, "skipped"));
    b->is_private = svcjson_int(svcjson_get(js, "private"));
    b->post_id = svcjson_int(svcjson_get(js, "post_id"));
    from_service(svcjson_get(js, "title"), b->title, sizeof(b->title));
}

// array, of n items, moved to have room for one more, which is zeroed; NULL
// if out of memory.
static void *
one_more(void *array, int n, size_t sz)
{
    char *p = realloc(array, sz * (n + 1));

    if (p)
        memset(p + sz * n, 0, sz);
    return p;
}

static int
parse_lists(const char *js, pollsvc_poll_t *out)
{
    const char *it, *ch;

    for (it = svcjson_first(svcjson_get(js, "options")); it;
         it = svcjson_next(it)) {
        pollsvc_option_t *o = one_more(out->options, out->noptions,
                                       sizeof(*o));
        if (!o)
            return -1;
        out->options = o;
        o += out->noptions++;
        o->id = svcjson_int(svcjson_get(it, "id"));
        o->votes = svcjson_int(svcjson_get(it, "votes"));
        from_service(svcjson_get(it, "text"), o->text, sizeof(o->text));
    }
    for (it = svcjson_first(svcjson_get(js, "voter_list")); it;
         it = svcjson_next(it)) {
        pollsvc_voter_t *v = one_more(out->logged, out->nlogged, sizeof(*v));
        if (!v)
            return -1;
        out->logged = v;
        v += out->nlogged++;
        v->person = svcjson_uint(svcjson_get(it, "person_id"));
        v->time = svcjson_int(svcjson_get(it, "time"));
        from_service(svcjson_get(it, "ip"), v->ip, sizeof(v->ip));
        for (ch = svcjson_first(svcjson_get(it, "choices")); ch;
             ch = svcjson_next(ch)) {
            int64_t *c = one_more(v->choices, v->nchoices, sizeof(*c));
            if (!c)
                return -1;
            v->choices = c;
            c[v->nchoices++] = svcjson_int(ch);
        }
    }
    for (it = svcjson_first(svcjson_get(js, "comments")); it;
         it = svcjson_next(it)) {
        pollsvc_comment_t *c = one_more(out->comments, out->ncomments,
                                        sizeof(*c));
        size_t len = 0;
        char *u;
        if (!c)
            return -1;
        out->comments = c;
        c += out->ncomments++;
        if (!(u = svcjson_str(svcjson_get(it, "text"), &len)))
            return -1;
        c->person = svcjson_uint(svcjson_get(it, "person_id"));
        c->text = text_from_service(u, len);
        free(u);
        if (!c->text)
            return -1;
    }
    return 0;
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

// Does a command that gives a poll.
static int
call_poll(const char *command, svcmsg_t *req, pollsvc_poll_t *out)
{
    svcmsg_t reply;
    const char *js, *body;
    char *status;
    size_t len = 0;

    memset(out, 0, sizeof(*out));
    if (call(command, req, &reply) < 0)
        return -1;
    js = svcmsg_get(&reply, "json", NULL);
    body = svcmsg_get(&reply, "body", &len);
    if (!svcjson_get(js, "id")) {
        svcmsg_free(&reply);
        return unavailable();
    }
    parse_brief(js, &out->b);
    out->community_id = svcjson_int(svcjson_get(js, "community_id"));
    from_service(svcjson_get(js, "community_name"), out->board,
                 sizeof(out->board));
    out->creator = svcjson_uint(svcjson_get(js, "creator_id"));
    status = svcjson_str(svcjson_get(js, "status"), NULL);
    out->closed_status = !status || strcmp(status, "open") != 0;
    free(status);
    out->removed = svcjson_int(svcjson_get(js, "removed"));
    out->published = svcjson_int(svcjson_get(js, "published"));
    out->closed = svcjson_int(svcjson_get(js, "closed"));
    out->registered_before = svcjson_int(svcjson_get(js, "registered_before"));
    out->min_login_days = svcjson_int(svcjson_get(js, "min_login_days"));
    out->max_badpost = svcjson_int(svcjson_get(js, "max_badpost"));
    from_service(svcjson_get(js, "kind"), out->kind, sizeof(out->kind));
    from_service(svcjson_get(js, "petition_type"), out->petition_type,
                 sizeof(out->petition_type));
    out->log_voter = svcjson_int(svcjson_get(js, "log_voter"));
    out->log_ip = svcjson_int(svcjson_get(js, "log_ip"));
    out->log_time = svcjson_int(svcjson_get(js, "log_time"));
    out->log_choice = svcjson_int(svcjson_get(js, "log_choice"));
    out->voters = svcjson_int(svcjson_get(js, "voters"));
    out->body = text_from_service(body ? body : "", len);
    if (parse_lists(js, out) < 0 || !out->body) {
        svcmsg_free(&reply);
        pollsvc_poll_free(out);
        return unavailable();
    }
    svcmsg_free(&reply);
    return 0;
}

// --------------------------------------------------------------------------
// Calls

int
pollsvc_create(int32_t community, uint64_t creator, const pollsvc_new_t *p,
               int64_t *id)
{
    svcmsg_t m = { 0 };
    int64_t made;

    svcmsg_add_int(&m, "community_id", community);
    add_person(&m, "creator_id", creator);
    add_line(&m, "community_name", p->board);
    if (p->post_id > 0)
        svcmsg_add_int(&m, "post_id", p->post_id);
    if (p->kind)
        svcmsg_add_str(&m, "kind", p->kind);
    if (p->petition_type)
        svcmsg_add_str(&m, "petition_type", p->petition_type);
    if (p->has_max_badpost)
        svcmsg_add_int(&m, "max_badpost", p->max_badpost);
    add_line(&m, "title", p->title);
    svcmsg_add_int(&m, "close_at", p->close_at);
    svcmsg_add_int(&m, "max_choices", p->max_choices);
    svcmsg_add_int(&m, "private", !!p->is_private);
    svcmsg_add_int(&m, "registered_before", p->registered_before);
    svcmsg_add_int(&m, "min_login_days", p->min_login_days);
    svcmsg_add_int(&m, "log_voter", !!p->log_voter);
    svcmsg_add_int(&m, "log_ip", !!p->log_ip);
    svcmsg_add_int(&m, "log_time", !!p->log_time);
    svcmsg_add_int(&m, "log_choice", !!p->log_choice);
    for (int i = 0; i < p->noptions; i++)
        add_line(&m, "option", p->options[i]);
    add_text(&m, "body", p->body, p->body_len);
    if (call_int("CREATE_POLL", &m, "poll_id", &made) < 0)
        return -1;
    if (id)
        *id = made;
    return 0;
}

int
pollsvc_remove_community(int32_t community)
{
    svcmsg_t m = { 0 };
    int64_t n;

    svcmsg_add_int(&m, "community_id", community);
    return call_int("REMOVE_COMMUNITY_POLLS", &m, "removed", &n) < 0 ? -1 : (int)n;
}

int
pollsvc_set_post(int64_t id, int32_t post_id)
{
    svcmsg_t m = on_poll(id);

    svcmsg_add_int(&m, "post_id", post_id);
    return call("SET_POLL_POST", &m, NULL);
}

int
pollsvc_list(int32_t community, uint64_t person, pollsvc_brief_t *out, int max)
{
    svcmsg_t m = { 0 }, reply;
    const char *it;
    int n = 0;

    svcmsg_add_int(&m, "community_id", community);
    add_person(&m, "person_id", person);
    if (call("GET_POLLS", &m, &reply) < 0)
        return -1;
    for (it = svcjson_first(svcmsg_get(&reply, "json", NULL)); it && n < max;
         it = svcjson_next(it))
        parse_brief(it, &out[n++]);
    svcmsg_free(&reply);
    return n;
}

int
pollsvc_has_unvoted(int32_t community, uint64_t person)
{
    svcmsg_t m = { 0 };
    int64_t v;

    svcmsg_add_int(&m, "community_id", community);
    add_person(&m, "person_id", person);
    return call_int("HAS_UNVOTED", &m, "unvoted", &v) < 0 ? -1 : v != 0;
}

int
pollsvc_get(int64_t id, uint64_t person, pollsvc_poll_t *out)
{
    svcmsg_t m = on_poll(id);

    add_person(&m, "person_id", person);
    return call_poll("GET_POLL", &m, out);
}

int
pollsvc_get_by_post(int32_t post_id, uint64_t person, pollsvc_poll_t *out)
{
    svcmsg_t m = { 0 };

    svcmsg_add_int(&m, "post_id", post_id);
    add_person(&m, "person_id", person);
    return call_poll("GET_POLL_BY_POST", &m, out);
}

int
pollsvc_results(int64_t id, pollsvc_poll_t *out)
{
    svcmsg_t m = on_poll(id);

    return call_poll("GET_POLL_RESULTS", &m, out);
}

int
pollsvc_vote(int64_t id, uint64_t person, const int64_t *choices, int n,
             const char *ip, const char *comment)
{
    svcmsg_t m = on_poll(id);

    add_person(&m, "person_id", person);
    for (int i = 0; i < n; i++)
        svcmsg_add_int(&m, "choice", choices[i]);
    if (ip && *ip)
        add_line(&m, "ip", ip);
    if (comment && *comment)
        add_text(&m, "comment", comment, strlen(comment));
    return call("CREATE_POLL_VOTE", &m, NULL);
}

int
pollsvc_skip(int64_t id, uint64_t person)
{
    svcmsg_t m = on_poll(id);

    add_person(&m, "person_id", person);
    return call("SKIP_POLL", &m, NULL);
}

int
pollsvc_close(int64_t id)
{
    svcmsg_t m = on_poll(id);

    return call("CLOSE_POLL", &m, NULL);
}

int
pollsvc_remove(int64_t id)
{
    svcmsg_t m = on_poll(id);

    return call("REMOVE_POLL", &m, NULL);
}

int
pollsvc_due_reports(int64_t *ids, int max)
{
    svcmsg_t m = { 0 }, reply;
    const char *key, *v;
    size_t pos = 0;
    int n = 0;

    if (call("LIST_DUE_REPORTS", &m, &reply) < 0)
        return -1;
    while (n < max && (v = svcmsg_next(&reply, &pos, &key, NULL)))
        if (strcmp(key, "poll_id") == 0)
            ids[n++] = atoll(v);
    svcmsg_free(&reply);
    return n;
}

int
pollsvc_ack_report(int64_t id, int32_t post_id)
{
    svcmsg_t m = on_poll(id);

    svcmsg_add_int(&m, "post_id", post_id);
    return call("ACK_POLL_REPORT", &m, NULL);
}
