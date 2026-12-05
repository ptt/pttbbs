/*
 * test_readmarks.c - tests of the read marks (readmarks.c).
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "bof_test.h"
#include <signal.h>
#include <sys/socket.h>
#include <sys/un.h>
#include <sys/wait.h>

// The static functions are tested too.
#include "../readmarks.c"

int bof_test_failures;

#define rm_add_range(b, lo, hi) rm_add_range_seen(b, lo, hi, 0)

// Now: readmark.svc drops marks that are a year old.
static rm_time_t test_now;
#define NOW test_now

// The posts of the board for rm_join(), newest first.
static rm_time_t fake_posts[64];
static int fake_nposts;

static int
fake_list(uint32_t bid, rm_time_t lo, rm_time_t *out, int max,
          rm_time_t *verified)
{
    int n = 0;
    (void)bid;
    for (int i = 0; i < fake_nposts && n < max; i++)
        if (fake_posts[i] >= lo)
            out[n++] = fake_posts[i];
    *verified = 0;
    return n;
}

static void
fname_of(char *buf, size_t sz, rm_time_t t)
{
    snprintf(buf, sz, "M.%u.A.123", t);
}

static void
start(const char *userid)
{
    bof_bbs_read_marks_release();
    rm_loaded = 0;
    rm_curr = 0;
    rm_list_posts = fake_list;
    fake_nposts = 0;
    bof_bbs_read_marks_set_person(userid, 1, NOW, NOW - 1000 * DAY_SECONDS);
}

static void
read_post(int bid, rm_time_t t, rm_time_t modified)
{
    char fn[32];
    fname_of(fn, sizeof(fn), t);
    EXPECT_INT(bof_mark_post_as_read(bid, fn, modified), 0);
}

static void
test_unread_basics(void)
{
    start("tester");
    EXPECT_INT(bof_bbs_read_marks_enter(5), 0);
    EXPECT_INT(bof_bbs_post_unread_time(5, NOW - 100, 0), 1);
    // A year before login: read.
    EXPECT_INT(bof_bbs_post_unread_time(5, NOW - RM_YEAR, 0), 0);

    read_post(5, NOW - 100, NOW - 100);
    EXPECT_INT(bof_bbs_post_unread_time(5, NOW - 100, NOW - 100), 0);
    EXPECT_INT(bof_bbs_post_unread_time(5, NOW - 100, NOW - 50), 2);
    EXPECT_INT(bof_bbs_post_unread_time(5, NOW - 100, 0), 0);
    EXPECT_INT(bof_bbs_post_unread_time(5, NOW - 99, 0), 1);
    EXPECT_INT(bof_bbs_post_unread_time(5, NOW - 101, 0), 1);
    // Read again after it changed.
    read_post(5, NOW - 100, NOW - 50);
    EXPECT_INT(bof_bbs_post_unread_time(5, NOW - 100, NOW - 50), 0);

    // Only the board entered.
    {
        char fn[32];
        fname_of(fn, sizeof(fn), NOW - 1000);
        EXPECT_INT(bof_mark_post_as_read(6, fn, 0), -1);
    }
    // Other boards are not affected.
    EXPECT_INT(bof_bbs_post_unread_time(6, NOW - 100, 0), 1);
}

static void
test_join_by_posts(void)
{
    rm_board_t *b;
    rm_time_t t[] = { NOW - 10, NOW - 20, NOW - 30, NOW - 40, NOW - 50 };

    start("tester");
    memcpy(fake_posts, t, sizeof(t));
    fake_nposts = 5;
    bof_bbs_read_marks_enter(7);
    // Read 50, 40, 30 and 10, skipping 20.
    read_post(7, NOW - 50, 0);
    read_post(7, NOW - 40, 0);
    read_post(7, NOW - 30, 0);
    read_post(7, NOW - 10, 0);
    bof_bbs_read_marks_update();
    b = rm_find_in(&rm_marks, 7, NULL);
    EXPECT(b != NULL);
    if (!b)
        return;
    EXPECT_INT(b->nrange, 2);
    EXPECT_INT(b->ranges[0].lo, NOW - 10);
    EXPECT_INT(b->ranges[1].lo, NOW - 50);
    EXPECT_INT(b->ranges[1].hi, NOW - 30);
    EXPECT_INT(bof_bbs_post_unread_time(7, NOW - 20, 0), 1);
    EXPECT_INT(bof_bbs_post_unread_time(7, NOW - 35, 0), 0);

    read_post(7, NOW - 20, 0);
    bof_bbs_read_marks_update();
    EXPECT_INT(b->nrange, 1);
    EXPECT_INT(b->ranges[0].lo, NOW - 50);
    EXPECT_INT(b->ranges[0].hi, NOW - 10);
}

static void
test_join_into_w(void)
{
    rm_board_t *b;
    rm_time_t t[] = { NOW - 10, NOW - 20, NOW - 30 };

    start("tester");
    memcpy(fake_posts, t, sizeof(t));
    fake_nposts = 3;
    bof_bbs_read_marks_enter(8);
    bof_bbs_mark_community_read_until(8, NOW - 30);
    read_post(8, NOW - 20, 0);
    bof_bbs_read_marks_update();
    b = rm_find_in(&rm_marks, 8, NULL);
    EXPECT(b && b->nrange == 0 && b->w == NOW - 20);
}

static void
test_normalize(void)
{
    rm_board_t b = { 0 };

    b.bid = 1;
    b.w = 100;
    rm_add_range(&b, 300, 400);
    rm_add_range(&b, 101, 150);   // touches w
    rm_add_range(&b, 350, 500);   // overlaps
    rm_add_range(&b, 501, 600);   // touches
    rm_add_range(&b, 50, 60);     // under w
    rm_add_recent(&b, 320, 1);
    rm_add_recent(&b, 320, 5);
    rm_add_recent(&b, 200, 1);    // not read: dropped
    rm_normalize(&b, 0, RM_MAX_RANGES);
    EXPECT_INT(b.w, 150);
    EXPECT_INT(b.nrange, 1);
    EXPECT_INT(b.ranges[0].lo, 300);
    EXPECT_INT(b.ranges[0].hi, 600);
    EXPECT_INT(b.nrecent, 1);
    EXPECT_INT(b.recent[0].modified, 5);

    // Over the limit: the closest join.
    rm_add_range(&b, 1000, 1000);
    rm_add_range(&b, 1003, 1003);
    rm_add_range(&b, 2000, 2000);
    rm_normalize(&b, 0, 3);
    EXPECT_INT(b.nrange, 3);
    EXPECT_INT(b.ranges[1].lo, 1000);
    EXPECT_INT(b.ranges[1].hi, 1003);
    rm_normalize(&b, 0, 1);
    EXPECT_INT(b.nrange, 1);
    EXPECT_INT(b.ranges[0].hi, 2000);
    rm_board_clear(&b);
}

static void
test_merge(void)
{
    rm_board_t a = { 0 }, c = { 0 };

    a.bid = c.bid = 1;
    a.w = 100;
    rm_add_range(&a, 200, 210);
    c.w = 120;
    rm_add_range(&c, 300, 300);
    rm_board_merge(&a, &c);
    EXPECT_INT(a.w, 120);
    EXPECT_INT(a.nrange, 2);

    // The newer reset wins whole.
    c.reset = 5;
    c.w = 1;
    c.nrange = 0;
    rm_board_merge(&a, &c);
    EXPECT_INT(a.reset, 5);
    EXPECT_INT(a.w, 1);
    EXPECT_INT(a.nrange, 0);
    // An older one is dropped.
    c.reset = 4;
    c.w = 900;
    rm_board_merge(&a, &c);
    EXPECT_INT(a.w, 1);
    rm_board_clear(&a);
    rm_board_clear(&c);
}

static void
test_encode_decode(void)
{
    rm_board_t b = { 0 };
    rm_buf_t o = { 0 };
    rm_set_t s = { 0 };
    const rm_board_t *got;

    b.bid = 42;
    b.reset = 7;
    b.w = 100;
    b.wseen = 90;
    rm_add_range_seen(&b, 300, 400, 410);
    rm_add_recent(&b, 350, 360);
    EXPECT_INT(rm_put_board(&o, &b), 0);
    EXPECT_INT(o.len, RM_HDR_SIZE + RM_RANGE_SIZE + RM_SEEN_SIZE);
    EXPECT_INT(rm_decode_into(&s, o.p, o.len), 0);
    got = rm_find_in(&s, 42, NULL);
    EXPECT(got && got->reset == 7 && got->w == 100 && got->nrange == 1 &&
           got->wseen == 90 && got->ranges[0].hi == 400 &&
           got->ranges[0].seen == 410 && got->nrecent == 1 &&
           got->recent[0].modified == 360);
    EXPECT_INT(rm_decode_into(&s, o.p, o.len - 1), -1);
    rm_set_free(&s);
    rm_board_clear(&b);
    free(o.p);
}

static void
test_search(void)
{
    int32_t r = 0;

    start("tester");
    EXPECT_INT(bof_bbs_search_read(9, NOW, 1, &r), -1);
    bof_bbs_read_marks_enter(9);
    read_post(9, NOW - 100, 0);
    read_post(9, NOW - 50, 0);
    EXPECT_INT(bof_bbs_search_read(9, NOW - 75, 1, &r), 1);
    EXPECT_INT(r, NOW - 50);
    EXPECT_INT(bof_bbs_search_read(9, NOW - 75, 0, &r), 1);
    EXPECT_INT(r, NOW - 100);
    EXPECT_INT(bof_bbs_search_read(9, NOW - 10, 1, &r), 0);
    EXPECT_INT(bof_bbs_search_read(9, NOW - 200, 0, &r), 0);
}

// Posts read before the newest RM_MAX_RECENT: changed if modified after
// their range was first read.
static void
test_seen(void)
{
    rm_time_t later = (rm_time_t)time4(NULL) + 100;

    start("tester");
    bof_bbs_read_marks_enter(7);
    read_post(7, NOW - 500, NOW - 500);
    for (int i = 0; i < RM_MAX_RECENT + 5; i++)
        read_post(7, NOW - 400 + i, 0);
    EXPECT_INT(bof_bbs_post_unread_time(7, NOW - 500, NOW - 500), 0);
    EXPECT_INT(bof_bbs_post_unread_time(7, NOW - 500, later), 2);
    // Marked read: seen then.
    bof_bbs_mark_community_read_until(7, NOW - 1000);
    read_post(7, NOW - 1100, 0);
    EXPECT_INT(bof_bbs_post_unread_time(7, NOW - 1200, NOW - 1200), 0);
    EXPECT_INT(bof_bbs_post_unread_time(7, NOW - 1200, later), 2);
}

static rm_time_t fake_last[8];

static rm_time_t
fake_last_post(int bid)
{
    return bid >= 1 && bid <= 8 ? fake_last[bid - 1] : 0;
}

// The board list of boards not entered: the bits of UNREAD_BOARDS.
static void
test_unread_bits(void)
{
    start("tester");
    bof_bbs_read_marks_initialize();
    rm_lazy = 1;
    rm_last_post = fake_last_post;
    rm_bits = calloc(1, 1);
    rm_nbits = 3;
    rm_bits[0] = 0x2;  // board 2 unread
    rm_t0 = NOW - 10;
    fake_last[0] = NOW - 100;
    fake_last[1] = NOW - 100;
    fake_last[2] = NOW - 5;   // made after t0
    EXPECT_INT(bof_bbs_post_unread_time(1, NOW - 100, 0), 0);
    EXPECT_INT(bof_bbs_post_unread_time(2, NOW - 100, 0), 1);
    EXPECT_INT(bof_bbs_post_unread_time(3, NOW - 5, 0), 1);
    EXPECT(!rm_find_in(&rm_marks, 1, NULL) && !rm_find_in(&rm_marks, 2, NULL));
    rm_last_post = rm_last_post_shm;
    bof_bbs_read_marks_release();
}

static void
test_file_roundtrip(void)
{
    char dir[] = "/tmp/test_readmarks.XXXXXX";

    if (!mkdtemp(dir) || chdir(dir) != 0) {
        EXPECT(!"mkdtemp");
        return;
    }
    mkdir("home", 0755);
    mkdir("home/t", 0755);
    mkdir("home/t/tester", 0755);

    // Two sessions, saved one after the other: both are kept.
    start("tester");
    bof_bbs_read_marks_enter(3);
    read_post(3, NOW - 100, 0);
    bof_bbs_read_marks_finalize();

    start("tester");
    bof_bbs_read_marks_enter(4);
    read_post(4, NOW - 200, 0);
    // Loaded the first session's.
    EXPECT_INT(bof_bbs_post_unread_time(3, NOW - 100, 0), 0);
    bof_bbs_read_marks_finalize();

    start("tester");
    EXPECT_INT(bof_bbs_post_unread_time(3, NOW - 100, 0), 0);
    EXPECT_INT(bof_bbs_post_unread_time(4, NOW - 200, 0), 0);
    EXPECT_INT(bof_bbs_post_unread_time(4, NOW - 201, 0), 1);
    bof_bbs_read_marks_finalize();

    // Another account of the same name does not get them.
    start("tester");
    bof_bbs_read_marks_set_person("tester", 1, NOW, NOW - DAY_SECONDS);
    EXPECT_INT(bof_bbs_post_unread_time(3, NOW - 100, 0), 1);
    bof_bbs_read_marks_finalize();

    // Guests keep nothing.
    start("tester");
    bof_bbs_read_marks_set_person("tester", 0, NOW, NOW - DAY_SECONDS);
    bof_bbs_read_marks_enter(3);
    read_post(3, NOW - 100, 0);
    EXPECT_INT(bof_bbs_post_unread_time(3, NOW - 100, 0), 1);
    bof_bbs_read_marks_finalize();
}

// readmark.svc not there: everything read, what is read still kept.
static void
test_svc_down(void)
{
    int32_t r = 0;

    rm_svc = 1;
    rm_sock = "/nonexistent/readmark.svc.sock";
    rm_down = 0;
    start("tester");
    EXPECT_INT(bof_bbs_read_marks_unavailable(), 0);
    EXPECT_INT(bof_bbs_read_marks_enter(5), 0);
    EXPECT_INT(bof_bbs_read_marks_unavailable(), 1);
    EXPECT_INT(bof_bbs_post_unread_time(5, NOW - 100, 0), 0);
    EXPECT_INT(bof_bbs_post_unread_time(7, NOW - 100, NOW - 50), 0);
    EXPECT_INT(bof_bbs_search_read(5, NOW - 100, 1, &r), 1);
    EXPECT_INT(r, NOW - 99);
    EXPECT_INT(bof_bbs_search_read(5, NOW - 100, 0, &r), 1);
    EXPECT_INT(r, NOW - 101);
    read_post(5, NOW - 100, 0);
    EXPECT_INT(rm_find_in(&rm_marks, 5, NULL)->dirty, 1);
    // Saving fails quietly.
    bof_bbs_read_marks_finalize();
    rm_down = 0;
    rm_svc = 0;
    rm_sock = GET_SVC_SOCKET(readmark);
}

static int slow_told;
static void
count_slow(void)
{
    slow_told++;
}

// A readmark.svc at path that answers ERR to every call after delay_ms
// (a child process); 0 if it could not start.
static pid_t
slow_svc(const char *path, int delay_ms)
{
    struct sockaddr_un sa = { .sun_family = AF_UNIX };
    int ls = socket(AF_UNIX, SOCK_STREAM, 0);
    pid_t pid;

    snprintf(sa.sun_path, sizeof(sa.sun_path), "%s", path);
    unlink(path);
    if (bind(ls, (struct sockaddr *)&sa, sizeof(sa)) || listen(ls, 16))
        return 0;
    if ((pid = fork()) == 0) {
        signal(SIGPIPE, SIG_IGN);
        for (;;) {
            int c = accept(ls, NULL, NULL);
            char buf[256];
            if (c < 0)
                _exit(0);
            usleep(delay_ms * 1000);
            (void)!read(c, buf, sizeof(buf));
            (void)!write(c, "ERR slow\n", 9);
            close(c);
        }
    }
    close(ls);
    return pid;
}

// readmark.svc slow: asked again for longer, the person told to wait;
// down only if that gets no answer either.
static void
test_svc_slow(void)
{
    char path[64];
    pid_t pid;

    snprintf(path, sizeof(path), "/tmp/rm_test.%d.sock", (int)getpid());
    rm_svc = 1;
    rm_sock = path;
    rm_svc_timeout = 50;
    bof_bbs_read_marks_on_slow(count_slow);

    // Answers in 100ms: after the notice, in the longer wait.
    EXPECT_INT((pid = slow_svc(path, 100)) > 0, 1);
    rm_svc_slow_timeout = 1000;
    rm_down = slow_told = 0;
    start("tester");
    bof_bbs_read_marks_initialize();
    EXPECT_INT(slow_told, 1);
    EXPECT_INT(bof_bbs_read_marks_unavailable(), 0);
    kill(pid, SIGKILL);
    waitpid(pid, NULL, 0);

    // Answers in 300ms: too late even then.
    EXPECT_INT((pid = slow_svc(path, 300)) > 0, 1);
    rm_svc_slow_timeout = 100;
    rm_down = slow_told = 0;
    start("tester");
    bof_bbs_read_marks_initialize();
    EXPECT_INT(slow_told, 1);
    EXPECT_INT(bof_bbs_read_marks_unavailable(), 1);
    EXPECT_INT(bof_bbs_post_unread_time(5, NOW - 100, 0), 0);
    kill(pid, SIGKILL);
    waitpid(pid, NULL, 0);

    bof_bbs_read_marks_release();
    unlink(path);
    bof_bbs_read_marks_on_slow(NULL);
    rm_down = 0;
    rm_svc_timeout = RM_SVC_TIMEOUT;
    rm_svc_slow_timeout = RM_SVC_SLOW_TIMEOUT;
    rm_svc = 0;
    rm_sock = GET_SVC_SOCKET(readmark);
}

// A readmark.svc at path that writes each request to log and answers it
// with reply (a child process); 0 if it could not start.
static pid_t
log_svc(const char *path, const char *log, const char *reply)
{
    struct sockaddr_un sa = { .sun_family = AF_UNIX };
    int ls = socket(AF_UNIX, SOCK_STREAM, 0);
    pid_t pid;

    snprintf(sa.sun_path, sizeof(sa.sun_path), "%s", path);
    unlink(path);
    if (bind(ls, (struct sockaddr *)&sa, sizeof(sa)) || listen(ls, 16))
        return 0;
    if ((pid = fork()) == 0) {
        signal(SIGPIPE, SIG_IGN);
        for (;;) {
            int c = accept(ls, NULL, NULL), n;
            char buf[256];
            FILE *fp;
            if (c < 0)
                _exit(0);
            if ((n = read(c, buf, sizeof(buf) - 1)) > 0 &&
                (fp = fopen(log, "a"))) {
                fwrite(buf, 1, n, fp);
                fclose(fp);
            }
            (void)!write(c, reply, strlen(reply));
            close(c);
        }
    }
    close(ls);
    return pid;
}

// An account deleted or renamed: readmark.svc is told (and waited for);
// without it the marks are in the home, nothing to tell.
static void
test_svc_person(void)
{
    char path[64], log[64], got[256] = "";
    FILE *fp;
    pid_t pid;

    snprintf(path, sizeof(path), "/tmp/rm_test.%d.sock", (int)getpid());
    snprintf(log, sizeof(log), "/tmp/rm_test.%d.log", (int)getpid());
    unlink(log);
    rm_sock = path;

    rm_svc = 1;
    EXPECT_INT((pid = log_svc(path, log, "OK 0\n")) > 0, 1);
    EXPECT_INT(rm_drop_person("gone"), 0);
    EXPECT_INT(rm_rename_person("old", "new"), 0);
    EXPECT_INT(rm_drop_person("a/b"), -1);
    EXPECT_INT(rm_rename_person("old", NULL), -1);
    kill(pid, SIGKILL);
    waitpid(pid, NULL, 0);
    if ((fp = fopen(log, "r"))) {
        got[fread(got, 1, sizeof(got) - 1, fp)] = 0;
        fclose(fp);
    }
    EXPECT_STR(got, "DELETE gone\nRENAME old new\n");

    EXPECT_INT((pid = log_svc(path, log, "ERR couldnt_delete\n")) > 0, 1);
    EXPECT_INT(rm_drop_person("gone"), -1);
    kill(pid, SIGKILL);
    waitpid(pid, NULL, 0);
    unlink(path);
    EXPECT_INT(rm_drop_person("gone"), -1);  // not there

    rm_svc = 0;
    if (!IS_ENABLED(CONFIG_READMARK_TEST))
        EXPECT_INT(rm_drop_person("gone"), 0);  // in the home

    unlink(log);
    rm_sock = GET_SVC_SOCKET(readmark);
}

// With a readmark.svc at $READMARK_SVC_SOCK: the same through it.
static void
test_svc_roundtrip(void)
{
    const char *sock = getenv("READMARK_SVC_SOCK");

    if (!sock || !*sock) {
        printf("(skipped: no READMARK_SVC_SOCK)\n");
        return;
    }
    rm_svc = 1;
    rm_sock = sock;

    start("svctest");
    bof_bbs_read_marks_enter(3);
    read_post(3, NOW - 100, NOW - 90);
    bof_bbs_read_marks_finalize();

    start("svctest");
    bof_bbs_read_marks_enter(4);
    read_post(4, NOW - 200, 0);
    bof_bbs_read_marks_finalize();

    start("svctest");
    EXPECT_INT(bof_bbs_post_unread_time(4, NOW - 200, 0), 0);
    EXPECT_INT(bof_bbs_post_unread_time(4, NOW - 201, 0), 1);
    EXPECT_INT(bof_bbs_post_unread_time(3, NOW - 100, NOW - 90), 0);
    EXPECT_INT(bof_bbs_post_unread_time(3, NOW - 100, NOW - 80), 2);
    bof_bbs_read_marks_release();

    // CONFIG_READMARK_TEST: brc records merged, then asked for.
    {
        unsigned char rec[6 + 8];
        uint32_t bid = 6, t = NOW - 300;
        memcpy(rec, &bid, 4);
        rec[4] = 1, rec[5] = 0;
        memcpy(rec + 6, &t, 4);
        memcpy(rec + 10, &t, 4);
        EXPECT_INT(bof_bbs_read_marks_import_brc3("svctest", NOW - 1000 * DAY_SECONDS,
                                                  rec, sizeof(rec)), 0);
        bof_bbs_read_marks_probe("svctest", NOW - 1000 * DAY_SECONDS, 0);
        bof_bbs_read_marks_probe("svctest", NOW - 1000 * DAY_SECONDS, 6);
        // Sent, not waited for: readmark.svc merges it soon after.
        int unread = 1;
        for (int i = 0; unread && i < 50; i++) {
            start("svctest");
            if ((unread = bof_bbs_post_unread_time(6, NOW - 300, 0)))
                usleep(20000);
        }
        EXPECT_INT(unread, 0);
        bof_bbs_read_marks_release();
    }

    rm_svc = 0;
    rm_sock = GET_SVC_SOCKET(readmark);
}

int
main(void)
{
    test_now = (rm_time_t)time(NULL);
    RUN(test_unread_basics);
    RUN(test_join_by_posts);
    RUN(test_join_into_w);
    RUN(test_normalize);
    RUN(test_merge);
    RUN(test_encode_decode);
    RUN(test_search);
    RUN(test_seen);
    RUN(test_unread_bits);
    RUN(test_file_roundtrip);
    RUN(test_svc_down);
    RUN(test_svc_slow);
    RUN(test_svc_person);
    RUN(test_svc_roundtrip);
    return bof_test_report();
}
