/*
 * person_shm.c - the read-only SHM of the persons (see person_shm.h).
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include <ctype.h>
#include <errno.h>
#include <fcntl.h>
#include <stdio.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/stat.h>
#include <time.h>
#include <unistd.h>
#include "cmbbs.h"
#include "person_shm.h"

static const char *shm_name = PERSON_SHM_NAME;

// The mapping of a reader, or of the writer.
typedef struct {
    person_shm_header_t *h;
    size_t size;
} mapping_t;

static mapping_t rd, wr;
// No new try to map for the reader before this, after one failed.
static time_t rd_retry;

void
person_shm_set_name(const char *name)
{
    shm_name = name ? name : PERSON_SHM_NAME;
    if (rd.h)
        munmap(rd.h, rd.size);
    rd.h = NULL;
    rd_retry = 0;
}

void
person_shm_retry(void)
{
    rd_retry = 0;
}

// FNV-1a of the sizes and offsets: a layout change without a version bump.
static uint32_t
layout_hash(void)
{
    static const size_t f[] = {
        sizeof(person_shm_header_t), sizeof(person_shm_entry_t),
        offsetof(person_shm_header_t, capacity),
        offsetof(person_shm_header_t, buckets),
        offsetof(person_shm_header_t, size),
        offsetof(person_shm_header_t, count),
        offsetof(person_shm_header_t, ready),
        offsetof(person_shm_header_t, retired),
        offsetof(person_shm_header_t, free_head),
        offsetof(person_shm_header_t, made),
        offsetof(person_shm_header_t, layout),
        offsetof(person_shm_header_t, dirty),
        offsetof(person_shm_entry_t, person_id),
        offsetof(person_shm_entry_t, published),
        offsetof(person_shm_entry_t, free_next),
        offsetof(person_shm_entry_t, bbs_userlevel),
        offsetof(person_shm_entry_t, bbs_role),
        offsetof(person_shm_entry_t, userid),
    };
    uint32_t v = 2166136261u;
    for (size_t i = 0; i < sizeof(f) / sizeof(f[0]); i++)
        v = (v ^ (uint32_t)f[i]) * 16777619u;
    return v;
}

static person_shm_entry_t *
entries(person_shm_header_t *h)
{
    return (person_shm_entry_t *)(h + 1);
}

static uint32_t *
name_hash(person_shm_header_t *h)
{
    return (uint32_t *)(entries(h) + h->capacity);
}

static uint32_t *
id_hash(person_shm_header_t *h)
{
    return name_hash(h) + h->buckets;
}

static uint32_t
hash_name(const char *userid)
{
    uint32_t v = 2166136261u;       // FNV-1a of lower(userid)
    for (; *userid; userid++) {
        v ^= (uint8_t)tolower((unsigned char)*userid);
        v *= 16777619u;
    }
    return v;
}

static uint32_t
hash_id(uint32_t id)
{
    return id * 2654435761u;
}

// --------------------------------------------------------------------------
// Readers

static person_shm_header_t *
reader(void)
{
    if (rd.h && __atomic_load_n(&rd.h->retired, __ATOMIC_ACQUIRE)) {
        munmap(rd.h, rd.size);
        rd.h = NULL;
    }
    if (!rd.h) {
        struct stat st;
        time_t t = time(NULL);
        // Without person.svc, try at most once a second, not every lookup.
        if (t < rd_retry)
            return NULL;
        int fd = bbs_shm_open(shm_name, O_RDONLY, 0);
        if (fd >= 0) {
            if (fstat(fd, &st) == 0 &&
                (size_t)st.st_size >= sizeof(person_shm_header_t)) {
                void *p = bbs_shm_map(fd, st.st_size, PROT_READ);
                if (p != MAP_FAILED) {
                    rd.h = p;
                    rd.size = st.st_size;
                }
            }
            close(fd);
        }
        if (rd.h && (rd.h->version != PERSON_SHM_VERSION ||
                     rd.h->entry_size != sizeof(person_shm_entry_t) ||
                     rd.h->layout != layout_hash() ||
                     rd.h->size > rd.size)) {
            munmap(rd.h, rd.size);
            rd.h = NULL;
        }
        if (!rd.h) {
            rd_retry = t + 1;
            return NULL;
        }
    }
    return rd.h && __atomic_load_n(&rd.h->ready, __ATOMIC_ACQUIRE) ? rd.h : NULL;
}

int
person_shm_ready(void)
{
    return reader() != NULL;
}

// Copies entry i, if its seqlock lets it; then match() decides.
static int
read_entry(person_shm_header_t *h, uint32_t i, person_shm_entry_t *out)
{
    const person_shm_entry_t *e = &entries(h)[i];
    for (int tries = 0; tries < 100; tries++) {
        uint32_t s1 = __atomic_load_n(&e->seq, __ATOMIC_ACQUIRE);
        if (s1 & 1)
            continue;
        memcpy(out, e, sizeof(*out));
        __atomic_thread_fence(__ATOMIC_ACQUIRE);
        if (__atomic_load_n(&e->seq, __ATOMIC_RELAXED) == s1)
            return 1;
    }
    return 0;
}

static uint32_t
find(person_shm_header_t *h, const char *userid, uint32_t id,
     person_shm_entry_t *out)
{
    uint32_t *hash = userid ? name_hash(h) : id_hash(h);
    uint32_t mask = h->buckets - 1;
    uint32_t b = (userid ? hash_name(userid) : hash_id(id)) & mask;
    person_shm_entry_t e;

    for (uint32_t n = 0; n < h->buckets; n++, b = (b + 1) & mask) {
        uint32_t v = __atomic_load_n(&hash[b], __ATOMIC_ACQUIRE);
        if (v == 0)
            return 0;
        if (v == PSHM_GONE || v > h->capacity)
            continue;
        if (!read_entry(h, v - 1, &e) || !e.person_id)
            continue;
        if (userid ? strcasecmp(e.userid, userid) == 0 : e.person_id == id) {
            if (out)
                *out = e;
            return e.person_id;
        }
    }
    return 0;
}

uint32_t
person_shm_find_name(const char *userid, person_shm_entry_t *out)
{
    person_shm_header_t *h = reader();
    if (!h || !userid || !*userid)
        return 0;
    return find(h, userid, 0, out);
}

uint32_t
person_shm_get(uint32_t person_id, person_shm_entry_t *out)
{
    person_shm_header_t *h = reader();
    if (!h || !person_id)
        return 0;
    return find(h, NULL, person_id, out);
}

uint32_t
person_shm_next(uint32_t *pos, person_shm_entry_t *out)
{
    person_shm_header_t *h = reader();
    person_shm_entry_t e;

    while (h && *pos < h->capacity) {
        if (read_entry(h, (*pos)++, &e) && e.person_id) {
            if (out)
                *out = e;
            return e.person_id;
        }
    }
    return 0;
}

uint32_t
person_shm_count(void)
{
    person_shm_header_t *h = reader();
    return h ? __atomic_load_n(&h->count, __ATOMIC_ACQUIRE) : 0;
}

// --------------------------------------------------------------------------
// Lookups by person ID

uint32_t
person_find(const char *userid, char *rightid)
{
    person_shm_entry_t e;

    if (!userid || !*userid || !person_shm_find_name(userid, &e))
        return 0;
    if (rightid)
        strlcpy(rightid, e.userid, IDLEN + 1);
    return e.person_id;
}

uint32_t
user_person(const user_t *u)
{
    uint32_t v = (uint32_t)u->unum;

    if (!v)
        return 0;
    // Old ones (a slot of .PASSWDS) were converted at the upgrade.
    return (v & PERSON_TAG) ? v & ~PERSON_TAG : 0;
}

void
user_set_person(user_t *u, uint32_t person)
{
    person_shm_entry_t e;

    memset(u, 0, sizeof(*u));
    if (!person)
        return;
    u->unum = (int)(PERSON_TAG | person);
    // published, as firstlogin was (old readers see no slot).
    if (person_shm_get(person, &e))
        u->firstlogin = (time4_t)e.published;
}

int
user_name(const user_t *u, char *buf, size_t sz)
{
    uint32_t person = user_person(u);
    return person ? person_userid(person, buf, sz) : -1;
}

uint32_t
anon_post_author(const fileheader_t *fh)
{
    uint32_t v = (uint32_t)fh->multi.anon_uid;

    // Old ones (a slot of .PASSWDS) were converted at the upgrade.
    if (!(fh->filemode & FILE_ANONYMOUS) || !(v & PERSON_TAG))
        return 0;
    return v & ~PERSON_TAG;
}

int
person_userid(uint32_t person_id, char *buf, size_t sz)
{
    person_shm_entry_t e;
    int deleted = 0;
    uint32_t firstlogin;

    if (person_shm_ready()) {
        if (!person_shm_get(person_id, &e))
            return -1;
        strlcpy(buf, e.userid, sz);
        return 0;
    }
    if (person_svc_person(person_id, &firstlogin, buf, sz, &deleted) < 0 ||
        deleted)
        return -1;
    return 0;
}

// --------------------------------------------------------------------------
// The writer

static void
retire(void)
{
    if (wr.h) {
        __atomic_store_n(&wr.h->retired, 1, __ATOMIC_RELEASE);
        munmap(wr.h, wr.size);
        wr.h = NULL;
    }
}

// Whether at most a quarter of the buckets are deleted ones (they slow
// down misses); else the SHM is made again.
static int
few_deleted(person_shm_header_t *h)
{
    const uint32_t *hash = name_hash(h);
    uint64_t gone = 0;
    for (uint64_t b = 0; b < 2 * (uint64_t)h->buckets; b++)
        gone += hash[b] == PSHM_GONE;
    return gone <= h->buckets / 2;
}

int
person_shm_make(uint32_t capacity)
{
    person_shm_header_t *h;
    uint32_t buckets = 1024;
    int fd;

    if (capacity < 16)
        capacity = 16;
    while (buckets < capacity * 2u)
        buckets <<= 1;
    size_t size = person_shm_size(capacity);

    rd_retry = 0;  // a reader in this process may map it at once
    // Reuse the existing SHM in-place if its layout and capacity match;
    // otherwise retire it for its readers and make a new one.
    if (!wr.h && (fd = bbs_shm_open(shm_name, O_RDWR, 0)) >= 0) {
        struct stat st;
        if (fstat(fd, &st) == 0 && (size_t)st.st_size >= sizeof(*h)) {
            void *p = bbs_shm_map(fd, st.st_size, PROT_READ | PROT_WRITE);
            if (p != MAP_FAILED) {
                wr.h = p;
                wr.size = st.st_size;
            }
        }
        close(fd);
    }
    if (wr.h && wr.size >= size &&
        wr.h->version == PERSON_SHM_VERSION &&
        wr.h->entry_size == sizeof(person_shm_entry_t) &&
        wr.h->layout == layout_hash() &&
        wr.h->capacity == capacity &&
        wr.h->buckets == buckets &&
        wr.h->size == size &&
        !wr.h->dirty && few_deleted(wr.h) &&
        !__atomic_load_n(&wr.h->retired, __ATOMIC_ACQUIRE)) {
        return 0;
    }
    bbs_shm_unlink(shm_name);
    retire();
    if ((fd = bbs_shm_open(shm_name, O_CREAT | O_EXCL | O_RDWR, 0644)) < 0)
        return -1;
    size_t fsize = bbs_shm_round(fd, size);
    if (ftruncate(fd, (off_t)fsize) < 0) {
        close(fd);
        bbs_shm_unlink(shm_name);
        return -1;
    }
    h = bbs_shm_map(fd, fsize, PROT_READ | PROT_WRITE);
    close(fd);
    if (h == MAP_FAILED) {
        bbs_shm_unlink(shm_name);
        return -1;
    }
    // ftruncate gave zeros: empty entries and hashes.
    h->version = PERSON_SHM_VERSION;
    h->entry_size = sizeof(person_shm_entry_t);
    h->capacity = capacity;
    h->buckets = buckets;
    h->size = size;
    h->made = (uint64_t)time(NULL);
    h->layout = layout_hash();
    wr.h = h;
    wr.size = fsize;
    return 0;
}

void
person_shm_set_ready(int ready)
{
    if (wr.h)
        __atomic_store_n(&wr.h->ready, ready ? 1 : 0, __ATOMIC_RELEASE);
}

void
person_shm_retire(void)
{
    if (wr.h)
        bbs_shm_unlink(shm_name);
    retire();
}

// The bucket of key in hash: the one holding index1, or (want_free) the
// first empty or deleted one on its way, so deleted ones are used again.
static int64_t
bucket(uint32_t *hash, uint32_t mask, uint32_t start, uint32_t index1,
       int want_free)
{
    for (uint32_t n = 0, b = start; n <= mask; n++, b = (b + 1) & mask) {
        uint32_t v = hash[b];
        if (want_free ? (v == 0 || v == PSHM_GONE) : v == index1)
            return b;
        if (v == 0)
            return -1;
    }
    return -1;
}

// Deletes bucket b; deleted ones just before an empty one are empty again
// (no probe goes past them), so misses stay short.
static void
unbucket(uint32_t *hash, uint32_t mask, int64_t b)
{
    if (b < 0)
        return;
    __atomic_store_n(&hash[b], PSHM_GONE, __ATOMIC_RELEASE);
    if (hash[(b + 1) & mask] != 0)
        return;
    for (uint32_t n = 0; n <= mask && hash[b] == PSHM_GONE; n++, b = (b - 1) & mask)
        __atomic_store_n(&hash[b], 0, __ATOMIC_RELEASE);
}

static void
unhash(person_shm_header_t *h, uint32_t i)
{
    person_shm_entry_t *e = &entries(h)[i];
    uint32_t mask = h->buckets - 1;
    unbucket(name_hash(h), mask, bucket(name_hash(h), mask, hash_name(e->userid) & mask, i + 1, 0));
    unbucket(id_hash(h), mask, bucket(id_hash(h), mask, hash_id(e->person_id) & mask, i + 1, 0));
}

static void
write_entry(person_shm_entry_t *e, const person_shm_entry_t *v)
{
    uint32_t s = (e->seq + 1) & ~1u;    // even, if a writer crashed in here
    __atomic_store_n(&e->seq, s + 1, __ATOMIC_RELEASE);
    __atomic_thread_fence(__ATOMIC_RELEASE);
    memcpy((char *)e + sizeof(e->seq), (const char *)v + sizeof(v->seq),
           sizeof(*e) - sizeof(e->seq));
    __atomic_store_n(&e->seq, s + 2, __ATOMIC_RELEASE);
}

// Marks the SHM dirty while it changes: a crash leaves it so.
static void
begin_change(person_shm_header_t *h)
{
    __atomic_store_n(&h->dirty, 1, __ATOMIC_RELAXED);
    __atomic_thread_fence(__ATOMIC_SEQ_CST);
}

static int
end_change(person_shm_header_t *h, int r)
{
    __atomic_store_n(&h->dirty, 0, __ATOMIC_RELEASE);
    return r;
}

static int put(person_shm_header_t *h, const person_shm_entry_t *v);

int
person_shm_put(const person_shm_entry_t *v)
{
    person_shm_header_t *h = wr.h;

    if (!h || !v || !v->person_id || !v->userid[0])
        return -1;
    begin_change(h);
    return end_change(h, put(h, v));
}

static int
put(person_shm_header_t *h, const person_shm_entry_t *v)
{
    person_shm_entry_t old;
    uint32_t mask, i;
    int64_t b;

    mask = h->buckets - 1;
    // Find it by its ID: the entries of the ID's buckets.
    i = UINT32_MAX;
    for (uint32_t n = 0, k = hash_id(v->person_id) & mask; n <= mask;
         n++, k = (k + 1) & mask) {
        uint32_t x = id_hash(h)[k];
        if (x == 0)
            break;
        if (x != PSHM_GONE && x <= h->capacity &&
            entries(h)[x - 1].person_id == v->person_id) {
            i = x - 1;
            break;
        }
    }
    if (i != UINT32_MAX) {
        old = entries(h)[i];
        if (strcasecmp(old.userid, v->userid) != 0) {
            // A new name: in the name hash first (if full, nothing changes),
            // then the old name out.
            int64_t nb = bucket(name_hash(h), mask, hash_name(v->userid) & mask, 0, 1);
            if (nb < 0)
                return -1;
            b = bucket(name_hash(h), mask, hash_name(old.userid) & mask, i + 1, 0);
            write_entry(&entries(h)[i], v);
            __atomic_store_n(&name_hash(h)[nb], i + 1, __ATOMIC_RELEASE);
            unbucket(name_hash(h), mask, b);
        } else
            write_entry(&entries(h)[i], v);
        return 0;
    }
    // A new one: both hashes, then a free entry.
    if (!h->free_head && h->count >= h->capacity)
        return -1;
    int64_t nb = bucket(name_hash(h), mask, hash_name(v->userid) & mask, 0, 1);
    int64_t ib = bucket(id_hash(h), mask, hash_id(v->person_id) & mask, 0, 1);
    if (nb < 0 || ib < 0)
        return -1;
    if (h->free_head) {
        i = h->free_head - 1;
        h->free_head = entries(h)[i].free_next;
    } else {
        // With no free entry, the first count entries are all in use.
        i = h->count;
    }
    write_entry(&entries(h)[i], v);
    __atomic_store_n(&name_hash(h)[nb], i + 1, __ATOMIC_RELEASE);
    __atomic_store_n(&id_hash(h)[ib], i + 1, __ATOMIC_RELEASE);
    h->count++;
    return 0;
}

int
person_shm_remove(uint32_t person_id)
{
    person_shm_header_t *h = wr.h;
    person_shm_entry_t empty;
    uint32_t mask, i = UINT32_MAX;

    if (!h || !person_id)
        return -1;
    mask = h->buckets - 1;
    for (uint32_t n = 0, k = hash_id(person_id) & mask; n <= mask;
         n++, k = (k + 1) & mask) {
        uint32_t x = id_hash(h)[k];
        if (x == 0)
            break;
        if (x != PSHM_GONE && x <= h->capacity &&
            entries(h)[x - 1].person_id == person_id) {
            i = x - 1;
            break;
        }
    }
    if (i == UINT32_MAX)
        return -1;
    begin_change(h);
    unhash(h, i);
    memset(&empty, 0, sizeof(empty));
    empty.free_next = h->free_head;
    write_entry(&entries(h)[i], &empty);
    h->free_head = i + 1;
    h->count--;
    return end_change(h, 0);
}

int
person_shm_prune(const uint8_t *seen, size_t seen_bytes)
{
    person_shm_header_t *h = wr.h;
    int removed = 0;

    if (!h)
        return 0;
    for (uint32_t i = 0; i < h->capacity; i++) {
        uint32_t id = entries(h)[i].person_id;
        if (!id)
            continue;
        size_t byte = id >> 3;
        int keep = seen && byte < seen_bytes && (seen[byte] & (1u << (id & 7)));
        if (!keep && person_shm_remove(id) == 0)
            removed++;
    }
    return removed;
}
