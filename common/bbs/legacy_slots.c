/*
 * legacy_slots.c - reads the frozen table of the slots of .PASSWDS
 * (include/legacy_slots.h).
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include <fcntl.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/stat.h>
#include <unistd.h>
#include "cmbbs.h"
#include "legacy_slots.h"

#define LS_MAGIC   "PTTSLOTS"
#define LS_VERSION 1
#define LS_HEADER  16
#define LH_MAGIC   "PTTSLOTH"

static const unsigned char *map;
static size_t map_size;
static int nslots = -1;
// The history: the older holders of slots, (slot, firstlogin, person) by slot.
static const unsigned char *hmap;
static size_t hmap_size;
static size_t nhist;

static uint32_t
le32(const unsigned char *p)
{
    return (uint32_t)p[0] | (uint32_t)p[1] << 8 | (uint32_t)p[2] << 16 |
           (uint32_t)p[3] << 24;
}

// Maps path read-only; NULL if missing or shorter than the header.
static const unsigned char *
map_file(const char *path, size_t *size)
{
    struct stat st;
    void *p = MAP_FAILED;
    int fd;

    if ((fd = open(path, O_RDONLY)) < 0)
        return NULL;
    if (fstat(fd, &st) == 0 && st.st_size >= LS_HEADER)
        p = mmap(NULL, st.st_size, PROT_READ, MAP_SHARED, fd, 0);
    close(fd);
    if (p == MAP_FAILED)
        return NULL;
    *size = st.st_size;
    return p;
}

int
legacy_slots_open(const char *path)
{
    char hpath[PATHLEN];

    legacy_slots_close();
    if (!path)
        path = LEGACY_SLOTS_PATH;
    if (!(map = map_file(path, &map_size)))
        return -1;
    if (memcmp(map, LS_MAGIC, 8) != 0 || le32(map + 8) != LS_VERSION ||
        map_size != LS_HEADER + 8 * (size_t)le32(map + 12)) {
        legacy_slots_close();
        return -1;
    }
    nslots = (int)le32(map + 12);

    // A history that is not one is an error, as in Go; none is fine.
    if (snprintf(hpath, sizeof(hpath), "%s.history", path) >= (int)sizeof(hpath)) {
        legacy_slots_close();
        return -1;
    }
    if ((hmap = map_file(hpath, &hmap_size))) {
        if (memcmp(hmap, LH_MAGIC, 8) != 0 || le32(hmap + 8) != LS_VERSION ||
            hmap_size != LS_HEADER + 12 * (size_t)le32(hmap + 12)) {
            legacy_slots_close();
            return -1;
        }
        nhist = le32(hmap + 12);
    } else if (access(hpath, F_OK) == 0) {
        legacy_slots_close();
        return -1;
    }
    return nslots;
}

void
legacy_slots_close(void)
{
    if (map)
        munmap((void *)map, map_size);
    map = NULL;
    map_size = 0;
    nslots = -1;
    if (hmap)
        munmap((void *)hmap, hmap_size);
    hmap = NULL;
    hmap_size = 0;
    nhist = 0;
}

// History entry i: its slot; *firstlogin and *person.
static uint32_t
hist_entry(size_t i, uint32_t *firstlogin, uint32_t *person)
{
    const unsigned char *e = hmap + LS_HEADER + 12 * i;
    *firstlogin = le32(e + 4);
    *person = le32(e + 8);
    return le32(e);
}

// Index of the first history entry of slot (nhist if none).
static size_t
hist_first(int slot)
{
    size_t lo = 0, hi = nhist;
    uint32_t fl, id;

    while (lo < hi) {
        size_t mid = lo + (hi - lo) / 2;
        if (hist_entry(mid, &fl, &id) < (uint32_t)slot)
            lo = mid + 1;
        else
            hi = mid;
    }
    return lo;
}

// Entry of slot (from 1): its person ID (0: none) and firstlogin.
static uint32_t
slot_entry(int slot, uint32_t *firstlogin)
{
    const unsigned char *e;

    if (!map || slot < 1 || slot > nslots)
        return 0;
    e = map + LS_HEADER + 8 * (size_t)(slot - 1);
    *firstlogin = le32(e + 4);
    return le32(e);
}

uint32_t
legacy_slot_person(int slot, uint32_t firstlogin)
{
    uint32_t fl, id = slot_entry(slot, &fl);

    if (id && (!firstlogin || fl == firstlogin))
        return id;
    if (!firstlogin || slot < 1)
        return 0;
    for (size_t i = hist_first(slot); i < nhist; i++) {
        uint32_t hfl, hid;
        if (hist_entry(i, &hfl, &hid) != (uint32_t)slot)
            break;
        if (hfl == firstlogin && hid)
            return hid;
    }
    return 0;
}

uint32_t
legacy_slot_person_at(int slot, time_t t)
{
    uint32_t fl, id = slot_entry(slot, &fl);

    if (id && time4_to_time((time4_t)fl) > t)
        id = 0;
    if (slot < 1)
        return id;
    // The last made there by then; the history has the older holders.
    for (size_t i = hist_first(slot); i < nhist; i++) {
        uint32_t hfl, hid;
        if (hist_entry(i, &hfl, &hid) != (uint32_t)slot)
            break;
        if (hid && time4_to_time((time4_t)hfl) <= t &&
            (!id || hfl > fl)) {
            id = hid;
            fl = hfl;
        }
    }
    return id;
}
