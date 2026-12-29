/*
 * stashsvc.c - the client of stash.svc. See bof/service/stash/daemon for the
 * commands.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "client_int.h"
#include "stash_svc.h"
#include "svcmsg.h"

#define STASHSVC_TIMEOUT_MS  (3000)

static char last_error[128];
static const char *stash_socket = GET_SVC_SOCKET(stash);

void
stashsvc_set_socket(const char *path)
{
    stash_socket = path ? path : GET_SVC_SOCKET(stash);
}

static void
set_error(const char *error)
{
    strlcpy(last_error, error, sizeof(last_error));
}

// Does a command; reply (NULL: not wanted) is to free if it returns 0.
static int
call(const char *command, svcmsg_t *req, svcmsg_t *reply)
{
    int r = svcmsg_ask(stash_socket, command, req, reply, last_error,
                       sizeof(last_error), STASHSVC_TIMEOUT_MS);
    if (r < 0 && !last_error[0])
        set_error("bbs_stash_unavailable");
    return r;
}

static svcmsg_t
entry(const char *root, const char *name)
{
    svcmsg_t m = { 0 };
    svcmsg_add_str(&m, "root", root);
    svcmsg_add_str(&m, "name", name);
    return m;
}

int
stashsvc_get(const char *root, const char *name,
             uint8_t **out_val, size_t *out_len,
             int64_t *out_updated, int64_t *out_expires)
{
    svcmsg_t m, r;
    const char *v;
    size_t len = 0;
    int found;

    if (!root || !name || !out_val) {
        set_error("invalid argument");
        return -1;
    }
    m = entry(root, name);
    if (call("GET", &m, &r) < 0)
        return -1;
    *out_val = NULL;
    found = svcmsg_get_int(&r, "found", 0) != 0;
    if (found) {
        v = svcmsg_get(&r, "value", &len);
        if (!v || !(*out_val = malloc(len + 1))) {
            svcmsg_free(&r);
            set_error(v ? "out of memory" : "bad reply");
            return -1;
        }
        memcpy(*out_val, v, len + 1);
    }
    if (out_len)
        *out_len = len;
    if (out_updated)
        *out_updated = svcmsg_get_int(&r, "updated", 0);
    if (out_expires)
        *out_expires = svcmsg_get_int(&r, "expires", 0);
    svcmsg_free(&r);
    return found;
}

int
stashsvc_put(const char *root, const char *name,
             const void *val, size_t len, int64_t ttl_sec)
{
    if (!root || !name || (!val && len > 0)) {
        set_error("invalid argument");
        return -1;
    }
    svcmsg_t m = entry(root, name);
    svcmsg_add(&m, "value", val, len);
    if (ttl_sec > 0)
        svcmsg_add_int(&m, "ttl_sec", ttl_sec);
    return call("PUT", &m, NULL);
}

int
stashsvc_delete(const char *root, const char *name)
{
    svcmsg_t m, r;
    int deleted;

    if (!root || !name) {
        set_error("invalid argument");
        return -1;
    }
    m = entry(root, name);
    if (call("DELETE", &m, &r) < 0)
        return -1;
    deleted = svcmsg_get_int(&r, "deleted", 0) != 0;
    svcmsg_free(&r);
    return deleted;
}
