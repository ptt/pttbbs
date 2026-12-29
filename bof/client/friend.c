/*
 * friend.c - the client of friend.svc: friends online and members of hidden
 * boards. See bof/service/friend/daemon/rpc.go for the commands.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "client_int.h"
#include "svcmsg.h"

static int call(const char *command, svcmsg_t *req, svcmsg_t *reply) {
    char error[32];
    return svcmsg_ask(GET_SVC_SOCKET(friend), command, req, reply, error,
                      sizeof(error), SVC_READ_TIMEOUT_MS);
}

/* For state-changing, idempotent requests: with no local fallback, a request
 * dropped by friend.svc ("overloaded") must not be silently lost. */
static int call_retry(const char *command, const char *userid, uint32_t person,
                      pid_t pid, int sid) {
    int ret = -1;
    for (int tries = 0; tries < 3 && ret != 0; tries++) {
        if (tries)
            usleep(20000);
        svcmsg_t m = { 0 };
        svcmsg_add_str(&m, "userid", userid);
        if (person)
            svcmsg_add_int(&m, "uid", person);
        svcmsg_add_int(&m, "pid", pid);
        svcmsg_add_int(&m, "sid", sid);
        ret = call(command, &m, NULL);
    }
    return ret;
}

int friend_svc_login(const char *userid, pid_t pid, int sid) {
    svcmsg_t m = { 0 };
    if (!userid || !*userid) {
        return -1;
    }
    svcmsg_add_str(&m, "userid", userid);
    svcmsg_add_int(&m, "pid", pid);
    svcmsg_add_int(&m, "sid", sid);
    return call("LOGIN", &m, NULL);
}

int friend_svc_logout(const char *userid, pid_t pid) {
    if (!userid || !*userid) {
        return -1;
    }
    return call_retry("LOGOUT", userid, 0, pid, 0);
}

int friend_svc_reload(const char *userid) {
    svcmsg_t m = { 0 };
    if (!userid || !*userid) {
        return -1;
    }
    svcmsg_add_str(&m, "userid", userid);
    return call("RELOAD", &m, NULL);
}

int friend_svc_sync(const char *userid, uint32_t person, pid_t pid, int sid) {
    if (!userid || !*userid || !person || pid <= 0 || sid < 0) {
        return -1;
    }
    return call_retry("FRIEND_SYNC", userid, person, pid, sid);
}

static uint32_t hbfl_cached_uid = 0;
static int     hbfl_cached_gen = -1;
static time4_t hbfl_cached_time = 0;
static time4_t hbfl_fail_time = 0;
static int     hbfl_cached_count = 0;
static int     hbfl_cached_cap = 0;
static int    *hbfl_cached_bids = NULL;

int friend_svc_hbfl_reload(int bid, const char *brdname) {
    hbfl_cached_gen = -1;
    hbfl_fail_time = 0;
    bump_hbfl_generation();

    /* A dropped reload (e.g. "overloaded") would leave friend.svc serving a
     * stale list with no later mtime poll; reload is idempotent. */
    int ret = -1;
    for (int tries = 0; tries < 3 && ret != 0; tries++) {
        if (tries)
            usleep(20000);
        svcmsg_t m = { 0 };
        svcmsg_add_int(&m, "bid", bid);
        svcmsg_add_str(&m, "brdname", brdname);
        ret = call("HBFL_RELOAD", &m, NULL);
    }
    return ret;
}

static int friend_svc_hbfl_query_user(uint32_t person) {
    svcmsg_t m = { 0 }, reply;
    const char *key, *v;
    size_t pos = 0;

    svcmsg_add_int(&m, "uid", person);
    if (call("HBFL_USER", &m, &reply) < 0) {
        return -1;
    }

    /* The cache is rewritten below; invalidate first so a failure can't
     * leave another uid's cache entry "valid" but emptied. */
    hbfl_cached_uid = 0;
    hbfl_cached_gen = -1;
    hbfl_cached_count = 0;
    while ((v = svcmsg_next(&reply, &pos, &key, NULL))) {
        int bid = strcmp(key, "bid") == 0 ? atoi(v) : 0;
        /* In order, for the search. */
        if (bid < 1 || bid > MAX_BOARD ||
            (hbfl_cached_count > 0 && bid <= hbfl_cached_bids[hbfl_cached_count - 1])) {
            continue;
        }
        if (hbfl_cached_count >= hbfl_cached_cap) {
            int new_cap = hbfl_cached_cap ? hbfl_cached_cap * 2 : 16;
            int *new_buf = (int *)realloc(hbfl_cached_bids, (size_t)new_cap * sizeof(int));
            if (!new_buf) {
                svcmsg_free(&reply);
                return -1;
            }
            hbfl_cached_bids = new_buf;
            hbfl_cached_cap = new_cap;
        }
        hbfl_cached_bids[hbfl_cached_count++] = bid;
    }
    svcmsg_free(&reply);
    return 0;
}

int friend_svc_is_hidden_board_friend(int bid, uint32_t uid) {
    if (bid <= 0 || bid > MAX_BOARD || !uid) {
        return 0;
    }
    int shm_gen = get_hbfl_generation();
    time4_t cur_time = time4(NULL);

    if (hbfl_cached_uid != uid ||
        hbfl_cached_gen < 0 ||
        hbfl_cached_gen != shm_gen ||
        time4_diff(cur_time, hbfl_cached_time) >= HBFLexpire) {
        if (time4_is_valid(hbfl_fail_time) && time4_diff(cur_time, hbfl_fail_time) < 5) {
            return -1;
        }
        if (friend_svc_hbfl_query_user(uid) < 0) {
            hbfl_fail_time = cur_time;
            return -1;
        }
        hbfl_fail_time = 0;
        hbfl_cached_uid = uid;
        hbfl_cached_gen = shm_gen; /* generation observed before the query */
        hbfl_cached_time = cur_time;
    }

    if (hbfl_cached_count <= 0 || !hbfl_cached_bids) {
        return 0;
    }
    int lo = 0, hi = hbfl_cached_count - 1;
    while (lo <= hi) {
        int mid = lo + ((hi - lo) >> 1);
        int v = hbfl_cached_bids[mid];
        if (v == bid) {
            return 1;
        }
        if (v < bid) {
            lo = mid + 1;
        } else {
            hi = mid - 1;
        }
    }
    return 0;
}
