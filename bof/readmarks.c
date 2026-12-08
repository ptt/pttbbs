/*
 * readmarks.c - bof (Birds Of Feather): which posts a person has read
 * (Lemmy's post_read), for the person in session.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 * Designed with a new data model and written from scratch, not based on the
 * `brc` in BBS source repo. The `readmark.ctl import-brc3` can migrate from
 * existing brc records.
 *
 * Per board (bbs_board_id, its place in the board cache) a mark keeps:
 *   w       every post created at or before w is read (0: none);
 *   ranges  [lo, hi]: every post of the board created in it is read (posts
 *           of other boards in between do not matter); newest first,
 *           disjoint, above w; each (and w) with seen, when the first of
 *           its posts was read (0: not known);
 *   recent  (create, modified) of the newest posts read, to tell those
 *           changed (commented) since; older posts read are changed if
 *           modified after the seen of their range (so some are told
 *           changed that were not, never the other way);
 *   reset   when the board was last marked unread (or read up to a time):
 *           merging two marks keeps the one with the newer reset whole;
 *   toggles posts marked unread (or read again) and when, as Lemmy's
 *           MarkPostAsRead read: false (true): they win over the ranges,
 *           and merging keeps the later toggle of a post.
 * Reading a post adds [t, t]; leaving the board joins ranges with no post
 * of the board between them (from its .DIR), so reading in order costs one
 * range. Over RDMK_MAX_RANGES the closest two are joined (the posts between
 * then count as read). Posts made a year before login count as read.
 *
 * Deviation from Lemmy (post_read, a row per post read, and read_comments
 * per post): ranges, as Discourse's last_read_post_number, so that the
 * marks of a person stay small; a post is keyed by the time in its file
 * name (unique in a board), which both the files and nest.svc keep.
 *
 * With CONFIG_READMARK readmark.svc keeps them, else
 * home/<c>/<id>/.readmark does; either way the boards changed in a session
 * are merged into what is kept, so sessions of a person do not overwrite
 * each other, and at most RDMK_MAX_BYTES (boards read least lately go). With
 * readmark.svc only which boards have their last post unread (a bit per
 * board, as of a time t0; posts made since are unread) is loaded at first,
 * for the board list; a board is loaded when needed. The format is in
 * rdmk_put_board() (readmark.svc has the same).
 */

#include "bof_int.h"

// The board cache (site-wide), as people.c reads it.
extern SHM_t *SHM;
extern boardheader_t *bcache;

#define RDMK_MAX_RANGES   (96)
#define RDMK_MAX_RECENT   (80)
#define RDMK_MAX_TOGGLES  (32)
// Read past this many ranges only within a board; joined on leaving it.
#define RDMK_MAX_PENDING  (RDMK_MAX_RANGES * 4)
// Records of .DIR read (from the end) to join ranges.
#define RDMK_JOIN_SCAN    (2048)
#define RDMK_YEAR         (365 * DAY_SECONDS)
#define RDMK_MAGIC        "RMK3"
#define RDMK_MAGIC_OLD    "RMK2"  // read only: as RMK3 without toggles
#define RDMK_FILE         ".readmark"
#define RDMK_LOCK         ".readmark.lock"
#define RDMK_SVC_TIMEOUT  (1000)
#define RDMK_SVC_SLOW_TIMEOUT (5000)  // asked again, the person told to wait
#define RDMK_MAX_PAYLOAD  (8 << 20)
#define RDMK_MAX_BYTES    (256 << 10)  // kept of a person, as readmark.svc
#define RDMK_HDR_SIZE     (20)
#define RDMK_RANGE_SIZE   (12)
#define RDMK_SEEN_SIZE    (8)
#define RDMK_TOGGLE_SIZE  (9)
#define RDMK_HAS_TOGGLES  (0x8000)  // in nrange: toggles follow

typedef uint32_t rdmk_time_t;  // time4_t, compared unsigned as time4_lt()

typedef struct { rdmk_time_t lo, hi, seen; } rdmk_range_t;
typedef struct { rdmk_time_t create, modified; } rdmk_seen_t;
typedef struct { rdmk_time_t create, at; int unread; } rdmk_toggle_t;

typedef struct {
    uint32_t bid;
    rdmk_time_t reset, w, wseen;
    int nrange, caprange, nrecent, caprecent, ntoggle, captoggle;
    rdmk_range_t *ranges;
    rdmk_seen_t *recent;
    rdmk_toggle_t *toggles;      // newest create first, one per post
    rdmk_time_t span_lo, span_hi;  // read since last joined; 0: none
    int dirty;
    int loaded;                  // what readmark.svc keeps is merged in
} rdmk_board_t;


typedef struct {
    rdmk_board_t *v;
    int n, cap;
} rdmk_set_t;

static char rdmk_userid[IDLEN + 1];
static int rdmk_savable;
static rdmk_time_t rdmk_login, rdmk_published, rdmk_expire;
static int rdmk_loaded;
static uint32_t rdmk_curr;
static rdmk_set_t rdmk_marks;
// The boards unread as of rdmk_t0 (UNREAD_BOARDS): bit bid - 1.
static unsigned char *rdmk_bits;
static uint32_t rdmk_nbits;
static rdmk_time_t rdmk_t0;
static int rdmk_lazy;  // boards are loaded one by one (readmark.svc)
// readmark.svc failed this session (unreachable, or no answer even after
// RDMK_SVC_SLOW_TIMEOUT): every post counts as read, what is read is still
// kept and saved (if it answers by then) at the end.
static int rdmk_down;
static rdmk_time_t rdmk_fresh, rdmk_saved;  // when loaded, and last saved
static int rdmk_svc_timeout = RDMK_SVC_TIMEOUT;  // ms; tests shorten them
static int rdmk_svc_slow_timeout = RDMK_SVC_SLOW_TIMEOUT;
static void (*rdmk_on_slow)(void);

// Lists the times of the posts of a board at or after lo, newest first, and
// the time down to which none was missed (0 if all). Tests replace it.
typedef int (*rdmk_list_fn)(uint32_t bid, rdmk_time_t lo, rdmk_time_t *out,
                            int max, rdmk_time_t *verified);
static int rdmk_list_dir(uint32_t bid, rdmk_time_t lo, rdmk_time_t *out,
                         int max, rdmk_time_t *verified);
static rdmk_list_fn rdmk_list_posts = rdmk_list_dir;

// --------------------------------------------------------------------------
// A board

static int
rdmk_reserve(void **p, int *cap, int want, size_t size)
{
    void *np;
    int ncap;

    if (want <= *cap)
        return 0;
    ncap = *cap ? *cap : 4;
    while (ncap < want)
        ncap *= 2;
    if (!(np = realloc(*p, ncap * size)))
        return -1;
    *p = np;
    *cap = ncap;
    return 0;
}

static void
rdmk_board_clear(rdmk_board_t *b)
{
    free(b->ranges);
    free(b->recent);
    free(b->toggles);
    memset(b, 0, sizeof(*b));
}

// The earlier of two seen times, 0 (not known) only if both are.
static rdmk_time_t
rdmk_min_seen(rdmk_time_t a, rdmk_time_t b)
{
    return !a || (b && b < a) ? b : a;
}

static int
rdmk_add_range_seen(rdmk_board_t *b, rdmk_time_t lo, rdmk_time_t hi,
                    rdmk_time_t seen)
{
    if (rdmk_reserve((void **)&b->ranges, &b->caprange, b->nrange + 1,
                     sizeof(rdmk_range_t)) < 0)
        return -1;
    b->ranges[b->nrange].lo = lo;
    b->ranges[b->nrange].hi = hi;
    b->ranges[b->nrange].seen = seen;
    b->nrange++;
    return 0;
}

static int
rdmk_add_recent(rdmk_board_t *b, rdmk_time_t create, rdmk_time_t modified)
{
    if (rdmk_reserve((void **)&b->recent, &b->caprecent, b->nrecent + 1,
                     sizeof(rdmk_seen_t)) < 0)
        return -1;
    b->recent[b->nrecent].create = create;
    b->recent[b->nrecent].modified = modified;
    b->nrecent++;
    return 0;
}

static int
rdmk_add_toggle(rdmk_board_t *b, rdmk_time_t create, rdmk_time_t at,
                int unread)
{
    if (rdmk_reserve((void **)&b->toggles, &b->captoggle, b->ntoggle + 1,
                     sizeof(rdmk_toggle_t)) < 0)
        return -1;
    b->toggles[b->ntoggle].create = create;
    b->toggles[b->ntoggle].at = at;
    b->toggles[b->ntoggle].unread = !!unread;
    b->ntoggle++;
    return 0;
}

static int
rdmk_cmp_range(const void *a, const void *b)
{
    rdmk_time_t x = ((const rdmk_range_t *)a)->hi;
    rdmk_time_t y = ((const rdmk_range_t *)b)->hi;
    return x < y ? 1 : x > y ? -1 : 0;
}

static int
rdmk_cmp_recent(const void *a, const void *b)
{
    const rdmk_seen_t *x = a, *y = b;
    if (x->create != y->create)
        return x->create < y->create ? 1 : -1;
    return x->modified < y->modified ? 1 : x->modified > y->modified ? -1 : 0;
}

// Newest create first, then the latest; unread wins a tie.
static int
rdmk_cmp_toggle(const void *a, const void *b)
{
    const rdmk_toggle_t *x = a, *y = b;
    if (x->create != y->create)
        return x->create < y->create ? 1 : -1;
    if (x->at != y->at)
        return x->at < y->at ? 1 : -1;
    return y->unread - x->unread;
}

static int
rdmk_cmp_toggle_at(const void *a, const void *b)
{
    const rdmk_toggle_t *x = a, *y = b;
    if (x->at != y->at)
        return x->at < y->at ? 1 : -1;
    return rdmk_cmp_toggle(a, b);
}

static const rdmk_toggle_t *
rdmk_find_toggle(const rdmk_board_t *b, rdmk_time_t t)
{
    for (int i = 0; i < b->ntoggle; i++)
        if (b->toggles[i].create == t)
            return &b->toggles[i];
    return NULL;
}

// Whether the post made at t is read; its seen into *seen if so.
static int
rdmk_covered_seen(const rdmk_board_t *b, rdmk_time_t t, rdmk_time_t *seen)
{
    if (t <= b->w) {
        *seen = b->wseen;
        return 1;
    }
    for (int i = 0; i < b->nrange && b->ranges[i].hi >= t; i++)
        if (b->ranges[i].lo <= t) {
            *seen = b->ranges[i].seen;
            return 1;
        }
    return 0;
}

static int
rdmk_covered(const rdmk_board_t *b, rdmk_time_t t)
{
    rdmk_time_t seen;
    return rdmk_covered_seen(b, t, &seen);
}

// Folds the oldest range into w.
static void
rdmk_fold_oldest(rdmk_board_t *b)
{
    rdmk_range_t *r = &b->ranges[--b->nrange];
    if (r->hi > b->w)
        b->w = r->hi;
    b->wseen = rdmk_min_seen(b->wseen, r->seen);
}

// Joins ranges i (newer) and i + 1.
static void
rdmk_join_at(rdmk_board_t *b, int i)
{
    b->ranges[i].lo = b->ranges[i + 1].lo;
    b->ranges[i].seen = rdmk_min_seen(b->ranges[i].seen, b->ranges[i + 1].seen);
    memmove(&b->ranges[i + 1], &b->ranges[i + 2],
            (b->nrange - i - 2) * sizeof(rdmk_range_t));
    b->nrange--;
}

// Sorts, joins what overlaps or touches, folds into w what reaches it, and
// drops what expired; then keeps at most max_ranges (joining the closest)
// and RDMK_MAX_RECENT. Readmark.svc does the same (marks.Normalize).
static void
rdmk_normalize(rdmk_board_t *b, rdmk_time_t expire, int max_ranges)
{
    int i, n;

    qsort(b->ranges, b->nrange, sizeof(rdmk_range_t), rdmk_cmp_range);
    for (i = n = 0; i < b->nrange; i++) {
        rdmk_range_t r = b->ranges[i];
        if (r.lo > r.hi)
            continue;
        if (n && (uint64_t)r.hi + 1 >= b->ranges[n - 1].lo) {
            if (r.lo < b->ranges[n - 1].lo)
                b->ranges[n - 1].lo = r.lo;
            b->ranges[n - 1].seen =
                rdmk_min_seen(b->ranges[n - 1].seen, r.seen);
            continue;
        }
        b->ranges[n++] = r;
    }
    b->nrange = n;
    // From the oldest: fold ranges reaching w into it.
    while (b->nrange &&
           (uint64_t)b->ranges[b->nrange - 1].lo <= (uint64_t)b->w + 1)
        rdmk_fold_oldest(b);
    while (b->nrange && b->ranges[b->nrange - 1].hi <= expire)
        b->nrange--;

    while (b->nrange > max_ranges) {
        int best = -1;
        uint64_t gap, best_gap = UINT64_MAX;

        for (i = 0; i + 1 < b->nrange; i++) {
            gap = (uint64_t)b->ranges[i].lo - b->ranges[i + 1].hi;
            if (gap < best_gap)
                best_gap = gap, best = i;
        }
        gap = (uint64_t)b->ranges[b->nrange - 1].lo - b->w;
        if (b->w && gap < best_gap) {
            rdmk_fold_oldest(b);
            continue;
        }
        rdmk_join_at(b, best);
    }

    qsort(b->recent, b->nrecent, sizeof(rdmk_seen_t), rdmk_cmp_recent);
    for (i = n = 0; i < b->nrecent; i++) {
        rdmk_seen_t s = b->recent[i];
        // Sorted with the largest modified first among the same create.
        if (n && b->recent[n - 1].create == s.create)
            continue;
        if (s.create <= expire || !rdmk_covered(b, s.create))
            continue;
        if (n >= RDMK_MAX_RECENT)
            break;
        b->recent[n++] = s;
    }
    b->nrecent = n;

    // The latest toggle of each post, not expired, the latest at most.
    if (!b->ntoggle)
        return;
    qsort(b->toggles, b->ntoggle, sizeof(rdmk_toggle_t), rdmk_cmp_toggle);
    for (i = n = 0; i < b->ntoggle; i++) {
        rdmk_toggle_t g = b->toggles[i];
        if (n && b->toggles[n - 1].create == g.create)
            continue;
        if (g.create <= expire || g.at < b->reset)
            continue;
        b->toggles[n++] = g;
    }
    if (n > RDMK_MAX_TOGGLES) {
        qsort(b->toggles, n, sizeof(rdmk_toggle_t), rdmk_cmp_toggle_at);
        n = RDMK_MAX_TOGGLES;
        qsort(b->toggles, n, sizeof(rdmk_toggle_t), rdmk_cmp_toggle);
    }
    b->ntoggle = n;
}

static size_t
rdmk_board_size(const rdmk_board_t *b)
{
    return RDMK_HDR_SIZE + (size_t)b->nrange * RDMK_RANGE_SIZE +
           (size_t)b->nrecent * RDMK_SEEN_SIZE +
           (b->ntoggle ? 2 + (size_t)b->ntoggle * RDMK_TOGGLE_SIZE : 0);
}

static rdmk_time_t
rdmk_board_newest(const rdmk_board_t *b)
{
    rdmk_time_t t = b->w > b->reset ? b->w : b->reset;
    if (b->nrange && b->ranges[0].hi > t)
        t = b->ranges[0].hi;
    for (int i = 0; i < b->ntoggle; i++)
        if (b->toggles[i].at > t)
            t = b->toggles[i].at;
    return t;
}

// Merges src into dst (both of a board): the newer reset wins whole, else
// what either has read is read, but for the later toggle of a post.
static int
rdmk_board_merge(rdmk_board_t *dst, const rdmk_board_t *src)
{
    int i;

    if (src->reset < dst->reset)
        return 0;
    if (src->reset > dst->reset) {
        dst->reset = src->reset;
        dst->w = dst->wseen = 0;
        dst->nrange = dst->nrecent = dst->ntoggle = 0;
    }
    if (src->w > dst->w)
        dst->w = src->w;
    if (src->w)
        dst->wseen = rdmk_min_seen(dst->wseen, src->wseen);
    for (i = 0; i < src->nrange; i++)
        if (rdmk_add_range_seen(dst, src->ranges[i].lo, src->ranges[i].hi,
                                src->ranges[i].seen) < 0)
            return -1;
    for (i = 0; i < src->nrecent; i++)
        if (rdmk_add_recent(dst, src->recent[i].create,
                            src->recent[i].modified) < 0)
            return -1;
    for (i = 0; i < src->ntoggle; i++)
        if (rdmk_add_toggle(dst, src->toggles[i].create, src->toggles[i].at,
                            src->toggles[i].unread) < 0)
            return -1;
    rdmk_normalize(dst, 0, RDMK_MAX_RANGES);
    return 0;
}

// --------------------------------------------------------------------------
// The boards of a person, sorted by ID

static void
rdmk_set_free(rdmk_set_t *s)
{
    for (int i = 0; i < s->n; i++)
        rdmk_board_clear(&s->v[i]);
    free(s->v);
    memset(s, 0, sizeof(*s));
}

static rdmk_board_t *
rdmk_find_in(const rdmk_set_t *s, uint32_t bid, int *pos)
{
    int lo = 0, hi = s->n;

    while (lo < hi) {
        int mid = (lo + hi) / 2;
        if (s->v[mid].bid < bid)
            lo = mid + 1;
        else
            hi = mid;
    }
    if (pos)
        *pos = lo;
    return lo < s->n && s->v[lo].bid == bid ? &s->v[lo] : NULL;
}

static rdmk_board_t *
rdmk_get_in(rdmk_set_t *s, uint32_t bid)
{
    rdmk_board_t *b;
    int pos;

    if ((b = rdmk_find_in(s, bid, &pos)))
        return b;
    if (rdmk_reserve((void **)&s->v, &s->cap, s->n + 1,
                     sizeof(rdmk_board_t)) < 0)
        return NULL;
    memmove(&s->v[pos + 1], &s->v[pos], (s->n - pos) * sizeof(rdmk_board_t));
    s->n++;
    b = &s->v[pos];
    memset(b, 0, sizeof(*b));
    b->bid = bid;
    return b;
}

// --------------------------------------------------------------------------
// Encoding: little endian; a board is
//   bid u32, reset u32, w u32, wseen u32, nrange u16, nrecent u16,
//   nrange * (lo u32, hi u32, seen u32), nrecent * (create u32, modified u32)
// and, if nrange has RDMK_HAS_TOGGLES, ntoggle u16, ntoggle * (create u32,
// at u32, unread u8). The file is RDMK_MAGIC, published u32 (the account's
// firstlogin), boards.

typedef struct {
    char *p;
    size_t len, cap;
} rdmk_buf_t;

static int
rdmk_put(rdmk_buf_t *o, const void *p, size_t n)
{
    if (o->len + n > o->cap) {
        size_t cap = o->cap ? o->cap : 1024;
        char *np;
        while (cap < o->len + n)
            cap *= 2;
        if (!(np = realloc(o->p, cap)))
            return -1;
        o->p = np;
        o->cap = cap;
    }
    memcpy(o->p + o->len, p, n);
    o->len += n;
    return 0;
}

static int
rdmk_put32(rdmk_buf_t *o, uint32_t v)
{
    unsigned char b[4] = { v, v >> 8, v >> 16, v >> 24 };
    return rdmk_put(o, b, 4);
}

static int
rdmk_put16(rdmk_buf_t *o, uint16_t v)
{
    unsigned char b[2] = { v, v >> 8 };
    return rdmk_put(o, b, 2);
}

static uint32_t
rdmk_get32(const unsigned char *p)
{
    return p[0] | p[1] << 8 | p[2] << 16 | (uint32_t)p[3] << 24;
}

static int
rdmk_put_board(rdmk_buf_t *o, const rdmk_board_t *b)
{
    int i, err = 0;

    err |= rdmk_put32(o, b->bid) | rdmk_put32(o, b->reset);
    err |= rdmk_put32(o, b->w);
    err |= rdmk_put32(o, b->wseen);
    err |= rdmk_put16(o, b->nrange | (b->ntoggle ? RDMK_HAS_TOGGLES : 0));
    err |= rdmk_put16(o, b->nrecent);
    for (i = 0; i < b->nrange; i++)
        err |= rdmk_put32(o, b->ranges[i].lo) | rdmk_put32(o, b->ranges[i].hi) |
               rdmk_put32(o, b->ranges[i].seen);
    for (i = 0; i < b->nrecent; i++)
        err |= rdmk_put32(o, b->recent[i].create) |
               rdmk_put32(o, b->recent[i].modified);
    if (b->ntoggle)
        err |= rdmk_put16(o, b->ntoggle);
    for (i = 0; i < b->ntoggle; i++) {
        unsigned char u = b->toggles[i].unread;
        err |= rdmk_put32(o, b->toggles[i].create) |
               rdmk_put32(o, b->toggles[i].at) | rdmk_put(o, &u, 1);
    }
    return err ? -1 : 0;
}

// Merges the boards in p into s; -1 if malformed (what came before stays).
static int
rdmk_decode_into(rdmk_set_t *s, const char *p, size_t len)
{
    const unsigned char *u = (const unsigned char *)p, *end = u + len;

    while (u < end) {
        rdmk_board_t b = { 0 }, *dst;
        int nrange, nrecent, ntoggle, toggles, i;

        if (end - u < RDMK_HDR_SIZE)
            return -1;
        b.bid = rdmk_get32(u);
        b.reset = rdmk_get32(u + 4);
        b.w = rdmk_get32(u + 8);
        b.wseen = rdmk_get32(u + 12);
        nrange = u[16] | u[17] << 8;
        nrecent = u[18] | u[19] << 8;
        toggles = nrange & RDMK_HAS_TOGGLES;
        nrange &= ~RDMK_HAS_TOGGLES;
        u += RDMK_HDR_SIZE;
        if ((size_t)(end - u) <
            (size_t)nrange * RDMK_RANGE_SIZE + (size_t)nrecent * RDMK_SEEN_SIZE)
            return -1;
        for (i = 0; i < nrange; i++, u += RDMK_RANGE_SIZE)
            if (rdmk_add_range_seen(&b, rdmk_get32(u), rdmk_get32(u + 4),
                                    rdmk_get32(u + 8)) < 0)
                goto fail;
        for (i = 0; i < nrecent; i++, u += RDMK_SEEN_SIZE)
            if (rdmk_add_recent(&b, rdmk_get32(u), rdmk_get32(u + 4)) < 0)
                goto fail;
        if (toggles) {
            if (end - u < 2)
                goto fail;
            ntoggle = u[0] | u[1] << 8;
            u += 2;
            if ((size_t)(end - u) < (size_t)ntoggle * RDMK_TOGGLE_SIZE)
                goto fail;
            for (i = 0; i < ntoggle; i++, u += RDMK_TOGGLE_SIZE)
                if (rdmk_add_toggle(&b, rdmk_get32(u), rdmk_get32(u + 4),
                                    u[8]) < 0)
                    goto fail;
        }
        rdmk_normalize(&b, 0, RDMK_MAX_RANGES);
        if (!b.bid || !(dst = rdmk_get_in(s, b.bid)) ||
            rdmk_board_merge(dst, &b) < 0)
            goto fail;
        rdmk_board_clear(&b);
        continue;
    fail:
        rdmk_board_clear(&b);
        return -1;
    }
    return 0;
}

// --------------------------------------------------------------------------
// Joining ranges with the posts of the board

static int
rdmk_list_dir(uint32_t bid, rdmk_time_t lo, rdmk_time_t *out, int max,
              rdmk_time_t *verified)
{
    fileheader_t fh[128];
    char path[PATHLEN];
    const boardheader_t *bh;
    int id, n = 0, scanned = 0, below = 0;
    rdmk_time_t oldest = UINT32_MAX;

    *verified = UINT32_MAX;
    if (!SHM || !bcache || bid < 1 || bid > MAX_BOARD ||
        !(bh = getbcache(bid))->brdname[0])
        return -1;
    setbfile(path, bh->brdname, FN_DIR);
    id = get_num_records(path, sizeof(fileheader_t));
    while (id >= 1 && scanned < RDMK_JOIN_SCAN && below < 16) {
        int first = id - 127 > 1 ? id - 127 : 1;
        int got = get_records(path, fh, sizeof(fileheader_t), first,
                              id - first + 1);
        if (got <= 0) {
            id = 1;  // not 0: nothing verified below
            break;
        }
        for (int i = got - 1; i >= 0 && below < 16; i--) {
            rdmk_time_t t;
            scanned++;
            if (fh[i].filemode & FILE_BOTTOM)
                continue;
            // Deleted posts (no M.* name) are not to be read.
            if (!(t = (rdmk_time_t)get_fhdr_stamp_ts(fh[i].filename)))
                continue;
            if (t < lo) {
                below++;
                continue;
            }
            oldest = t;
            if (n < max)
                out[n++] = t;
        }
        id = first - 1;
    }
    // .DIR is in the order posts were made (a few out of order are fine).
    if (below >= 16)
        *verified = lo;
    else if (id < 1)
        *verified = 0;
    else
        *verified = oldest;
    return n;
}

static int
rdmk_cmp_time_desc(const void *a, const void *b)
{
    rdmk_time_t x = *(const rdmk_time_t *)a, y = *(const rdmk_time_t *)b;
    return x < y ? 1 : x > y ? -1 : 0;
}

// Whether a post (in desc list p of n) is strictly between lo and hi.
static int
rdmk_post_between(const rdmk_time_t *p, int n, rdmk_time_t lo, rdmk_time_t hi)
{
    int a = 0, b = n;

    // First index with p[i] < hi.
    while (a < b) {
        int m = (a + b) / 2;
        if (p[m] >= hi)
            a = m + 1;
        else
            b = m;
    }
    return a < n && p[a] > lo;
}

static void
rdmk_join(rdmk_board_t *b)
{
    rdmk_time_t *posts, from, verified;
    int n, i;

    if (!b->span_hi)
        return;
    b->span_lo = b->span_hi = 0;
    rdmk_normalize(b, rdmk_expire, RDMK_MAX_PENDING);
    if (!b->nrange)
        return;
    from = b->w ? b->w : b->ranges[b->nrange - 1].lo;
    if (!(posts = malloc(RDMK_JOIN_SCAN * sizeof(*posts))))
        return;
    n = rdmk_list_posts(b->bid, from, posts, RDMK_JOIN_SCAN, &verified);
    if (n >= 0) {
        qsort(posts, n, sizeof(*posts), rdmk_cmp_time_desc);
        for (i = 0; i + 1 < b->nrange;) {
            if (b->ranges[i + 1].hi >= verified &&
                !rdmk_post_between(posts, n, b->ranges[i + 1].hi,
                                   b->ranges[i].lo))
                rdmk_join_at(b, i);
            else
                i++;
        }
        if (b->nrange && b->w && b->w >= verified &&
            !rdmk_post_between(posts, n, b->w, b->ranges[b->nrange - 1].lo))
            rdmk_fold_oldest(b);
    }
    free(posts);
    rdmk_normalize(b, rdmk_expire, RDMK_MAX_RANGES);
}

// --------------------------------------------------------------------------
// Where they are kept

// Tests point these elsewhere.
static int rdmk_svc = IS_ENABLED(CONFIG_READMARK);
static const char *rdmk_sock = GET_SVC_SOCKET(readmark);

static int
rdmk_use_svc(void)
{
    return rdmk_svc;
}

// Sends hdr and payload to readmark.svc; the whole response (to EOF) into
// *resp (to free()). -1 if it cannot be reached.
static int
rdmk_svc_call(const char *hdr, const char *payload, size_t len,
              rdmk_buf_t *resp, int timeout)
{
    char buf[8192];
    int s, n;

    memset(resp, 0, sizeof(*resp));
    if ((s = svc_connect(rdmk_sock)) < 0)
        return -1;
    if (svc_write(s, hdr, strlen(hdr)) < 0 ||
        (len && svc_write(s, payload, len) < 0)) {
        close(s);
        return -1;
    }
    while ((n = svc_read(s, buf, sizeof(buf), timeout)) > 0)
        if (resp->len + n > RDMK_MAX_PAYLOAD || rdmk_put(resp, buf, n) < 0)
            break;
    close(s);
    return 0;
}

// Sends hdr and payload to readmark.svc and hangs up, not waiting for the
// answer: it still does the command. -1 if it cannot be reached.
static int
rdmk_svc_send(const char *hdr, const char *payload, size_t len)
{
    int s, ok;

    if ((s = svc_connect(rdmk_sock)) < 0)
        return -1;
    ok = svc_write(s, hdr, strlen(hdr)) >= 0 &&
         (!len || svc_write(s, payload, len) >= 0);
    close(s);
    return ok ? 0 : -1;
}

// Whether readmark.svc answered (an ERR is an answer).
static int
rdmk_svc_answered(const rdmk_buf_t *r)
{
    return r->p && r->len >= 2 &&
           (memcmp(r->p, "OK", 2) == 0 ||
            (r->len >= 3 && memcmp(r->p, "ERR", 3) == 0));
}

// Asks readmark.svc, once more for longer if it is slow (rdmk_on_slow tells
// the person). 0 if it answered; else -1, and the session is down.
static int
rdmk_svc_ask(const char *hdr, rdmk_buf_t *r)
{
    int rc = rdmk_svc_call(hdr, NULL, 0, r, rdmk_svc_timeout);

    if (rc == 0 && !rdmk_svc_answered(r)) {
        free(r->p);
        if (rdmk_on_slow)
            rdmk_on_slow();
        rc = rdmk_svc_call(hdr, NULL, 0, r, rdmk_svc_slow_timeout);
    }
    if (rc == 0 && rdmk_svc_answered(r))
        return 0;
    rdmk_down = 1;
    return -1;
}

// Splits "OK <n>\n<payload>"; the payload or NULL.
static const char *
rdmk_svc_ok(const rdmk_buf_t *r, size_t *len)
{
    const char *nl;
    unsigned long n;

    if (!r->p || r->len < 3 || strncmp(r->p, "OK", 2) != 0 ||
        !(nl = memchr(r->p, '\n', r->len)))
        return NULL;
    n = strtoul(r->p + 2, NULL, 10);
    if (n > r->len - (nl + 1 - r->p))
        return NULL;
    *len = n;
    return nl + 1;
}

// Whether f is a .readmark, of this format or the one before.
static int
rdmk_file_ok(const rdmk_buf_t *f)
{
    return f->len >= 8 && (memcmp(f->p, RDMK_MAGIC, 4) == 0 ||
                           memcmp(f->p, RDMK_MAGIC_OLD, 4) == 0);
}

static void
rdmk_load(void)
{
    if (!rdmk_userid[0] || !is_validuserid(rdmk_userid))
        return;
    if (rdmk_use_svc()) {
        char hdr[64];
        rdmk_buf_t r;
        const char *p;
        size_t len;

        rdmk_lazy = 1;
        if (rdmk_down)
            return;
        snprintf(hdr, sizeof(hdr), "UNREAD_BOARDS %s %u\n", rdmk_userid,
                 rdmk_published);
        if (rdmk_svc_ask(hdr, &r) == 0 && (p = rdmk_svc_ok(&r, &len)) &&
            len >= 8) {
            const unsigned char *u = (const unsigned char *)p;
            uint32_t n = rdmk_get32(u + 4);
            if ((n + 7) / 8 <= len - 8 &&
                (rdmk_bits = malloc((n + 7) / 8 + 1))) {
                memcpy(rdmk_bits, u + 8, (n + 7) / 8);
                rdmk_nbits = n;
                rdmk_t0 = rdmk_get32(u);
            }
        }
        free(r.p);
    } else {
        char path[PATHLEN];
        rdmk_buf_t f = { 0 };
        char buf[8192];
        int fd, n;

        sethomefile(path, rdmk_userid, RDMK_FILE);
        if ((fd = open(path, O_RDONLY)) < 0)
            return;
        while ((n = read(fd, buf, sizeof(buf))) > 0)
            if (rdmk_put(&f, buf, n) < 0)
                break;
        close(fd);
        if (rdmk_file_ok(&f)) {
            rdmk_time_t pub = rdmk_get32((unsigned char *)f.p + 4);
            // Another account of the same name (deleted and made again).
            if (!pub || !rdmk_published || pub == rdmk_published)
                rdmk_decode_into(&rdmk_marks, f.p + 8, f.len - 8);
        }
        free(f.p);
    }
}

static int
rdmk_cmp_newest(const void *a, const void *b)
{
    rdmk_time_t x = rdmk_board_newest(*(rdmk_board_t *const *)a),
              y = rdmk_board_newest(*(rdmk_board_t *const *)b);
    return x < y ? 1 : x > y ? -1 : 0;
}

// The time of the last post of a board (as the board list shows), 0 if
// not known. Tests replace it.
static rdmk_time_t
rdmk_last_post_shm(int bid)
{
    return SHM && bid >= 1 && bid <= MAX_BOARD ?
           (rdmk_time_t)time_to_time4(getbrt(bid)->lastposttime) : 0;
}
static rdmk_time_t (*rdmk_last_post)(int bid) = rdmk_last_post_shm;

// The marks of a board, with what readmark.svc keeps merged in; NULL if
// out of memory.
static rdmk_board_t *
rdmk_need(uint32_t bid)
{
    rdmk_board_t *b = rdmk_get_in(&rdmk_marks, bid);
    rdmk_set_t got = { 0 };
    char hdr[80];
    rdmk_buf_t r;
    const char *p;
    size_t len;

    if (!b || !rdmk_lazy || b->loaded)
        return b;
    b->loaded = 1;
    if (rdmk_down || !rdmk_userid[0] || !is_validuserid(rdmk_userid))
        return b;
    snprintf(hdr, sizeof(hdr), "LOAD_BOARD %s %u %u\n", rdmk_userid,
             rdmk_published, bid);
    if (rdmk_svc_ask(hdr, &r) == 0 && (p = rdmk_svc_ok(&r, &len)) &&
        rdmk_decode_into(&got, p, len) == 0 && got.n == 1 &&
        got.v[0].bid == bid) {
        // got is another set: b stays where it is.
        rdmk_board_merge(b, &got.v[0]);
    }
    rdmk_set_free(&got);
    free(r.p);
    return b;
}

// Merges the boards changed into home/<c>/<id>/.readmark, under a lock.
static int
rdmk_save_file(void)
{
    char path[PATHLEN], tmp[PATHLEN], lock[PATHLEN];
    rdmk_set_t kept = { 0 };
    rdmk_buf_t f = { 0 }, o = { 0 };
    rdmk_time_t pub = rdmk_published;
    rdmk_board_t **order = NULL;
    size_t total = 0;
    char buf[8192];
    int fd, lfd, n, i, ok = -1;

    sethomefile(path, rdmk_userid, RDMK_FILE);
    sethomefile(lock, rdmk_userid, RDMK_LOCK);
    snprintf(tmp, sizeof(tmp), "%s.%d", path, (int)getpid());
    if ((lfd = OpenCreate(lock, O_RDWR)) < 0)
        return -1;
    flock(lfd, LOCK_EX);
    if ((fd = open(path, O_RDONLY)) >= 0) {
        while ((n = read(fd, buf, sizeof(buf))) > 0)
            if (rdmk_put(&f, buf, n) < 0)
                break;
        close(fd);
        if (rdmk_file_ok(&f)) {
            rdmk_time_t was = rdmk_get32((unsigned char *)f.p + 4);
            if (!was || !rdmk_published || was == rdmk_published) {
                rdmk_decode_into(&kept, f.p + 8, f.len - 8);
                if (!pub)
                    pub = was;
            }
        }
    }
    for (i = 0; i < rdmk_marks.n; i++) {
        rdmk_board_t *dst;
        if (!rdmk_marks.v[i].dirty)
            continue;
        if (!(dst = rdmk_get_in(&kept, rdmk_marks.v[i].bid)) ||
            rdmk_board_merge(dst, &rdmk_marks.v[i]) < 0)
            goto out;
    }
    if (rdmk_put(&o, RDMK_MAGIC, 4) < 0 || rdmk_put32(&o, pub) < 0)
        goto out;
    // The boards read most lately first, up to RDMK_MAX_BYTES.
    if (kept.n && !(order = malloc(kept.n * sizeof(*order))))
        goto out;
    for (i = 0; i < kept.n; i++)
        order[i] = &kept.v[i];
    qsort(order, kept.n, sizeof(*order), rdmk_cmp_newest);
    for (i = 0; i < kept.n; i++) {
        rdmk_board_t *b = order[i];
        if (rdmk_board_newest(b) <= rdmk_expire)
            continue;
        if ((total += rdmk_board_size(b)) > RDMK_MAX_BYTES)
            break;
        if (rdmk_put_board(&o, b) < 0)
            goto out;
    }
    if ((fd = OpenCreate(tmp, O_WRONLY | O_TRUNC)) < 0)
        goto out;
    if (write(fd, o.p, o.len) == (ssize_t)o.len && close(fd) == 0 &&
        Rename(tmp, path) == 0)
        ok = 0;
    else {
        close(fd);
        unlink(tmp);
    }
out:
    flock(lfd, LOCK_UN);
    close(lfd);
    free(order);
    rdmk_set_free(&kept);
    free(f.p);
    free(o.p);
    return ok;
}

static int
rdmk_save_svc(void)
{
    char hdr[80];
    rdmk_buf_t o = { 0 }, r;
    size_t len;
    int i, ok = -1;

    for (i = 0; i < rdmk_marks.n; i++)
        if (rdmk_marks.v[i].dirty && rdmk_put_board(&o, &rdmk_marks.v[i]) < 0)
            goto out;
    if (!o.len) {
        ok = 0;
        goto out;
    }
    snprintf(hdr, sizeof(hdr), "SAVE %s %u %zu\n", rdmk_userid, rdmk_published,
             o.len);
    if (rdmk_svc_call(hdr, o.p, o.len, &r, rdmk_svc_timeout) == 0 &&
        rdmk_svc_ok(&r, &len))
        ok = 0;
    free(r.p);
out:
    free(o.p);
    return ok;
}

static void
rdmk_save(void)
{
    int i, any = 0;

    if (!rdmk_savable || !rdmk_userid[0] || !is_validuserid(rdmk_userid))
        return;
    for (i = 0; i < rdmk_marks.n; i++) {
        rdmk_join(&rdmk_marks.v[i]);
        any |= rdmk_marks.v[i].dirty;
    }
    if (!any)
        return;
    if ((rdmk_use_svc() ? rdmk_save_svc() : rdmk_save_file()) == 0)
        for (i = 0; i < rdmk_marks.n; i++)
            rdmk_marks.v[i].dirty = 0;
}

// --------------------------------------------------------------------------
// The API

void
bof_bbs_read_marks_set_person(const char *userid, int savable,
                              int32_t login_time, int32_t published)
{
    strlcpy(rdmk_userid, userid ? userid : "", sizeof(rdmk_userid));
    rdmk_savable = savable;
    rdmk_login = (rdmk_time_t)login_time;
    rdmk_published = (rdmk_time_t)published;
    rdmk_expire = rdmk_login > RDMK_YEAR ? rdmk_login - RDMK_YEAR : 0;
}

int
bof_bbs_read_marks_initialize(void)
{
    if (rdmk_loaded)
        return 1;
    rdmk_loaded = 1;
    rdmk_fresh = (rdmk_time_t)time4(NULL);
    rdmk_load();
    return 0;
}

void
bof_bbs_read_marks_update(void)
{
    rdmk_board_t *b;

    if (rdmk_loaded && rdmk_curr &&
        (b = rdmk_find_in(&rdmk_marks, rdmk_curr, NULL)))
        rdmk_join(b);
}

void
bof_bbs_read_marks_release(void)
{
    rdmk_set_free(&rdmk_marks);
    free(rdmk_bits);
    rdmk_bits = NULL;
    rdmk_nbits = 0;
    rdmk_t0 = 0;
    rdmk_lazy = 0;
}

void
bof_bbs_read_marks_finalize(void)
{
    if (!rdmk_loaded)
        return;
    rdmk_save();
    bof_bbs_read_marks_release();
    rdmk_loaded = 0;
}

int
bof_bbs_read_marks_enter(int bbs_board_id)
{
    const rdmk_board_t *b;

    bof_bbs_read_marks_initialize();
    if ((uint32_t)bbs_board_id != rdmk_curr) {
        bof_bbs_read_marks_update();
        rdmk_curr = bbs_board_id;
    }
    if (!(b = rdmk_need(bbs_board_id)))
        return 0;
    return b->nrange + (b->w ? 1 : 0) + (b->reset ? 1 : 0);
}

// --------------------------------------------------------------------------
// The persons a gateway keeps (bof_bbs_read_marks_cache())

typedef struct {
    char userid[IDLEN + 1];
    int savable, loaded, lazy, down;
    rdmk_time_t login, published, expire, t0, fresh, saved;
    uint32_t curr, nbits;
    rdmk_set_t marks;
    unsigned char *bits;
} rdmk_session_t;

// Those kept besides the person in session, least recently used first.
static rdmk_session_t *rdmk_kept;
static int rdmk_nkept, rdmk_max_kept, rdmk_reload_secs;

// Moves the person in session into *s, leaving none in session.
static void
rdmk_stash(rdmk_session_t *s)
{
    strlcpy(s->userid, rdmk_userid, sizeof(s->userid));
    s->savable = rdmk_savable;
    s->loaded = rdmk_loaded;
    s->lazy = rdmk_lazy;
    s->down = rdmk_down;
    s->login = rdmk_login;
    s->published = rdmk_published;
    s->expire = rdmk_expire;
    s->t0 = rdmk_t0;
    s->fresh = rdmk_fresh;
    s->saved = rdmk_saved;
    s->curr = rdmk_curr;
    s->nbits = rdmk_nbits;
    s->marks = rdmk_marks;
    s->bits = rdmk_bits;
    rdmk_userid[0] = '\0';
    rdmk_savable = rdmk_loaded = rdmk_lazy = rdmk_down = 0;
    rdmk_login = rdmk_published = rdmk_expire = rdmk_t0 = 0;
    rdmk_fresh = rdmk_saved = 0;
    rdmk_curr = rdmk_nbits = 0;
    memset(&rdmk_marks, 0, sizeof(rdmk_marks));
    rdmk_bits = NULL;
}

// Makes *s the person in session (none must be).
static void
rdmk_unstash(const rdmk_session_t *s)
{
    strlcpy(rdmk_userid, s->userid, sizeof(rdmk_userid));
    rdmk_savable = s->savable;
    rdmk_loaded = s->loaded;
    rdmk_lazy = s->lazy;
    rdmk_down = s->down;
    rdmk_login = s->login;
    rdmk_published = s->published;
    rdmk_expire = s->expire;
    rdmk_t0 = s->t0;
    rdmk_fresh = s->fresh;
    rdmk_saved = s->saved;
    rdmk_curr = s->curr;
    rdmk_nbits = s->nbits;
    rdmk_marks = s->marks;
    rdmk_bits = s->bits;
}

// Runs fn with *s as the person in session.
static void
rdmk_with(rdmk_session_t *s, void (*fn)(void))
{
    rdmk_session_t cur;

    rdmk_stash(&cur);
    rdmk_unstash(s);
    fn();
    rdmk_stash(s);
    rdmk_unstash(&cur);
}

static void
rdmk_save_now(void)
{
    rdmk_save();
    rdmk_saved = (rdmk_time_t)time4(NULL);
}

// Drops the kept person i, saving what changed.
static void
rdmk_drop_kept(int i)
{
    rdmk_with(&rdmk_kept[i], bof_bbs_read_marks_finalize);
    memmove(&rdmk_kept[i], &rdmk_kept[i + 1],
            (rdmk_nkept - i - 1) * sizeof(rdmk_session_t));
    rdmk_nkept--;
}

// Loads the marks again (merged) if kept longer than rdmk_reload_secs, for
// what other sessions of the person read meanwhile.
static void
rdmk_refresh(void)
{
    rdmk_time_t now = (rdmk_time_t)time4(NULL);

    if (!rdmk_reload_secs || !rdmk_loaded ||
        now - rdmk_fresh < (rdmk_time_t)rdmk_reload_secs)
        return;
    rdmk_fresh = now;
    if (rdmk_lazy) {
        // Boards are asked for again when needed.
        for (int i = 0; i < rdmk_marks.n; i++)
            rdmk_marks.v[i].loaded = 0;
        free(rdmk_bits);
        rdmk_bits = NULL;
        rdmk_nbits = 0;
        rdmk_down = 0;
    }
    rdmk_load();
}

void
bof_bbs_read_marks_cache(int persons, int reload_secs)
{
    rdmk_session_t *v;

    if (persons < 0)
        persons = 0;
    while (rdmk_nkept > persons)
        rdmk_drop_kept(0);
    if (!persons) {
        free(rdmk_kept);
        rdmk_kept = NULL;
    } else if ((v = realloc(rdmk_kept, persons * sizeof(*v)))) {
        rdmk_kept = v;
    } else {
        persons = rdmk_nkept;
    }
    rdmk_max_kept = persons;
    rdmk_reload_secs = reload_secs > 0 ? reload_secs : 0;
}

void
bof_bbs_read_marks_flush(int older_than)
{
    rdmk_time_t now = (rdmk_time_t)time4(NULL);

    for (int i = 0; i < rdmk_nkept; i++)
        if (now - rdmk_kept[i].saved >= (rdmk_time_t)older_than)
            rdmk_with(&rdmk_kept[i], rdmk_save_now);
    if (now - rdmk_saved >= (rdmk_time_t)older_than)
        rdmk_save_now();
}

void
bof_bbs_read_marks_switch(const char *userid, int savable,
                          int32_t login_time, int32_t published)
{
    const char *id = userid ? userid : "";
    rdmk_session_t next;
    int i, found;

    // The same person (with a cache, whatever its login and savable).
    if (strcasecmp(rdmk_userid, id) == 0 &&
        rdmk_published == (rdmk_time_t)published &&
        (rdmk_max_kept || (rdmk_login == (rdmk_time_t)login_time &&
                           rdmk_savable == savable))) {
        bof_bbs_read_marks_set_person(userid, savable, login_time, published);
        rdmk_refresh();
        return;
    }
    if (!rdmk_max_kept) {
        bof_bbs_read_marks_finalize();
        rdmk_curr = 0;
        bof_bbs_read_marks_set_person(userid, savable, login_time, published);
        return;
    }

    // The next person out of those kept, then the one in session kept.
    for (i = 0; i < rdmk_nkept; i++)
        if (strcasecmp(rdmk_kept[i].userid, id) == 0 &&
            rdmk_kept[i].published == (rdmk_time_t)published)
            break;
    if ((found = i < rdmk_nkept)) {
        next = rdmk_kept[i];
        memmove(&rdmk_kept[i], &rdmk_kept[i + 1],
                (rdmk_nkept - i - 1) * sizeof(rdmk_session_t));
        rdmk_nkept--;
    }
    if (rdmk_userid[0]) {
        if (rdmk_nkept == rdmk_max_kept)
            rdmk_drop_kept(0);
        rdmk_stash(&rdmk_kept[rdmk_nkept++]);
    } else {
        bof_bbs_read_marks_finalize();
        rdmk_curr = 0;
        rdmk_down = 0;
    }
    if (found) {
        rdmk_unstash(&next);
        rdmk_refresh();
    } else {
        rdmk_down = 0;
        rdmk_saved = (rdmk_time_t)time4(NULL);
    }
    bof_bbs_read_marks_set_person(userid, savable, login_time, published);
}

// Sets the toggle of post t; when !unread && !force, only updates an existing
// one.
static void
rdmk_toggle_at(rdmk_board_t *b, rdmk_time_t t, rdmk_time_t at, int unread,
               int force)
{
    int i;

    if (at < b->reset)
        at = b->reset;
    for (i = 0; i < b->ntoggle && b->toggles[i].create != t; i++)
        ;
    if (i < b->ntoggle) {
        if (!unread && !b->toggles[i].unread && b->toggles[i].at >= at)
            return;
        // Later than the toggle it replaces, even within a second.
        b->toggles[i].at = at > b->toggles[i].at ? at : b->toggles[i].at + 1;
        b->toggles[i].unread = unread;
    } else if ((!unread && !force) || rdmk_add_toggle(b, t, at, unread) < 0) {
        return;
    }
    rdmk_normalize(b, rdmk_expire, RDMK_MAX_PENDING);
    b->dirty = 1;
}

// Marks the post fname of the board entered read (or unread).
static int
rdmk_mark(int bbs_board_id, const char *fname, int32_t modified, int read)
{
    rdmk_board_t *b;
    rdmk_time_t t, now, at;
    int i;

    if ((uint32_t)bbs_board_id != rdmk_curr)
        return -1;
    if (!rdmk_savable)
        return 0;
    bof_bbs_read_marks_initialize();
    t = (rdmk_time_t)get_fhdr_stamp_ts(fname);
    if (!t || t <= rdmk_expire || !(b = rdmk_need(bbs_board_id)))
        return 0;
    now = (rdmk_time_t)time4(NULL);
    at = read && !time4_is_invalid(modified) && (rdmk_time_t)modified > now
             ? (rdmk_time_t)modified
             : now;
    if (!read || b->ntoggle)
        rdmk_toggle_at(b, t, at, !read, 0);
    if (!read)
        return 0;

    for (i = 0; i < b->nrecent; i++)
        if (b->recent[i].create == t)
            break;
    if (i < b->nrecent) {
        if ((rdmk_time_t)modified <= b->recent[i].modified)
            return 0;
        b->recent[i].modified = modified;
    } else {
        if (!rdmk_covered(b, t)) {
            if (rdmk_add_range_seen(b, t, t, now) < 0)
                return 0;
            if (!b->span_hi || t > b->span_hi)
                b->span_hi = t;
            if (!b->span_lo || t < b->span_lo)
                b->span_lo = t;
        }
        if (rdmk_add_recent(b, t, modified) < 0)
            return 0;
        rdmk_normalize(b, rdmk_expire, RDMK_MAX_PENDING);
        // Old posts pushed out of recent still check modified > seen; record
        // read-at in toggles so re-reading them clears unread.
        if (!time4_is_invalid(modified) && modified) {
            int in_recent = 0;
            for (i = 0; i < b->nrecent; i++)
                if (b->recent[i].create == t) {
                    in_recent = 1;
                    break;
                }
            rdmk_time_t seen = 0;
            if (!in_recent && rdmk_covered_seen(b, t, &seen) &&
                seen && (rdmk_time_t)modified > seen)
                rdmk_toggle_at(b, t, at, 0, 1);
        }
    }
    b->dirty = 1;
    return 0;
}

// Marks a post of board bid, entering the board if it is not the one.
static void
rdmk_mark_at(int bid, const char *fname, int32_t modified, int read)
{
    if ((uint32_t)bid != rdmk_curr)
        bof_bbs_read_marks_enter(bid);
    rdmk_mark(bid, fname, modified, read);
}

bof_error_t
bof_mark_post_as_read(const bof_mark_post_as_read_t *req)
{
    uint32_t was = rdmk_curr;
    bof_error_t err = BOF_OK;

    if (!req || req->npost_ids < 0 || (req->npost_ids && !req->post_ids) ||
        (!req->npost_ids && (req->bbs_board_id < 1 || !req->bbs_post_file)))
        return BOF_ERR_INVALID_BODY_FIELD;
    if (!req->npost_ids)
        rdmk_mark_at(req->bbs_board_id, req->bbs_post_file, req->bbs_modified,
                     req->read);
    for (int i = 0; i < req->npost_ids; i++) {
        bof_post_key_t key;
        fileheader_t fh = { 0 };
        bof_found_post_t found = { .bbs_header = &fh };
        int bid;

        if ((err = bof_bbs_get_post_key(req->post_ids[i], &key)) != BOF_OK)
            break;
        if (!(bid = getbnum(key.community))) {
            err = BOF_ERR_COULDNT_FIND_POST;
            break;
        }
        // Read: its record tells when it changed (for those changed since).
        if (req->read && (err = bof_bbs_find_post(&key, &found)) != BOF_OK)
            break;
        rdmk_mark_at(bid, key.bbs_post_file, fh.modified, req->read);
    }
    if (was && rdmk_curr != was)
        bof_bbs_read_marks_enter(was);
    return err;
}

int
bof_bbs_post_unread_time(int bbs_board_id, int32_t ftime, int32_t modified)
{
    const rdmk_board_t *b;
    rdmk_time_t t = (rdmk_time_t)ftime, m = (rdmk_time_t)modified, seen;

    bof_bbs_read_marks_initialize();
    if (t <= rdmk_expire || rdmk_down)
        return 0;
    // The last post of a board not touched (the board list): the bits.
    if (rdmk_lazy && !m && rdmk_bits && bbs_board_id >= 1 &&
        (uint32_t)bbs_board_id <= rdmk_nbits &&
        rdmk_last_post(bbs_board_id) == t &&
        !rdmk_find_in(&rdmk_marks, bbs_board_id, NULL)) {
        int i = bbs_board_id - 1;
        if (t >= rdmk_t0)
            return 1;  // made since: not read before
        return (rdmk_bits[i / 8] >> (i % 8)) & 1;
    }
    if (!(b = rdmk_need(bbs_board_id)) || !rdmk_covered_seen(b, t, &seen))
        return 1;
    const rdmk_toggle_t *g = b->ntoggle ? rdmk_find_toggle(b, t) : NULL;
    if (g && g->unread)
        return 1;
    if (!m || time4_is_invalid(modified))
        return 0;
    for (int i = 0; i < b->nrecent; i++) {
        rdmk_time_t was = b->recent[i].modified;
        if (b->recent[i].create != t)
            continue;
        if (!was || time4_is_invalid((time4_t)was))
            return 0;
        return m > was ? 2 : 0;
    }
    if (g && seen && g->at > seen)
        seen = g->at;
    return seen && m > seen ? 2 : 0;
}

int
bof_bbs_post_is_unread(int bbs_board_id, const char *fname, int32_t modified)
{
    return bof_bbs_post_unread_time(bbs_board_id, get_fhdr_stamp_ts(fname),
                                    modified);
}

static void
rdmk_reset(int bbs_board_id, rdmk_time_t w)
{
    rdmk_board_t *b;

    bof_bbs_read_marks_initialize();
    if (!(b = rdmk_get_in(&rdmk_marks, bbs_board_id)))
        return;
    b->reset = (rdmk_time_t)time4(NULL);
    b->w = w;
    // Do not track later edits on posts covered by marking read.
    b->wseen = 0;
    b->nrange = b->nrecent = b->ntoggle = 0;
    b->span_lo = b->span_hi = 0;
    b->dirty = 1;
}

void
bof_bbs_mark_community_read(int bbs_board_id, int is_all_read)
{
    rdmk_reset(bbs_board_id, is_all_read ? (rdmk_time_t)time4(NULL) : 0);
}

void
bof_bbs_mark_community_read_until(int bbs_board_id, int32_t t)
{
    rdmk_reset(bbs_board_id, (rdmk_time_t)t);
}

void
bof_bbs_read_marks_probe(const char *userid, int32_t published,
                         int bbs_board_id)
{
    char hdr[80];

    if (!userid || !is_validuserid(userid))
        return;
    if (bbs_board_id > 0)
        snprintf(hdr, sizeof(hdr), "LOAD_BOARD %s %u %d\n", userid,
                 (rdmk_time_t)published, bbs_board_id);
    else
        snprintf(hdr, sizeof(hdr), "UNREAD_BOARDS %s %u\n", userid,
                 (rdmk_time_t)published);
    // The answer is dropped: the session never waits for readmark.svc.
    rdmk_svc_send(hdr, NULL, 0);
}

int
bof_bbs_read_marks_import_brc3(const char *userid, int32_t published,
                               const void *brc3, size_t len)
{
    char hdr[80];

    if (!userid || !is_validuserid(userid))
        return -1;
    snprintf(hdr, sizeof(hdr), "IMPORT_BRC3 %s %u %zu\n", userid,
             (rdmk_time_t)published, len);
    // Not waiting: a session logging out should not wait for readmark.svc.
    return rdmk_svc_send(hdr, brc3, len);
}

// What readmark.svc keeps of an account (CONFIG_READMARK, or _TEST, whose
// sessions merge into it too) changed as the account is: 0 if it took hdr,
// else -1. Without it the marks are in the home (.readmark), which goes
// with the account.
static int
rdmk_person_call(const char *hdr)
{
    rdmk_buf_t r;
    int ok;

    if (!rdmk_svc && !IS_ENABLED(CONFIG_READMARK_TEST))
        return 0;
    if (rdmk_svc_call(hdr, NULL, 0, &r, rdmk_svc_slow_timeout) < 0)
        return -1;
    ok = r.p && r.len >= 2 && memcmp(r.p, "OK", 2) == 0;
    free(r.p);
    return ok ? 0 : -1;
}

int
rdmk_drop_person(const char *userid)
{
    char hdr[IDLEN + 16];

    if (!userid || !is_validuserid(userid))
        return -1;
    snprintf(hdr, sizeof(hdr), "DELETE %s\n", userid);
    return rdmk_person_call(hdr);
}

int
rdmk_rename_person(const char *from, const char *to)
{
    char hdr[IDLEN * 2 + 16];

    if (!from || !to || !is_validuserid(from) || !is_validuserid(to))
        return -1;
    snprintf(hdr, sizeof(hdr), "RENAME %s %s\n", from, to);
    return rdmk_person_call(hdr);
}

// The result is a bound (a time read nearest to ftime); posts are not kept
// one by one, so the caller looks for the first post read from there.
int
bof_bbs_search_read(int bbs_board_id, int32_t ftime, int forward,
                    int32_t *result)
{
    const rdmk_board_t *b;
    rdmk_time_t t = (rdmk_time_t)ftime, r = 0;
    int i;

    bof_bbs_read_marks_initialize();
    if (!(b = rdmk_need(bbs_board_id)))
        return -1;
    if (rdmk_down) {  // all read: the next post either way
        if (forward ? t == UINT32_MAX : !t)
            return 0;
        if (result)
            *result = (int32_t)(forward ? t + 1 : t - 1);
        return 1;
    }
    if (!b->nrange && !b->w)
        return -1;
    if (forward) {
        if (t == UINT32_MAX)
            return 0;
        if (t < b->w)
            r = t + 1;
        for (i = b->nrange - 1; !r && i >= 0; i--)
            if (b->ranges[i].hi > t)
                r = b->ranges[i].lo > t ? b->ranges[i].lo : t + 1;
    } else {
        if (!t)
            return 0;
        for (i = 0; !r && i < b->nrange; i++)
            if (b->ranges[i].lo < t)
                r = b->ranges[i].hi < t ? b->ranges[i].hi : t - 1;
        if (!r && b->w)
            r = b->w < t ? b->w : t - 1;
    }
    if (!r)
        return 0;
    if (result)
        *result = (int32_t)r;
    return 1;
}

int
bof_bbs_read_marks_unavailable(void)
{
    return rdmk_down;
}

void
bof_bbs_read_marks_on_slow(void (*fn)(void))
{
    rdmk_on_slow = fn;
}
