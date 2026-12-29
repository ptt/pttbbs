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

#define rdmk_add_range(b, lo, hi) rdmk_add_range_seen(b, lo, hi, 0)

// Now: readmark.svc drops marks that are a year old.
static rdmk_time_t test_now;
#define NOW test_now

// The posts of the board for rdmk_join(), newest first.
static rdmk_time_t fake_posts[64];
static int fake_nposts;

static int
fake_list(uint32_t bid, rdmk_time_t lo, rdmk_time_t *out, int max,
          rdmk_time_t *verified)
{
    int n = 0;
    (void)bid;
    for (int i = 0; i < fake_nposts && n < max; i++)
        if (fake_posts[i] >= lo)
            out[n++] = fake_posts[i];
    *verified = 0;
    return n;
}

static size_t
rdmk_board_size(const rdmk_board_t *b)
{
    return RDMK_HDR_SIZE + (size_t)b->nrange * RDMK_RANGE_SIZE +
           (size_t)b->nrecent * RDMK_SEEN_SIZE +
           (b->ntoggle ? 2 + (size_t)b->ntoggle * RDMK_TOGGLE_SIZE : 0);
}

// readmark.svc in the process: the boards of each person, merged on SAVE.
#define FAKE_MAX 8
static struct {
    char id[BOF_PERSON_NAME_SIZE];
    rdmk_time_t pub;
    rdmk_set_t marks;
} fake_kept[FAKE_MAX];
static int fake_nkept;

static void
fake_reset(void)
{
    for (int i = 0; i < fake_nkept; i++)
        rdmk_set_free(&fake_kept[i].marks);
    memset(fake_kept, 0, sizeof(fake_kept));
    fake_nkept = 0;
}

static int
fake_find(const char *id)
{
    for (int i = 0; i < fake_nkept; i++)
        if (strcasecmp(fake_kept[i].id, id) == 0)
            return i;
    return -1;
}

static void
fake_drop(const char *id)
{
    int i = fake_find(id);
    if (i < 0)
        return;
    rdmk_set_free(&fake_kept[i].marks);
    fake_kept[i] = fake_kept[--fake_nkept];
    memset(&fake_kept[fake_nkept], 0, sizeof(fake_kept[0]));
}

// As readmark.svc: another account of the userid drops the old one's.
static rdmk_set_t *
fake_person(const char *id, rdmk_time_t pub, int make)
{
    int i = fake_find(id);

    if (i >= 0 && pub && fake_kept[i].pub && pub != fake_kept[i].pub) {
        fake_drop(id);
        i = -1;
    }
    if (i < 0) {
        if (!make || fake_nkept == FAKE_MAX)
            return NULL;
        i = fake_nkept++;
        strlcpy(fake_kept[i].id, id, sizeof(fake_kept[i].id));
        fake_kept[i].pub = pub;
    }
    return &fake_kept[i].marks;
}

static int
fake_saved(const char *id)
{
    int i = fake_find(id);
    return i >= 0 && fake_kept[i].marks.n > 0;
}

// A message as it is after it was sent: its fields split. m becomes empty.
static svcmsg_t
svcmsg_received(svcmsg_t *m)
{
    svcmsg_t r = *m;
    char *p = r.buf, *end = p + r.len;

    memset(m, 0, sizeof(*m));
    while (p < end) {
        char *nl = strchr(p, '\n'), *sp = strchr(p, ' ');
        size_t n = strtoul(sp + 1, NULL, 10);
        *sp = *nl = nl[1 + n] = '\0';
        p = nl + 1 + n + 1;
    }
    return r;
}

static int
fake_svc(const char *cmd, svcmsg_t *req, svcmsg_t *resp, int timeout)
{
    char id[BOF_PERSON_NAME_SIZE], to[BOF_PERSON_NAME_SIZE];
    const char *v, *marks;
    size_t len = 0;
    rdmk_buf_t o = { 0 };
    rdmk_set_t *s, got = { 0 };
    rdmk_board_t *b;
    int i, err = 0;

    (void)timeout;
    memset(resp, 0, sizeof(*resp));
    // Split, as what comes from the socket.
    svcmsg_t m = svcmsg_received(req);
    v = svcmsg_get(&m, "name", NULL);
    strlcpy(id, v ? v : "", sizeof(id));
    v = svcmsg_get(&m, "new_name", NULL);
    strlcpy(to, v ? v : "", sizeof(to));
    rdmk_time_t pub = (rdmk_time_t)svcmsg_get_int(&m, "published_at", 0);

    if (strcmp(cmd, "BBS_GET_UNREAD_BOARDS") == 0) {
        fake_person(id, pub, 0);
    } else if (strcmp(cmd, "BBS_GET_BOARD_READ_MARKS") == 0) {
        s = fake_person(id, pub, 0);
        if (s && (b = rdmk_find_in(s, (uint32_t)svcmsg_get_int(&m, "bbs_board_id", 0), NULL)))
            rdmk_put_board(&o, b);
        svcmsg_add(resp, "marks", o.p, o.len);
    } else if (strcmp(cmd, "BBS_SAVE_READ_MARKS") == 0) {
        marks = svcmsg_get(&m, "marks", &len);
        if (!marks || !(s = fake_person(id, pub, 1)) ||
            rdmk_decode_into(&got, marks, len) < 0)
            err = 1;
        for (i = 0; !err && i < got.n; i++)
            if ((b = rdmk_get_in(s, got.v[i].bid)))
                rdmk_board_merge(b, &got.v[i]);
        rdmk_set_free(&got);
    } else if (strcmp(cmd, "BBS_DELETE_READ_MARKS") == 0) {
        fake_drop(id);
    } else if (strcmp(cmd, "BBS_RENAME_READ_MARKS") == 0) {
        fake_drop(to);
        if ((i = fake_find(id)) >= 0)
            strlcpy(fake_kept[i].id, to, sizeof(fake_kept[i].id));
    } else {
        err = 1;
    }
    free(o.p);
    svcmsg_free(&m);
    if (err) {
        svcmsg_free(resp);
        return 1;
    }
    *resp = svcmsg_received(resp);
    return 0;
}

static void
fname_of(char *buf, size_t sz, rdmk_time_t t)
{
    snprintf(buf, sz, "M.%u.A.123", t);
}

static void
start(const char *userid)
{
    bof_bbs_read_marks_release();
    rdmk_loaded = 0;
    rdmk_curr = 0;
    rdmk_list_posts = fake_list;
    fake_nposts = 0;
    bof_bbs_read_marks_set_person(userid, 1, NOW, NOW - 1000 * DAY_SECONDS);
}

static void
read_post(int bid, rdmk_time_t t, rdmk_time_t modified)
{
    char fn[32];
    fname_of(fn, sizeof(fn), t);
    EXPECT_INT(bof_mark_post_as_read(&(bof_mark_post_as_read_t){
                   .bbs_board_id = bid, .bbs_post_file = fn,
                   .bbs_modified = modified, .read = 1 }), BOF_OK);
}

static void
test_unread_basics(void)
{
    start("tester");
    EXPECT_INT(bof_bbs_read_marks_enter(5), 0);
    EXPECT_INT(bof_bbs_post_unread_time(5, NOW - 100, 0), 1);
    // A year before login: read.
    EXPECT_INT(bof_bbs_post_unread_time(5, NOW - RDMK_YEAR, 0), 0);

    read_post(5, NOW - 100, NOW - 100);
    EXPECT_INT(bof_bbs_post_unread_time(5, NOW - 100, NOW - 100), 0);
    EXPECT_INT(bof_bbs_post_unread_time(5, NOW - 100, NOW - 50), 2);
    EXPECT_INT(bof_bbs_post_unread_time(5, NOW - 100, 0), 0);
    EXPECT_INT(bof_bbs_post_unread_time(5, NOW - 99, 0), 1);
    EXPECT_INT(bof_bbs_post_unread_time(5, NOW - 101, 0), 1);
    // Read again after it changed.
    read_post(5, NOW - 100, NOW - 50);
    EXPECT_INT(bof_bbs_post_unread_time(5, NOW - 100, NOW - 50), 0);

    // Another board is entered for it, then left again.
    read_post(6, NOW - 1000, 0);
    EXPECT_INT(rdmk_curr, 5);
    EXPECT_INT(bof_bbs_post_unread_time(6, NOW - 1000, 0), 0);
    EXPECT_INT(bof_bbs_post_unread_time(6, NOW - 100, 0), 1);

    // Post IDs need a backend that keeps them.
    {
        bof_post_id_t ids[] = { 1, 2 };
        EXPECT_INT(bof_mark_post_as_read(&(bof_mark_post_as_read_t){
                       .post_ids = ids, .npost_ids = 2, .read = 1 }),
                   BOF_ERR_BBS_STORAGE_NOT_SUPPORTED);
        EXPECT_INT(bof_mark_post_as_read(&(bof_mark_post_as_read_t){
                       .npost_ids = 1, .read = 1 }),
                   BOF_ERR_INVALID_BODY_FIELD);
        EXPECT_INT(bof_mark_post_as_read(&(bof_mark_post_as_read_t){
                       .bbs_board_id = 5, .read = 1 }),
                   BOF_ERR_INVALID_BODY_FIELD);
    }
}

static void
test_join_by_posts(void)
{
    rdmk_board_t *b;
    rdmk_time_t t[] = { NOW - 10, NOW - 20, NOW - 30, NOW - 40, NOW - 50 };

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
    b = rdmk_find_in(&rdmk_marks, 7, NULL);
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
    rdmk_board_t *b;
    rdmk_time_t t[] = { NOW - 10, NOW - 20, NOW - 30 };

    start("tester");
    memcpy(fake_posts, t, sizeof(t));
    fake_nposts = 3;
    bof_bbs_read_marks_enter(8);
    bof_bbs_mark_community_read_until(8, NOW - 30);
    read_post(8, NOW - 20, 0);
    bof_bbs_read_marks_update();
    b = rdmk_find_in(&rdmk_marks, 8, NULL);
    EXPECT(b && b->nrange == 0 && b->w == NOW - 20);
}

static void
test_normalize(void)
{
    rdmk_board_t b = { 0 };

    b.bid = 1;
    b.w = 100;
    rdmk_add_range(&b, 300, 400);
    rdmk_add_range(&b, 101, 150);   // touches w
    rdmk_add_range(&b, 350, 500);   // overlaps
    rdmk_add_range(&b, 501, 600);   // touches
    rdmk_add_range(&b, 50, 60);     // under w
    rdmk_add_recent(&b, 320, 1);
    rdmk_add_recent(&b, 320, 5);
    rdmk_add_recent(&b, 200, 1);    // not read: dropped
    rdmk_normalize(&b, 0, RDMK_MAX_RANGES);
    EXPECT_INT(b.w, 150);
    EXPECT_INT(b.nrange, 1);
    EXPECT_INT(b.ranges[0].lo, 300);
    EXPECT_INT(b.ranges[0].hi, 600);
    EXPECT_INT(b.nrecent, 1);
    EXPECT_INT(b.recent[0].modified, 5);

    // Over the limit: the oldest fold into w, newest ranges stay disjoint.
    rdmk_add_range(&b, 1000, 1000);
    rdmk_add_range(&b, 1003, 1003);
    rdmk_add_range(&b, 2000, 2000);
    rdmk_normalize(&b, 0, 3);
    EXPECT_INT(b.w, 600);
    EXPECT_INT(b.nrange, 3);
    EXPECT_INT(b.ranges[1].lo, 1003);
    EXPECT_INT(b.ranges[2].hi, 1000);
    EXPECT(!rdmk_covered(&b, 1001));
    rdmk_normalize(&b, 0, 1);
    EXPECT_INT(b.w, 1003);
    EXPECT_INT(b.nrange, 1);
    EXPECT_INT(b.ranges[0].hi, 2000);
    rdmk_board_clear(&b);
}

static void
test_merge(void)
{
    rdmk_board_t a = { 0 }, c = { 0 };

    a.bid = c.bid = 1;
    a.w = 100;
    rdmk_add_range(&a, 200, 210);
    c.w = 120;
    rdmk_add_range(&c, 300, 300);
    rdmk_board_merge(&a, &c);
    EXPECT_INT(a.w, 120);
    EXPECT_INT(a.nrange, 2);

    // The newer reset wins whole.
    c.reset = 5;
    c.w = 1;
    c.nrange = 0;
    rdmk_board_merge(&a, &c);
    EXPECT_INT(a.reset, 5);
    EXPECT_INT(a.w, 1);
    EXPECT_INT(a.nrange, 0);
    // An older one is dropped.
    c.reset = 4;
    c.w = 900;
    rdmk_board_merge(&a, &c);
    EXPECT_INT(a.w, 1);
    rdmk_board_clear(&a);
    rdmk_board_clear(&c);
}

static void
test_encode_decode(void)
{
    rdmk_board_t b = { 0 };
    rdmk_buf_t o = { 0 };
    rdmk_set_t s = { 0 };
    const rdmk_board_t *got;

    b.bid = 42;
    b.reset = 7;
    b.w = 100;
    b.wseen = 90;
    rdmk_add_range_seen(&b, 300, 400, 410);
    rdmk_add_recent(&b, 350, 360);
    EXPECT_INT(rdmk_put_board(&o, &b), 0);
    EXPECT_INT(o.len, RDMK_HDR_SIZE + RDMK_RANGE_SIZE + RDMK_SEEN_SIZE);
    EXPECT_INT(rdmk_decode_into(&s, o.p, o.len), 0);
    got = rdmk_find_in(&s, 42, NULL);
    EXPECT(got && got->reset == 7 && got->w == 100 && got->nrange == 1 &&
           got->wseen == 90 && got->ranges[0].hi == 400 &&
           got->ranges[0].seen == 410 && got->nrecent == 1 &&
           got->recent[0].modified == 360);
    EXPECT_INT(rdmk_decode_into(&s, o.p, o.len - 1), -1);
    rdmk_set_free(&s);
    rdmk_board_clear(&b);
    free(o.p);
}

static void
mark_unread(int bid, rdmk_time_t t)
{
    char fn[32];
    fname_of(fn, sizeof(fn), t);
    EXPECT_INT(bof_mark_post_as_read(&(bof_mark_post_as_read_t){
                   .bbs_board_id = bid, .bbs_post_file = fn, .read = 0 }),
               BOF_OK);
}

// Posts marked unread (Lemmy's read: false) and read again.
static void
test_toggles(void)
{
    rdmk_board_t a = { 0 }, c = { 0 }, *b;
    rdmk_buf_t o = { 0 };
    rdmk_set_t s = { 0 };

    // Within a session.
    start("tester");
    bof_bbs_read_marks_enter(5);
    read_post(5, NOW - 100, NOW - 100);
    read_post(5, NOW - 90, 0);
    mark_unread(5, NOW - 100);
    EXPECT_INT(bof_bbs_post_unread_time(5, NOW - 100, NOW - 100), 1);
    EXPECT_INT(bof_bbs_post_unread_time(5, NOW - 90, 0), 0);
    read_post(5, NOW - 100, NOW - 100);
    EXPECT_INT(bof_bbs_post_unread_time(5, NOW - 100, NOW - 100), 0);
    b = rdmk_find_in(&rdmk_marks, 5, NULL);
    EXPECT(b && b->ntoggle == 1 && !b->toggles[0].unread);
    // Marking the board read drops them.
    mark_unread(5, NOW - 90);
    bof_bbs_mark_community_read(5, 1);
    EXPECT(b && b->ntoggle == 0);
    EXPECT_INT(bof_bbs_post_unread_time(5, NOW - 90, 0), 0);

    // Merging: the later toggle of a post wins; a newer reset drops them.
    a.bid = c.bid = 1;
    rdmk_add_range(&a, 100, 200);
    rdmk_add_toggle(&a, 150, 10, 1);
    rdmk_add_range(&c, 150, 150);
    rdmk_add_toggle(&c, 150, 9, 0);
    rdmk_add_toggle(&c, 120, 11, 1);
    rdmk_board_merge(&a, &c);
    EXPECT(rdmk_find_toggle(&a, 150) && rdmk_find_toggle(&a, 150)->unread &&
           rdmk_find_toggle(&a, 120) && rdmk_find_toggle(&a, 120)->unread);
    rdmk_board_clear(&c);
    c.bid = 1;
    rdmk_add_toggle(&c, 150, 12, 0);
    rdmk_board_merge(&a, &c);
    EXPECT(rdmk_find_toggle(&a, 150) && !rdmk_find_toggle(&a, 150)->unread &&
           rdmk_find_toggle(&a, 120) && rdmk_find_toggle(&a, 120)->unread);
    c.reset = 13;
    c.ntoggle = 0;
    rdmk_board_merge(&a, &c);
    EXPECT_INT(a.ntoggle, 0);
    // At most RDMK_MAX_TOGGLES, the latest.
    for (int i = 0; i < RDMK_MAX_TOGGLES + 5; i++)
        rdmk_add_toggle(&a, 1000 + i, 100 - i, 1);
    rdmk_normalize(&a, 0, RDMK_MAX_RANGES);
    EXPECT_INT(a.ntoggle, RDMK_MAX_TOGGLES);
    EXPECT_INT(a.toggles[0].create, 1000 + RDMK_MAX_TOGGLES - 1);
    EXPECT_INT(a.toggles[RDMK_MAX_TOGGLES - 1].create, 1000);

    // Encoding: only boards with toggles get them.
    rdmk_board_clear(&c);
    c.bid = 2;
    c.w = 5;
    EXPECT_INT(rdmk_put_board(&o, &a), 0);
    EXPECT_INT(rdmk_put_board(&o, &c), 0);
    EXPECT_INT(o.len, rdmk_board_size(&a) + RDMK_HDR_SIZE);
    EXPECT_INT(rdmk_board_size(&a), RDMK_HDR_SIZE + 2 +
               RDMK_MAX_TOGGLES * RDMK_TOGGLE_SIZE);
    EXPECT_INT(rdmk_decode_into(&s, o.p, o.len), 0);
    b = rdmk_find_in(&s, 1, NULL);
    EXPECT(b && b->ntoggle == RDMK_MAX_TOGGLES && b->toggles[0].unread &&
           b->toggles[0].at == a.toggles[0].at);
    b = rdmk_find_in(&s, 2, NULL);
    EXPECT(b && b->ntoggle == 0 && b->w == 5);
    EXPECT_INT(rdmk_decode_into(&s, o.p, rdmk_board_size(&a) - 1), -1);
    rdmk_set_free(&s);
    rdmk_board_clear(&a);
    rdmk_board_clear(&c);

    // Sessions saved one after the other.
    fake_reset();
    start("tester");
    bof_bbs_read_marks_enter(3);
    read_post(3, NOW - 100, 0);
    read_post(3, NOW - 90, 0);
    bof_bbs_read_marks_finalize();
    start("tester");
    bof_bbs_read_marks_enter(3);
    mark_unread(3, NOW - 100);
    bof_bbs_read_marks_finalize();
    start("tester");
    bof_bbs_read_marks_enter(3);
    EXPECT_INT(bof_bbs_post_unread_time(3, NOW - 100, 0), 1);
    EXPECT_INT(bof_bbs_post_unread_time(3, NOW - 90, 0), 0);
    read_post(3, NOW - 100, 0);
    bof_bbs_read_marks_finalize();
    start("tester");
    EXPECT_INT(bof_bbs_post_unread_time(3, NOW - 100, 0), 0);
    bof_bbs_read_marks_finalize();
    free(o.p);
}

// A gateway keeping the marks of many persons (bof_bbs_read_marks_cache()).
static void
test_cache(void)
{
    const int32_t pub = NOW - 1000 * DAY_SECONDS;
    rdmk_session_t tmp;

    fake_reset();
    start("tester");
    bof_bbs_read_marks_cache(1, 60);

    // tester is kept, not saved, when tiger comes.
    bof_bbs_read_marks_enter(3);
    read_post(3, NOW - 100, 0);
    bof_bbs_read_marks_switch("tiger", 1, NOW, pub);
    EXPECT(!fake_saved("tester"));
    bof_bbs_read_marks_enter(3);
    EXPECT_INT(bof_bbs_post_unread_time(3, NOW - 100, 0), 1);
    read_post(3, NOW - 90, 0);

    // Back to tester as it was; then toad drops tiger, the least recently
    // used, which is saved.
    bof_bbs_read_marks_switch("tester", 1, NOW, pub);
    EXPECT_INT(rdmk_curr, 3);
    EXPECT_INT(bof_bbs_post_unread_time(3, NOW - 100, 0), 0);
    EXPECT_INT(bof_bbs_post_unread_time(3, NOW - 90, 0), 1);
    EXPECT_INT(bof_bbs_post_unread_time(4, NOW - 200, 0), 1);  // loaded
    EXPECT_INT(rdmk_nkept, 1);
    bof_bbs_read_marks_switch("toad", 1, NOW, pub);
    EXPECT(fake_saved("tiger"));
    EXPECT_INT(rdmk_nkept, 1);
    EXPECT_STR(rdmk_kept[0].userid, "tester");

    // flush saves those kept and the one in session.
    bof_bbs_read_marks_flush(0);
    EXPECT(fake_saved("tester"));

    // Another session of tester (e.g. telnet) reads meanwhile: seen once
    // the kept marks are older than reload_secs, merged with tester's own.
    rdmk_stash(&tmp);
    bof_bbs_read_marks_set_person("tester", 1, NOW, pub);
    bof_bbs_read_marks_enter(4);
    read_post(4, NOW - 200, 0);
    bof_bbs_read_marks_finalize();
    rdmk_curr = 0;
    rdmk_userid[0] = '\0';
    rdmk_unstash(&tmp);
    bof_bbs_read_marks_switch("tester", 1, NOW, pub);
    EXPECT_INT(bof_bbs_post_unread_time(4, NOW - 200, 0), 1);
    bof_bbs_read_marks_switch("toad", 1, NOW, pub);
    rdmk_kept[0].fresh -= 61;
    bof_bbs_read_marks_switch("tester", 1, NOW, pub);
    EXPECT_INT(bof_bbs_post_unread_time(4, NOW - 200, 0), 0);
    EXPECT_INT(bof_bbs_post_unread_time(3, NOW - 100, 0), 0);
    // The same person at another login stays in session.
    bof_bbs_read_marks_switch("tester", 1, NOW + 5, pub);
    EXPECT_INT(rdmk_nkept, 1);
    EXPECT_STR(rdmk_userid, "tester");

    // No cache: all saved and dropped.
    bof_bbs_read_marks_cache(0, 0);
    EXPECT_INT(rdmk_nkept, 0);
    bof_bbs_read_marks_finalize();
    bof_bbs_read_marks_release();
}

static void
test_search(void)
{
    int64_t r = 0;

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

// Posts read before the newest RDMK_MAX_RECENT: changed if modified after
// their range was first read.
static void
test_seen(void)
{
    rdmk_time_t later = (rdmk_time_t)time4(NULL) + 100;

    start("tester");
    bof_bbs_read_marks_enter(7);
    read_post(7, NOW - 500, NOW - 500);
    for (int i = 0; i < RDMK_MAX_RECENT + 5; i++)
        read_post(7, NOW - 400 + i, 0);
    EXPECT_INT(bof_bbs_post_unread_time(7, NOW - 500, NOW - 500), 0);
    EXPECT_INT(bof_bbs_post_unread_time(7, NOW - 500, later), 2);
    // Re-reading an old post pushed out of recent clears unread.
    read_post(7, NOW - 500, later);
    EXPECT_INT(bof_bbs_post_unread_time(7, NOW - 500, later), 0);
    EXPECT_INT(bof_bbs_post_unread_time(7, NOW - 500, later + 10), 2);
    read_post(7, NOW - 500, later + 10);
    EXPECT_INT(bof_bbs_post_unread_time(7, NOW - 500, later + 10), 0);
    // Marked read: do not track edits on older posts.
    bof_bbs_mark_community_read_until(7, NOW - 1000);
    read_post(7, NOW - 1100, 0);
    EXPECT_INT(bof_bbs_post_unread_time(7, NOW - 1200, NOW - 1200), 0);
    EXPECT_INT(bof_bbs_post_unread_time(7, NOW - 1200, later), 0);
    bof_bbs_mark_community_read(7, 1);
    EXPECT_INT(bof_bbs_post_unread_time(7, NOW - 500, later), 0);
}

static rdmk_time_t fake_last[8];

static rdmk_time_t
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
    rdmk_lazy = 1;
    rdmk_last_post = fake_last_post;
    free(rdmk_bits);
    rdmk_bits = calloc(1, 1);
    rdmk_nbits = 3;
    rdmk_bits[0] = 0x2;  // board 2 unread
    rdmk_t0 = NOW - 10;
    fake_last[0] = NOW - 100;
    fake_last[1] = NOW - 100;
    fake_last[2] = NOW - 5;   // made after t0
    EXPECT_INT(bof_bbs_post_unread_time(1, NOW - 100, 0), 0);
    EXPECT_INT(bof_bbs_post_unread_time(2, NOW - 100, 0), 1);
    EXPECT_INT(bof_bbs_post_unread_time(3, NOW - 5, 0), 1);
    EXPECT(!rdmk_find_in(&rdmk_marks, 1, NULL));
    EXPECT(!rdmk_find_in(&rdmk_marks, 2, NULL));
    rdmk_last_post = rdmk_last_post_shm;
    bof_bbs_read_marks_release();
}

static void
test_roundtrip(void)
{
    fake_reset();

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
    int64_t r = 0;

    rdmk_svc_call = rdmk_svc_connect;
    rdmk_set_socket("/nonexistent/readmark.svc.sock");
    rdmk_down = 0;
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
    EXPECT_INT(rdmk_find_in(&rdmk_marks, 5, NULL)->dirty, 1);
    // Saving fails quietly.
    bof_bbs_read_marks_finalize();
    rdmk_down = 0;
    rdmk_svc_call = fake_svc;
    rdmk_set_socket(NULL);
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
            (void)!write(c, "ERR 13\nerror 4\nslow\n", 20);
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

    snprintf(path, sizeof(path), "/tmp/rdmk_test.%d.sock", (int)getpid());
    rdmk_svc_call = rdmk_svc_connect;
    rdmk_set_socket(path);
    rdmk_svc_timeout = 50;
    bof_bbs_read_marks_on_slow(count_slow);

    // Answers in 100ms: after the notice, in the longer wait.
    EXPECT_INT((pid = slow_svc(path, 100)) > 0, 1);
    rdmk_svc_slow_timeout = 1000;
    rdmk_down = slow_told = 0;
    start("tester");
    bof_bbs_read_marks_initialize();
    EXPECT_INT(slow_told, 1);
    EXPECT_INT(bof_bbs_read_marks_unavailable(), 0);
    kill(pid, SIGKILL);
    waitpid(pid, NULL, 0);

    // Answers in 300ms: too late even then.
    EXPECT_INT((pid = slow_svc(path, 300)) > 0, 1);
    rdmk_svc_slow_timeout = 100;
    rdmk_down = slow_told = 0;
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
    rdmk_down = 0;
    rdmk_svc_timeout = RDMK_SVC_TIMEOUT;
    rdmk_svc_slow_timeout = RDMK_SVC_SLOW_TIMEOUT;
    rdmk_svc_call = fake_svc;
    rdmk_set_socket(NULL);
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

// An account deleted or renamed: readmark.svc is told (and waited for).
static void
test_svc_person(void)
{
    char path[64], log[64], got[256] = "";
    FILE *fp;
    pid_t pid;

    snprintf(path, sizeof(path), "/tmp/rdmk_test.%d.sock", (int)getpid());
    snprintf(log, sizeof(log), "/tmp/rdmk_test.%d.log", (int)getpid());
    unlink(log);
    rdmk_svc_call = rdmk_svc_connect;
    rdmk_set_socket(path);

    EXPECT_INT((pid = log_svc(path, log, "OK 0\n")) > 0, 1);
    EXPECT_INT(rdmk_drop_person("gone"), 0);
    EXPECT_INT(rdmk_rename_person("old", "new"), 0);
    EXPECT_INT(rdmk_drop_person("a/b"), -1);
    EXPECT_INT(rdmk_rename_person("old", NULL), -1);
    kill(pid, SIGKILL);
    waitpid(pid, NULL, 0);
    if ((fp = fopen(log, "r"))) {
        got[fread(got, 1, sizeof(got) - 1, fp)] = 0;
        fclose(fp);
    }
    EXPECT_STR(got, "BBS_DELETE_READ_MARKS 12\nname 4\ngone\n"
               "BBS_RENAME_READ_MARKS 26\nname 3\nold\nnew_name 3\nnew\n");

    EXPECT_INT((pid = log_svc(path, log, "ERR 24\nerror 14\ncouldnt_delete\n")) > 0, 1);
    EXPECT_INT(rdmk_drop_person("gone"), -1);
    kill(pid, SIGKILL);
    waitpid(pid, NULL, 0);
    unlink(path);
    EXPECT_INT(rdmk_drop_person("gone"), -1);  // not there

    unlink(log);
    rdmk_svc_call = fake_svc;
    rdmk_set_socket(NULL);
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
    rdmk_svc_call = rdmk_svc_connect;
    rdmk_set_socket(sock);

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

    // Marked unread, then read again, through readmark.svc.
    start("svctest");
    bof_bbs_read_marks_enter(3);
    mark_unread(3, NOW - 100);
    bof_bbs_read_marks_finalize();
    start("svctest");
    bof_bbs_read_marks_enter(3);
    EXPECT_INT(bof_bbs_post_unread_time(3, NOW - 100, 0), 1);
    read_post(3, NOW - 100, NOW - 90);
    bof_bbs_read_marks_finalize();
    start("svctest");
    EXPECT_INT(bof_bbs_post_unread_time(3, NOW - 100, 0), 0);
    bof_bbs_read_marks_release();

    // A gateway keeping persons: another session's reads are merged when
    // a kept person's boards are loaded again.
    {
        const int32_t pub = NOW - 1000 * DAY_SECONDS;
        rdmk_session_t tmp;

        start("svctest");
        bof_bbs_read_marks_cache(1, 60);
        bof_bbs_read_marks_enter(5);
        EXPECT_INT(bof_bbs_post_unread_time(5, NOW - 300, 0), 1);
        bof_bbs_read_marks_switch("svctest2", 1, NOW, pub);
        rdmk_stash(&tmp);
        bof_bbs_read_marks_set_person("svctest", 1, NOW, pub);
        bof_bbs_read_marks_enter(5);
        read_post(5, NOW - 300, 0);
        bof_bbs_read_marks_finalize();
        rdmk_curr = 0;
        rdmk_userid[0] = '\0';
        rdmk_unstash(&tmp);
        rdmk_kept[0].fresh -= 61;
        bof_bbs_read_marks_switch("svctest", 1, NOW, pub);
        EXPECT_INT(bof_bbs_post_unread_time(5, NOW - 300, 0), 0);
        bof_bbs_read_marks_cache(0, 0);
        bof_bbs_read_marks_finalize();
        bof_bbs_read_marks_release();
    }

    rdmk_svc_call = fake_svc;
    rdmk_set_socket(NULL);
}

int
main(void)
{
    test_now = (rdmk_time_t)time(NULL);
    rdmk_svc_call = fake_svc;
    RUN(test_unread_basics);
    RUN(test_join_by_posts);
    RUN(test_join_into_w);
    RUN(test_normalize);
    RUN(test_merge);
    RUN(test_encode_decode);
    RUN(test_toggles);
    RUN(test_cache);
    RUN(test_search);
    RUN(test_seen);
    RUN(test_unread_bits);
    RUN(test_roundtrip);
    RUN(test_svc_down);
    RUN(test_svc_slow);
    RUN(test_svc_person);
    RUN(test_svc_roundtrip);
    fake_reset();
    return bof_test_report();
}
