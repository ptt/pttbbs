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
 * Per board (community ID) a mark keeps:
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
 *           merging two marks keeps the one with the newer reset whole.
 * Reading a post adds [t, t]; leaving the board joins ranges with no post
 * of the board between them (from its .DIR), so reading in order costs one
 * range. Over RM_MAX_RANGES the closest two are joined (the posts between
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
 * each other, and at most RM_MAX_BYTES (boards read least lately go). With
 * readmark.svc only which boards have their last post unread (a bit per
 * board, as of a time t0; posts made since are unread) is loaded at first,
 * for the board list; a board is loaded when needed. The format is in
 * rm_put_board() (readmark.svc has the same).
 */

#include "bof_int.h"

// The board cache (site-wide), as people.c reads it.
extern SHM_t *SHM;
extern boardheader_t *bcache;

#define RM_MAX_RANGES   (96)
#define RM_MAX_RECENT   (80)
// Read past this many ranges only within a board; joined on leaving it.
#define RM_MAX_PENDING  (RM_MAX_RANGES * 4)
// Records of .DIR read (from the end) to join ranges.
#define RM_JOIN_SCAN    (2048)
#define RM_YEAR         (365 * DAY_SECONDS)
#define RM_MAGIC        "RMK2"
#define RM_FILE         ".readmark"
#define RM_LOCK         ".readmark.lock"
#define RM_SVC_TIMEOUT  (1000)
#define RM_SVC_SLOW_TIMEOUT (5000)  // asked again, the person told to wait
#define RM_MAX_PAYLOAD  (8 << 20)
#define RM_MAX_BYTES    (256 << 10)  // kept of a person, as readmark.svc
#define RM_HDR_SIZE     (20)
#define RM_RANGE_SIZE   (12)
#define RM_SEEN_SIZE    (8)

typedef uint32_t rm_time_t;  // time4_t, compared unsigned as time4_lt()

typedef struct { rm_time_t lo, hi, seen; } rm_range_t;
typedef struct { rm_time_t create, modified; } rm_seen_t;

typedef struct {
    uint32_t bid;
    rm_time_t reset, w, wseen;
    int nrange, caprange, nrecent, caprecent;
    rm_range_t *ranges;
    rm_seen_t *recent;
    rm_time_t span_lo, span_hi;  // read since last joined; 0: none
    int dirty;
    int loaded;                  // what readmark.svc keeps is merged in
} rm_board_t;


typedef struct {
    rm_board_t *v;
    int n, cap;
} rm_set_t;

static char rm_userid[IDLEN + 1];
static int rm_savable;
static rm_time_t rm_login, rm_published, rm_expire;
static int rm_loaded;
static uint32_t rm_curr;
static rm_set_t rm_marks;
// The boards unread as of rm_t0 (UNREAD_BOARDS): bit bid - 1.
static unsigned char *rm_bits;
static uint32_t rm_nbits;
static rm_time_t rm_t0;
static int rm_lazy;  // boards are loaded one by one (readmark.svc)
// readmark.svc failed this session (unreachable, or no answer even after
// RM_SVC_SLOW_TIMEOUT): every post counts as read, what is read is still
// kept and saved (if it answers by then) at the end.
static int rm_down;
static int rm_svc_timeout = RM_SVC_TIMEOUT;  // ms; tests shorten them
static int rm_svc_slow_timeout = RM_SVC_SLOW_TIMEOUT;
static void (*rm_on_slow)(void);

// Lists the times of the posts of a board at or after lo, newest first, and
// the time down to which none was missed (0 if all). Tests replace it.
typedef int (*rm_list_fn)(uint32_t bid, rm_time_t lo, rm_time_t *out,
                          int max, rm_time_t *verified);
static int rm_list_dir(uint32_t bid, rm_time_t lo, rm_time_t *out, int max,
                       rm_time_t *verified);
static rm_list_fn rm_list_posts = rm_list_dir;

// --------------------------------------------------------------------------
// A board

static int
rm_reserve(void **p, int *cap, int want, size_t size)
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
rm_board_clear(rm_board_t *b)
{
    free(b->ranges);
    free(b->recent);
    memset(b, 0, sizeof(*b));
}

// The earlier of two seen times, 0 (not known) only if both are.
static rm_time_t
rm_min_seen(rm_time_t a, rm_time_t b)
{
    return !a || (b && b < a) ? b : a;
}

static int
rm_add_range_seen(rm_board_t *b, rm_time_t lo, rm_time_t hi, rm_time_t seen)
{
    if (rm_reserve((void **)&b->ranges, &b->caprange, b->nrange + 1,
                   sizeof(rm_range_t)) < 0)
        return -1;
    b->ranges[b->nrange].lo = lo;
    b->ranges[b->nrange].hi = hi;
    b->ranges[b->nrange].seen = seen;
    b->nrange++;
    return 0;
}

static int
rm_add_recent(rm_board_t *b, rm_time_t create, rm_time_t modified)
{
    if (rm_reserve((void **)&b->recent, &b->caprecent, b->nrecent + 1,
                   sizeof(rm_seen_t)) < 0)
        return -1;
    b->recent[b->nrecent].create = create;
    b->recent[b->nrecent].modified = modified;
    b->nrecent++;
    return 0;
}

static int
rm_cmp_range(const void *a, const void *b)
{
    rm_time_t x = ((const rm_range_t *)a)->hi, y = ((const rm_range_t *)b)->hi;
    return x < y ? 1 : x > y ? -1 : 0;
}

static int
rm_cmp_recent(const void *a, const void *b)
{
    const rm_seen_t *x = a, *y = b;
    if (x->create != y->create)
        return x->create < y->create ? 1 : -1;
    return x->modified < y->modified ? 1 : x->modified > y->modified ? -1 : 0;
}

// Whether the post made at t is read; its seen into *seen if so.
static int
rm_covered_seen(const rm_board_t *b, rm_time_t t, rm_time_t *seen)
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
rm_covered(const rm_board_t *b, rm_time_t t)
{
    rm_time_t seen;
    return rm_covered_seen(b, t, &seen);
}

// Folds the oldest range into w.
static void
rm_fold_oldest(rm_board_t *b)
{
    rm_range_t *r = &b->ranges[--b->nrange];
    if (r->hi > b->w)
        b->w = r->hi;
    b->wseen = rm_min_seen(b->wseen, r->seen);
}

// Joins ranges i (newer) and i + 1.
static void
rm_join_at(rm_board_t *b, int i)
{
    b->ranges[i].lo = b->ranges[i + 1].lo;
    b->ranges[i].seen = rm_min_seen(b->ranges[i].seen, b->ranges[i + 1].seen);
    memmove(&b->ranges[i + 1], &b->ranges[i + 2],
            (b->nrange - i - 2) * sizeof(rm_range_t));
    b->nrange--;
}

// Sorts, joins what overlaps or touches, folds into w what reaches it, and
// drops what expired; then keeps at most max_ranges (joining the closest)
// and RM_MAX_RECENT. Readmark.svc does the same (marks.Normalize).
static void
rm_normalize(rm_board_t *b, rm_time_t expire, int max_ranges)
{
    int i, n;

    qsort(b->ranges, b->nrange, sizeof(rm_range_t), rm_cmp_range);
    for (i = n = 0; i < b->nrange; i++) {
        rm_range_t r = b->ranges[i];
        if (r.lo > r.hi)
            continue;
        if (n && (uint64_t)r.hi + 1 >= b->ranges[n - 1].lo) {
            if (r.lo < b->ranges[n - 1].lo)
                b->ranges[n - 1].lo = r.lo;
            b->ranges[n - 1].seen = rm_min_seen(b->ranges[n - 1].seen, r.seen);
            continue;
        }
        b->ranges[n++] = r;
    }
    b->nrange = n;
    // From the oldest: fold ranges reaching w into it.
    while (b->nrange &&
           (uint64_t)b->ranges[b->nrange - 1].lo <= (uint64_t)b->w + 1)
        rm_fold_oldest(b);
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
            rm_fold_oldest(b);
            continue;
        }
        rm_join_at(b, best);
    }

    qsort(b->recent, b->nrecent, sizeof(rm_seen_t), rm_cmp_recent);
    for (i = n = 0; i < b->nrecent; i++) {
        rm_seen_t s = b->recent[i];
        // Sorted with the largest modified first among the same create.
        if (n && b->recent[n - 1].create == s.create)
            continue;
        if (s.create <= expire || !rm_covered(b, s.create))
            continue;
        if (n >= RM_MAX_RECENT)
            break;
        b->recent[n++] = s;
    }
    b->nrecent = n;
}

static size_t
rm_board_size(const rm_board_t *b)
{
    return RM_HDR_SIZE + (size_t)b->nrange * RM_RANGE_SIZE +
           (size_t)b->nrecent * RM_SEEN_SIZE;
}

static rm_time_t
rm_board_newest(const rm_board_t *b)
{
    rm_time_t t = b->w > b->reset ? b->w : b->reset;
    if (b->nrange && b->ranges[0].hi > t)
        t = b->ranges[0].hi;
    return t;
}

// Merges src into dst (both of a board): the newer reset wins whole, else
// what either has read is read.
static int
rm_board_merge(rm_board_t *dst, const rm_board_t *src)
{
    int i;

    if (src->reset < dst->reset)
        return 0;
    if (src->reset > dst->reset) {
        dst->reset = src->reset;
        dst->w = dst->wseen = 0;
        dst->nrange = dst->nrecent = 0;
    }
    if (src->w > dst->w)
        dst->w = src->w;
    if (src->w)
        dst->wseen = rm_min_seen(dst->wseen, src->wseen);
    for (i = 0; i < src->nrange; i++)
        if (rm_add_range_seen(dst, src->ranges[i].lo, src->ranges[i].hi,
                              src->ranges[i].seen) < 0)
            return -1;
    for (i = 0; i < src->nrecent; i++)
        if (rm_add_recent(dst, src->recent[i].create,
                          src->recent[i].modified) < 0)
            return -1;
    rm_normalize(dst, 0, RM_MAX_RANGES);
    return 0;
}

// --------------------------------------------------------------------------
// The boards of a person, sorted by ID

static void
rm_set_free(rm_set_t *s)
{
    for (int i = 0; i < s->n; i++)
        rm_board_clear(&s->v[i]);
    free(s->v);
    memset(s, 0, sizeof(*s));
}

static rm_board_t *
rm_find_in(const rm_set_t *s, uint32_t bid, int *pos)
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

static rm_board_t *
rm_get_in(rm_set_t *s, uint32_t bid)
{
    rm_board_t *b;
    int pos;

    if ((b = rm_find_in(s, bid, &pos)))
        return b;
    if (rm_reserve((void **)&s->v, &s->cap, s->n + 1, sizeof(rm_board_t)) < 0)
        return NULL;
    memmove(&s->v[pos + 1], &s->v[pos], (s->n - pos) * sizeof(rm_board_t));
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
// The file is RM_MAGIC, published u32 (the account's firstlogin), boards.

typedef struct {
    char *p;
    size_t len, cap;
} rm_buf_t;

static int
rm_put(rm_buf_t *o, const void *p, size_t n)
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
rm_put32(rm_buf_t *o, uint32_t v)
{
    unsigned char b[4] = { v, v >> 8, v >> 16, v >> 24 };
    return rm_put(o, b, 4);
}

static int
rm_put16(rm_buf_t *o, uint16_t v)
{
    unsigned char b[2] = { v, v >> 8 };
    return rm_put(o, b, 2);
}

static uint32_t
rm_get32(const unsigned char *p)
{
    return p[0] | p[1] << 8 | p[2] << 16 | (uint32_t)p[3] << 24;
}

static int
rm_put_board(rm_buf_t *o, const rm_board_t *b)
{
    int i, err = 0;

    err |= rm_put32(o, b->bid) | rm_put32(o, b->reset) | rm_put32(o, b->w);
    err |= rm_put32(o, b->wseen);
    err |= rm_put16(o, b->nrange) | rm_put16(o, b->nrecent);
    for (i = 0; i < b->nrange; i++)
        err |= rm_put32(o, b->ranges[i].lo) | rm_put32(o, b->ranges[i].hi) |
               rm_put32(o, b->ranges[i].seen);
    for (i = 0; i < b->nrecent; i++)
        err |= rm_put32(o, b->recent[i].create) |
               rm_put32(o, b->recent[i].modified);
    return err ? -1 : 0;
}

// Merges the boards in p into s; -1 if malformed (what came before stays).
static int
rm_decode_into(rm_set_t *s, const char *p, size_t len)
{
    const unsigned char *u = (const unsigned char *)p, *end = u + len;

    while (u < end) {
        rm_board_t b = { 0 }, *dst;
        int nrange, nrecent, i;

        if (end - u < RM_HDR_SIZE)
            return -1;
        b.bid = rm_get32(u);
        b.reset = rm_get32(u + 4);
        b.w = rm_get32(u + 8);
        b.wseen = rm_get32(u + 12);
        nrange = u[16] | u[17] << 8;
        nrecent = u[18] | u[19] << 8;
        u += RM_HDR_SIZE;
        if ((size_t)(end - u) <
            (size_t)nrange * RM_RANGE_SIZE + (size_t)nrecent * RM_SEEN_SIZE)
            return -1;
        for (i = 0; i < nrange; i++, u += RM_RANGE_SIZE)
            if (rm_add_range_seen(&b, rm_get32(u), rm_get32(u + 4),
                                  rm_get32(u + 8)) < 0)
                goto fail;
        for (i = 0; i < nrecent; i++, u += RM_SEEN_SIZE)
            if (rm_add_recent(&b, rm_get32(u), rm_get32(u + 4)) < 0)
                goto fail;
        rm_normalize(&b, 0, RM_MAX_RANGES);
        if (!b.bid || !(dst = rm_get_in(s, b.bid)) ||
            rm_board_merge(dst, &b) < 0)
            goto fail;
        rm_board_clear(&b);
        continue;
    fail:
        rm_board_clear(&b);
        return -1;
    }
    return 0;
}

// --------------------------------------------------------------------------
// Joining ranges with the posts of the board

static int
rm_list_dir(uint32_t bid, rm_time_t lo, rm_time_t *out, int max,
            rm_time_t *verified)
{
    fileheader_t fh[128];
    char path[PATHLEN];
    const boardheader_t *bh;
    int id, n = 0, scanned = 0, below = 0;
    rm_time_t oldest = UINT32_MAX;

    *verified = UINT32_MAX;
    if (!SHM || !bcache || bid < 1 || bid > MAX_BOARD ||
        !(bh = getbcache(bid))->brdname[0])
        return -1;
    setbfile(path, bh->brdname, FN_DIR);
    id = get_num_records(path, sizeof(fileheader_t));
    while (id >= 1 && scanned < RM_JOIN_SCAN && below < 16) {
        int first = id - 127 > 1 ? id - 127 : 1;
        int got = get_records(path, fh, sizeof(fileheader_t), first,
                              id - first + 1);
        if (got <= 0) {
            id = 1;  // not 0: nothing verified below
            break;
        }
        for (int i = got - 1; i >= 0 && below < 16; i--) {
            rm_time_t t;
            scanned++;
            if (fh[i].filemode & FILE_BOTTOM)
                continue;
            // Deleted posts (no M.* name) are not to be read.
            if (!(t = (rm_time_t)get_fhdr_stamp_ts(fh[i].filename)))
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
rm_cmp_time_desc(const void *a, const void *b)
{
    rm_time_t x = *(const rm_time_t *)a, y = *(const rm_time_t *)b;
    return x < y ? 1 : x > y ? -1 : 0;
}

// Whether a post (in desc list p of n) is strictly between lo and hi.
static int
rm_post_between(const rm_time_t *p, int n, rm_time_t lo, rm_time_t hi)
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
rm_join(rm_board_t *b)
{
    rm_time_t *posts, from, verified;
    int n, i;

    if (!b->span_hi)
        return;
    b->span_lo = b->span_hi = 0;
    rm_normalize(b, rm_expire, RM_MAX_PENDING);
    if (!b->nrange)
        return;
    from = b->w ? b->w : b->ranges[b->nrange - 1].lo;
    if (!(posts = malloc(RM_JOIN_SCAN * sizeof(*posts))))
        return;
    n = rm_list_posts(b->bid, from, posts, RM_JOIN_SCAN, &verified);
    if (n >= 0) {
        qsort(posts, n, sizeof(*posts), rm_cmp_time_desc);
        for (i = 0; i + 1 < b->nrange;) {
            if (b->ranges[i + 1].hi >= verified &&
                !rm_post_between(posts, n, b->ranges[i + 1].hi,
                                 b->ranges[i].lo))
                rm_join_at(b, i);
            else
                i++;
        }
        if (b->nrange && b->w && b->w >= verified &&
            !rm_post_between(posts, n, b->w, b->ranges[b->nrange - 1].lo))
            rm_fold_oldest(b);
    }
    free(posts);
    rm_normalize(b, rm_expire, RM_MAX_RANGES);
}

// --------------------------------------------------------------------------
// Where they are kept

// Tests point these elsewhere.
static int rm_svc = IS_ENABLED(CONFIG_READMARK);
static const char *rm_sock = GET_SVC_SOCKET(readmark);

static int
rm_use_svc(void)
{
    return rm_svc;
}

// Sends hdr and payload to readmark.svc; the whole response (to EOF) into
// *resp (to free()). -1 if it cannot be reached.
static int
rm_svc_call(const char *hdr, const char *payload, size_t len, rm_buf_t *resp,
            int timeout)
{
    char buf[8192];
    int s, n;

    memset(resp, 0, sizeof(*resp));
    if ((s = svc_connect(rm_sock)) < 0)
        return -1;
    if (svc_write(s, hdr, strlen(hdr)) < 0 ||
        (len && svc_write(s, payload, len) < 0)) {
        close(s);
        return -1;
    }
    while ((n = svc_read(s, buf, sizeof(buf), timeout)) > 0)
        if (resp->len + n > RM_MAX_PAYLOAD || rm_put(resp, buf, n) < 0)
            break;
    close(s);
    return 0;
}

// Sends hdr and payload to readmark.svc and hangs up, not waiting for the
// answer: it still does the command. -1 if it cannot be reached.
static int
rm_svc_send(const char *hdr, const char *payload, size_t len)
{
    int s, ok;

    if ((s = svc_connect(rm_sock)) < 0)
        return -1;
    ok = svc_write(s, hdr, strlen(hdr)) >= 0 &&
         (!len || svc_write(s, payload, len) >= 0);
    close(s);
    return ok ? 0 : -1;
}

// Whether readmark.svc answered (an ERR is an answer).
static int
rm_svc_answered(const rm_buf_t *r)
{
    return r->p && r->len >= 2 &&
           (memcmp(r->p, "OK", 2) == 0 ||
            (r->len >= 3 && memcmp(r->p, "ERR", 3) == 0));
}

// Asks readmark.svc, once more for longer if it is slow (rm_on_slow tells
// the person). 0 if it answered; else -1, and the session is down.
static int
rm_svc_ask(const char *hdr, rm_buf_t *r)
{
    int rc = rm_svc_call(hdr, NULL, 0, r, rm_svc_timeout);

    if (rc == 0 && !rm_svc_answered(r)) {
        free(r->p);
        if (rm_on_slow)
            rm_on_slow();
        rc = rm_svc_call(hdr, NULL, 0, r, rm_svc_slow_timeout);
    }
    if (rc == 0 && rm_svc_answered(r))
        return 0;
    rm_down = 1;
    return -1;
}

// Splits "OK <n>\n<payload>"; the payload or NULL.
static const char *
rm_svc_ok(const rm_buf_t *r, size_t *len)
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

static void
rm_load(void)
{
    if (!rm_userid[0] || !is_validuserid(rm_userid))
        return;
    if (rm_use_svc()) {
        char hdr[64];
        rm_buf_t r;
        const char *p;
        size_t len;

        rm_lazy = 1;
        if (rm_down)
            return;
        snprintf(hdr, sizeof(hdr), "UNREAD_BOARDS %s %u\n", rm_userid,
                 rm_published);
        if (rm_svc_ask(hdr, &r) == 0 && (p = rm_svc_ok(&r, &len)) &&
            len >= 8) {
            const unsigned char *u = (const unsigned char *)p;
            uint32_t n = rm_get32(u + 4);
            if ((n + 7) / 8 <= len - 8 && (rm_bits = malloc((n + 7) / 8 + 1))) {
                memcpy(rm_bits, u + 8, (n + 7) / 8);
                rm_nbits = n;
                rm_t0 = rm_get32(u);
            }
        }
        free(r.p);
    } else {
        char path[PATHLEN];
        rm_buf_t f = { 0 };
        char buf[8192];
        int fd, n;

        sethomefile(path, rm_userid, RM_FILE);
        if ((fd = open(path, O_RDONLY)) < 0)
            return;
        while ((n = read(fd, buf, sizeof(buf))) > 0)
            if (rm_put(&f, buf, n) < 0)
                break;
        close(fd);
        if (f.len >= 8 && memcmp(f.p, RM_MAGIC, 4) == 0) {
            rm_time_t pub = rm_get32((unsigned char *)f.p + 4);
            // Another account of the same name (deleted and made again).
            if (!pub || !rm_published || pub == rm_published)
                rm_decode_into(&rm_marks, f.p + 8, f.len - 8);
        }
        free(f.p);
    }
}

static int
rm_cmp_newest(const void *a, const void *b)
{
    rm_time_t x = rm_board_newest(*(rm_board_t *const *)a),
              y = rm_board_newest(*(rm_board_t *const *)b);
    return x < y ? 1 : x > y ? -1 : 0;
}

// The time of the last post of a board (as the board list shows), 0 if
// not known. Tests replace it.
static rm_time_t
rm_last_post_shm(int bid)
{
    return SHM && bid >= 1 && bid <= MAX_BOARD ?
           (rm_time_t)SHM->lastposttime[bid - 1] : 0;
}
static rm_time_t (*rm_last_post)(int bid) = rm_last_post_shm;

// The marks of a board, with what readmark.svc keeps merged in; NULL if
// out of memory.
static rm_board_t *
rm_need(uint32_t bid)
{
    rm_board_t *b = rm_get_in(&rm_marks, bid);
    rm_set_t got = { 0 };
    char hdr[80];
    rm_buf_t r;
    const char *p;
    size_t len;

    if (!b || !rm_lazy || b->loaded)
        return b;
    b->loaded = 1;
    if (rm_down || !rm_userid[0] || !is_validuserid(rm_userid))
        return b;
    snprintf(hdr, sizeof(hdr), "LOAD_BOARD %s %u %u\n", rm_userid,
             rm_published, bid);
    if (rm_svc_ask(hdr, &r) == 0 && (p = rm_svc_ok(&r, &len)) &&
        rm_decode_into(&got, p, len) == 0 && got.n == 1 &&
        got.v[0].bid == bid) {
        // got is another set: b stays where it is.
        rm_board_merge(b, &got.v[0]);
    }
    rm_set_free(&got);
    free(r.p);
    return b;
}

// Merges the boards changed into home/<c>/<id>/.readmark, under a lock.
static int
rm_save_file(void)
{
    char path[PATHLEN], tmp[PATHLEN], lock[PATHLEN];
    rm_set_t kept = { 0 };
    rm_buf_t f = { 0 }, o = { 0 };
    rm_time_t pub = rm_published;
    rm_board_t **order = NULL;
    size_t total = 0;
    char buf[8192];
    int fd, lfd, n, i, ok = -1;

    sethomefile(path, rm_userid, RM_FILE);
    sethomefile(lock, rm_userid, RM_LOCK);
    snprintf(tmp, sizeof(tmp), "%s.%d", path, (int)getpid());
    if ((lfd = OpenCreate(lock, O_RDWR)) < 0)
        return -1;
    flock(lfd, LOCK_EX);
    if ((fd = open(path, O_RDONLY)) >= 0) {
        while ((n = read(fd, buf, sizeof(buf))) > 0)
            if (rm_put(&f, buf, n) < 0)
                break;
        close(fd);
        if (f.len >= 8 && memcmp(f.p, RM_MAGIC, 4) == 0) {
            rm_time_t was = rm_get32((unsigned char *)f.p + 4);
            if (!was || !rm_published || was == rm_published) {
                rm_decode_into(&kept, f.p + 8, f.len - 8);
                if (!pub)
                    pub = was;
            }
        }
    }
    for (i = 0; i < rm_marks.n; i++) {
        rm_board_t *dst;
        if (!rm_marks.v[i].dirty)
            continue;
        if (!(dst = rm_get_in(&kept, rm_marks.v[i].bid)) ||
            rm_board_merge(dst, &rm_marks.v[i]) < 0)
            goto out;
    }
    if (rm_put(&o, RM_MAGIC, 4) < 0 || rm_put32(&o, pub) < 0)
        goto out;
    // The boards read most lately first, up to RM_MAX_BYTES.
    if (kept.n && !(order = malloc(kept.n * sizeof(*order))))
        goto out;
    for (i = 0; i < kept.n; i++)
        order[i] = &kept.v[i];
    qsort(order, kept.n, sizeof(*order), rm_cmp_newest);
    for (i = 0; i < kept.n; i++) {
        rm_board_t *b = order[i];
        if (rm_board_newest(b) <= rm_expire)
            continue;
        if ((total += rm_board_size(b)) > RM_MAX_BYTES)
            break;
        if (rm_put_board(&o, b) < 0)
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
    rm_set_free(&kept);
    free(f.p);
    free(o.p);
    return ok;
}

static int
rm_save_svc(void)
{
    char hdr[80];
    rm_buf_t o = { 0 }, r;
    size_t len;
    int i, ok = -1;

    for (i = 0; i < rm_marks.n; i++)
        if (rm_marks.v[i].dirty && rm_put_board(&o, &rm_marks.v[i]) < 0)
            goto out;
    if (!o.len) {
        ok = 0;
        goto out;
    }
    snprintf(hdr, sizeof(hdr), "SAVE %s %u %zu\n", rm_userid, rm_published,
             o.len);
    if (rm_svc_call(hdr, o.p, o.len, &r, rm_svc_timeout) == 0 &&
        rm_svc_ok(&r, &len))
        ok = 0;
    free(r.p);
out:
    free(o.p);
    return ok;
}

static void
rm_save(void)
{
    int i, any = 0;

    if (!rm_savable || !rm_userid[0] || !is_validuserid(rm_userid))
        return;
    for (i = 0; i < rm_marks.n; i++) {
        rm_join(&rm_marks.v[i]);
        any |= rm_marks.v[i].dirty;
    }
    if (!any)
        return;
    if ((rm_use_svc() ? rm_save_svc() : rm_save_file()) == 0)
        for (i = 0; i < rm_marks.n; i++)
            rm_marks.v[i].dirty = 0;
}

// --------------------------------------------------------------------------
// The API

void
bof_bbs_read_marks_set_person(const char *userid, int savable,
                              int32_t login_time, int32_t published)
{
    strlcpy(rm_userid, userid ? userid : "", sizeof(rm_userid));
    rm_savable = savable;
    rm_login = (rm_time_t)login_time;
    rm_published = (rm_time_t)published;
    rm_expire = rm_login > RM_YEAR ? rm_login - RM_YEAR : 0;
}

int
bof_bbs_read_marks_initialize(void)
{
    if (rm_loaded)
        return 1;
    rm_loaded = 1;
    rm_load();
    return 0;
}

void
bof_bbs_read_marks_update(void)
{
    rm_board_t *b;

    if (rm_loaded && rm_curr && (b = rm_find_in(&rm_marks, rm_curr, NULL)))
        rm_join(b);
}

void
bof_bbs_read_marks_release(void)
{
    rm_set_free(&rm_marks);
    free(rm_bits);
    rm_bits = NULL;
    rm_nbits = 0;
    rm_t0 = 0;
    rm_lazy = 0;
}

void
bof_bbs_read_marks_finalize(void)
{
    if (!rm_loaded)
        return;
    rm_save();
    bof_bbs_read_marks_release();
    rm_loaded = 0;
}

int
bof_bbs_read_marks_enter(int community_id)
{
    const rm_board_t *b;

    bof_bbs_read_marks_initialize();
    if ((uint32_t)community_id != rm_curr) {
        bof_bbs_read_marks_update();
        rm_curr = community_id;
    }
    if (!(b = rm_need(community_id)))
        return 0;
    return b->nrange + (b->w ? 1 : 0) + (b->reset ? 1 : 0);
}

void
bof_bbs_read_marks_switch(const char *userid, int savable,
                          int32_t login_time, int32_t published)
{
    if (strcasecmp(rm_userid, userid ? userid : "") == 0 &&
        rm_login == (rm_time_t)login_time && rm_savable == savable &&
        rm_published == (rm_time_t)published)
        return;
    bof_bbs_read_marks_finalize();
    rm_curr = 0;
    bof_bbs_read_marks_set_person(userid, savable, login_time, published);
}

int
bof_mark_post_as_read(int community_id, const char *fname, int32_t modified)
{
    rm_board_t *b;
    rm_time_t t;
    int i;

    if ((uint32_t)community_id != rm_curr)
        return -1;
    if (!rm_savable)
        return 0;
    bof_bbs_read_marks_initialize();
    t = (rm_time_t)get_fhdr_stamp_ts(fname);
    if (!t || t <= rm_expire || !(b = rm_need(community_id)))
        return 0;

    for (i = 0; i < b->nrecent; i++)
        if (b->recent[i].create == t)
            break;
    if (i < b->nrecent) {
        if ((rm_time_t)modified <= b->recent[i].modified)
            return 0;
        b->recent[i].modified = modified;
    } else {
        if (!rm_covered(b, t)) {
            if (rm_add_range_seen(b, t, t, (rm_time_t)time4(NULL)) < 0)
                return 0;
            if (!b->span_hi || t > b->span_hi)
                b->span_hi = t;
            if (!b->span_lo || t < b->span_lo)
                b->span_lo = t;
        }
        if (rm_add_recent(b, t, modified) < 0)
            return 0;
        rm_normalize(b, rm_expire, RM_MAX_PENDING);
    }
    b->dirty = 1;
    return 0;
}

int
bof_bbs_post_unread_time(int community_id, int32_t ftime, int32_t modified)
{
    const rm_board_t *b;
    rm_time_t t = (rm_time_t)ftime, m = (rm_time_t)modified, seen;

    bof_bbs_read_marks_initialize();
    if (t <= rm_expire || rm_down)
        return 0;
    // The last post of a board not touched (the board list): the bits.
    if (rm_lazy && !m && rm_bits && community_id >= 1 &&
        (uint32_t)community_id <= rm_nbits && rm_last_post(community_id) == t &&
        !rm_find_in(&rm_marks, community_id, NULL)) {
        int i = community_id - 1;
        if (t >= rm_t0)
            return 1;  // made since: not read before
        return (rm_bits[i / 8] >> (i % 8)) & 1;
    }
    if (!(b = rm_need(community_id)) || !rm_covered_seen(b, t, &seen))
        return 1;
    if (!m || time4_is_invalid(modified))
        return 0;
    for (int i = 0; i < b->nrecent; i++) {
        rm_time_t was = b->recent[i].modified;
        if (b->recent[i].create != t)
            continue;
        if (!was || time4_is_invalid((time4_t)was))
            return 0;
        return m > was ? 2 : 0;
    }
    return seen && m > seen ? 2 : 0;
}

int
bof_bbs_post_is_unread(int community_id, const char *fname, int32_t modified)
{
    return bof_bbs_post_unread_time(community_id, get_fhdr_stamp_ts(fname),
                                    modified);
}

static void
rm_reset(int community_id, rm_time_t w)
{
    rm_board_t *b;

    bof_bbs_read_marks_initialize();
    if (!(b = rm_get_in(&rm_marks, community_id)))
        return;
    b->reset = (rm_time_t)time4(NULL);
    b->w = w;
    b->wseen = w ? b->reset : 0;
    b->nrange = b->nrecent = 0;
    b->span_lo = b->span_hi = 0;
    b->dirty = 1;
}

void
bof_bbs_mark_community_read(int community_id, int is_all_read)
{
    rm_reset(community_id, is_all_read ? (rm_time_t)time4(NULL) : 0);
}

void
bof_bbs_mark_community_read_until(int community_id, int32_t t)
{
    rm_reset(community_id, (rm_time_t)t);
}

void
bof_bbs_read_marks_probe(const char *userid, int32_t published,
                         int community_id)
{
    char hdr[80];

    if (!userid || !is_validuserid(userid))
        return;
    if (community_id > 0)
        snprintf(hdr, sizeof(hdr), "LOAD_BOARD %s %u %d\n", userid,
                 (rm_time_t)published, community_id);
    else
        snprintf(hdr, sizeof(hdr), "UNREAD_BOARDS %s %u\n", userid,
                 (rm_time_t)published);
    // The answer is dropped: the session never waits for readmark.svc.
    rm_svc_send(hdr, NULL, 0);
}

int
bof_bbs_read_marks_import_brc3(const char *userid, int32_t published,
                               const void *brc3, size_t len)
{
    char hdr[80];

    if (!userid || !is_validuserid(userid))
        return -1;
    snprintf(hdr, sizeof(hdr), "IMPORT_BRC3 %s %u %zu\n", userid,
             (rm_time_t)published, len);
    // Not waiting: a session logging out should not wait for readmark.svc.
    return rm_svc_send(hdr, brc3, len);
}

// What readmark.svc keeps of an account (CONFIG_READMARK, or _TEST, whose
// sessions merge into it too) changed as the account is: 0 if it took hdr,
// else -1. Without it the marks are in the home (.readmark), which goes
// with the account.
static int
rm_person_call(const char *hdr)
{
    rm_buf_t r;
    int ok;

    if (!rm_svc && !IS_ENABLED(CONFIG_READMARK_TEST))
        return 0;
    if (rm_svc_call(hdr, NULL, 0, &r, rm_svc_slow_timeout) < 0)
        return -1;
    ok = r.p && r.len >= 2 && memcmp(r.p, "OK", 2) == 0;
    free(r.p);
    return ok ? 0 : -1;
}

int
rm_drop_person(const char *userid)
{
    char hdr[IDLEN + 16];

    if (!userid || !is_validuserid(userid))
        return -1;
    snprintf(hdr, sizeof(hdr), "DELETE %s\n", userid);
    return rm_person_call(hdr);
}

int
rm_rename_person(const char *from, const char *to)
{
    char hdr[IDLEN * 2 + 16];

    if (!from || !to || !is_validuserid(from) || !is_validuserid(to))
        return -1;
    snprintf(hdr, sizeof(hdr), "RENAME %s %s\n", from, to);
    return rm_person_call(hdr);
}

// The result is a bound (a time read nearest to ftime); posts are not kept
// one by one, so the caller looks for the first post read from there.
int
bof_bbs_search_read(int community_id, int32_t ftime, int forward,
                    int32_t *result)
{
    const rm_board_t *b;
    rm_time_t t = (rm_time_t)ftime, r = 0;
    int i;

    bof_bbs_read_marks_initialize();
    if (!(b = rm_need(community_id)))
        return -1;
    if (rm_down) {  // all read: the next post either way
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
    return rm_down;
}

void
bof_bbs_read_marks_on_slow(void (*fn)(void))
{
    rm_on_slow = fn;
}
