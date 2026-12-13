/*
 * person_shm.h - the read-only SHM of the persons (accounts) of the BBS.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 * person.svc alone writes it, from person.db; everyone else reads it to
 * find an account by userid or person ID, with what Lemmy shows of every
 * author (and the BBS of others). The whole record, and what only its
 * owner needs, is asked of person.svc. Only live accounts are in it.
 *
 * Layout (POSIX SHM PERSON_SHM_NAME, sized when made):
 *   header | entries[capacity] | name_hash[buckets] | id_hash[buckets]
 * A bucket holds an entry index + 1 (0: empty, PSHM_GONE: deleted); both
 * hashes probe linearly. An entry is read under its seqlock (seq odd while
 * written). A SHM made again marks the old one retired: readers map again.
 */

#ifndef INCLUDE_PERSON_SHM_H
#define INCLUDE_PERSON_SHM_H

#include <stddef.h>
#include <stdint.h>
#include "pttstruct.h"

#define PERSON_SHM_VERSION 3
#define PSHM_GONE UINT32_MAX

#define PERSON_NAME_MAX 20      /* Lemmy's actor_name_max_length */

typedef struct person_shm_entry_t {
    uint32_t seq;               /* seqlock */
    uint32_t person_id;         /* 0: a free entry */
    int64_t  published;         /* Lemmy's; the BBS's firstlogin */
    uint32_t free_next;         /* a free entry: index + 1 of the next free one */
    uint32_t bbs_userlevel;     /* permissions (Lemmy's admin, banned) */
    uint32_t bbs_role;
    char     userid[PERSON_NAME_MAX + 1];   /* Lemmy's name */
    char     _reserved[15];
} person_shm_entry_t;
_Static_assert(sizeof(person_shm_entry_t) == 64, "person_shm_entry_t");
_Static_assert(IDLEN <= PERSON_NAME_MAX, "IDLEN");

typedef struct person_shm_header_t {
    uint32_t version;           /* PERSON_SHM_VERSION */
    uint32_t entry_size;        /* sizeof(person_shm_entry_t) */
    uint32_t capacity;          /* entries */
    uint32_t buckets;           /* of each hash, a power of 2 */
    uint64_t size;              /* of the whole SHM */
    uint32_t count;             /* live entries */
    uint32_t ready;             /* built: may be read */
    uint32_t retired;           /* made again: map the new one */
    uint32_t free_head;         /* index + 1 of a free entry (0: none) */
    uint64_t made;              /* when made (Unix seconds) */
    uint32_t layout;            /* hash of the struct layouts: reused if same */
    uint32_t dirty;             /* being changed: not reused (writer crashed) */
    char     _reserved[64 - 56];
} person_shm_header_t;
_Static_assert(sizeof(person_shm_header_t) == 64, "person_shm_header_t");

/* Readers. Each finds an account and copies its entry into *out (may be
 * NULL), returning its person ID; 0 if none, or the SHM is not there or
 * not built (then the caller may ask person.svc). */
uint32_t person_shm_find_name(const char *userid, person_shm_entry_t *out);
uint32_t person_shm_get(uint32_t person_id, person_shm_entry_t *out);
/* Every account, in no order: the next from entry *pos on (start at 0),
 * moving *pos past it; 0 at the end. */
uint32_t person_shm_next(uint32_t *pos, person_shm_entry_t *out);
/* The number of accounts; 0 if the SHM is not there or not built. */
uint32_t person_shm_count(void);
/* Lookups by person ID: from the person SHM, else person.svc. */
/* The person ID of userid (0: none); rightid (may be NULL) gets the userid
 * as the account spells it. */
uint32_t person_find(const char *userid, char *rightid);
/* The userid of an account (into buf); 0, or -1 if none. */
int      person_userid(uint32_t person_id, char *buf, size_t sz);
/* A user_t (board moderators): PERSON_TAG | person ID (old ones, a slot
 * of .PASSWDS, are converted at the upgrade). The person ID of u, 0 if
 * none. */
uint32_t user_person(const user_t *u);
/* Sets u to person (a slot key, without person.svc, as the old user_t). */
void     user_set_person(user_t *u, uint32_t person);
/* The userid of u into buf; 0, or -1 if none. */
int      user_name(const user_t *u, char *buf, size_t sz);
/* The person ID of the author of an anonymous post (multi.anon_uid,
 * PERSON_TAG | the ID), 0 if not known. */
uint32_t anon_post_author(const fileheader_t *fh);
/* Whether the SHM is there and built. */
int      person_shm_ready(void);
/* Another name for the SHM (tests); NULL: PERSON_SHM_NAME. */
void     person_shm_set_name(const char *name);
/* Lets the next lookup map the SHM at once (a forked child). */
void     person_shm_retry(void);
/* Byte size of a person SHM holding capacity accounts. */
static inline size_t
person_shm_size(uint32_t capacity)
{
    uint32_t cap = capacity < 16 ? 16 : capacity;
    uint32_t buckets = 1024;
    while (buckets < cap * 2u)
        buckets <<= 1;
    return sizeof(person_shm_header_t) +
           (size_t)cap * sizeof(person_shm_entry_t) +
           2 * (size_t)buckets * sizeof(uint32_t);
}

/* The writer (person.svc alone, one at a time). */
/* Makes the SHM for capacity accounts, reusing the existing one in-place
 * when its layout and capacity match and it was not left half changed;
 * otherwise retires the old one. */
int      person_shm_make(uint32_t capacity);
/* Puts or updates the entry of e->person_id (a rename moves its name). */
int      person_shm_put(const person_shm_entry_t *e);
int      person_shm_remove(uint32_t person_id);
/* Removes any entry whose person_id bit is not set in seen; returns count. */
int      person_shm_prune(const uint8_t *seen, size_t seen_bytes);
void     person_shm_set_ready(int ready);
/* Retires the SHM (person.svc no longer keeps the accounts). */
void     person_shm_retire(void);

#endif /* INCLUDE_PERSON_SHM_H */
