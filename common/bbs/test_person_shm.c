/* Tests of person_shm.c, on a SHM of its own. */
#include <fcntl.h>
#include <stdio.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/stat.h>
#include <unistd.h>
#include "cmbbs.h"
#include "person_shm.h"

// What libcmbbs needs of a program (util_var.c).
SHM_t *SHM;
boardheader_t *bcache;
time4_t now;
char * const str_reply = "Re: ";
char * const str_forward = "Fw: ";

static int fails;
#define CHECK(c) do { if (!(c)) { fails++; printf("FAIL %s:%d: %s\n", __FILE__, __LINE__, #c); } } while (0)

static person_shm_entry_t
entry(uint32_t id, const char *name)
{
    person_shm_entry_t e = { .person_id = id, .bbs_userlevel = id * 10 };
    strlcpy(e.userid, name, sizeof(e.userid));
    return e;
}

// Empty buckets of the name hash of the SHM name.
static uint32_t
empty_buckets(const char *name)
{
    struct stat st;
    uint32_t n = 0;
    int fd = bbs_shm_open(name, O_RDONLY, 0);
    if (fd < 0)
        return 0;
    if (fstat(fd, &st) < 0) {
        close(fd);
        return 0;
    }
    person_shm_header_t *h = bbs_shm_map(fd, st.st_size, PROT_READ);
    close(fd);
    if (h == MAP_FAILED)
        return 0;
    const uint32_t *hash = (const uint32_t *)((const person_shm_entry_t *)(h + 1) + h->capacity);
    for (uint32_t b = 0; b < h->buckets; b++)
        n += hash[b] == 0;
    munmap(h, st.st_size);
    return n;
}

// The header of the SHM name, mapped read-write (unmap with sz).
static person_shm_header_t *
map_rw(const char *name, size_t *sz)
{
    struct stat st;
    void *p = MAP_FAILED;
    int fd = bbs_shm_open(name, O_RDWR, 0);
    if (fd < 0)
        return NULL;
    if (fstat(fd, &st) == 0)
        p = bbs_shm_map(fd, st.st_size, PROT_READ | PROT_WRITE);
    close(fd);
    *sz = st.st_size;
    return p == MAP_FAILED ? NULL : p;
}

int
main(void)
{
    char name[64];
    person_shm_entry_t e, out;

    snprintf(name, sizeof(name), "/test_person_shm_%d", (int)getpid());
    person_shm_set_name(name);
    CHECK(!person_shm_ready());
    CHECK(person_shm_make(4) == 0);         // made bigger: at least 16
    CHECK(!person_shm_ready());             // not built yet
    for (uint32_t i = 1; i <= 16; i++) {
        char n[16];
        snprintf(n, sizeof(n), "user%02u", i);
        e = entry(i, n);
        CHECK(person_shm_put(&e) == 0);
    }
    e = entry(17, "toomany");
    CHECK(person_shm_put(&e) == -1);        // full
    person_shm_set_ready(1);
    CHECK(person_shm_ready());
    CHECK(person_shm_find_name("USER07", &out) == 7 && out.bbs_userlevel == 70);
    CHECK(person_shm_get(16, &out) == 16 && !strcmp(out.userid, "user16"));
    CHECK(person_shm_find_name("nobody", NULL) == 0);

    // Update, rename, remove, and an entry used again.
    e = entry(7, "renamed");
    e.bbs_userlevel = 7777;
    CHECK(person_shm_put(&e) == 0);
    CHECK(person_shm_find_name("user07", NULL) == 0);
    CHECK(person_shm_find_name("Renamed", &out) == 7 && out.bbs_userlevel == 7777);
    CHECK(person_shm_remove(3) == 0);
    CHECK(person_shm_get(3, NULL) == 0 && person_shm_find_name("user03", NULL) == 0);
    CHECK(person_shm_remove(3) == -1);
    e = entry(17, "newcomer");
    CHECK(person_shm_put(&e) == 0);
    CHECK(person_shm_find_name("newcomer", &out) == 17 && person_shm_get(17, NULL) == 17);
    CHECK(person_shm_find_name("user16", NULL) == 16);

    // Every account once: 1 to 17 but 3.
    {
        uint32_t pos = 0, id, sum = 0, n = 0;
        while ((id = person_shm_next(&pos, &out)) != 0) {
            CHECK(out.person_id == id);
            sum += id;
            n++;
        }
        CHECK(n == 16 && sum == 17 * 18 / 2 - 3);
    }

    // Same capacity: reused in-place, and prune drops stale entries.
    CHECK(person_shm_make(16) == 0);
    CHECK(person_shm_find_name("newcomer", &out) == 17);
    {
        uint8_t seen[4] = { 0 };
        seen[7 >> 3] |= 1u << (7 & 7);
        seen[17 >> 3] |= 1u << (17 & 7);
        CHECK(person_shm_prune(seen, sizeof(seen)) == 14);
        CHECK(person_shm_count() == 2);
        CHECK(person_shm_get(7, NULL) == 7 && person_shm_get(17, NULL) == 17);
        CHECK(person_shm_get(16, NULL) == 0);
    }

    // Different capacity: made again, readers map the new one.
    CHECK(person_shm_make(100) == 0);
    person_shm_set_ready(1);
    CHECK(person_shm_find_name("newcomer", NULL) == 0);
    e = entry(99, "fresh");
    CHECK(person_shm_put(&e) == 0 && person_shm_get(99, NULL) == 99);

    // Deleted buckets are used again: many more puts than buckets.
    {
        int ok = 1;
        for (uint32_t i = 0; i < 5000 && ok; i++) {
            char n[16];
            snprintf(n, sizeof(n), "c%u", i);
            e = entry(1000 + i, n);
            ok = person_shm_put(&e) == 0 && person_shm_remove(1000 + i) == 0;
        }
        CHECK(ok);
        CHECK(person_shm_find_name("fresh", NULL) == 99);
        CHECK(empty_buckets(name) > 1000);  // misses still stop early
    }

    // A writer crashed: odd seq is made even, a dirty SHM made again.
    {
        size_t sz;
        person_shm_header_t *h = map_rw(name, &sz);
        CHECK(h != NULL);
        if (h) {
            person_shm_entry_t *ent = (person_shm_entry_t *)(h + 1);
            for (uint32_t i = 0; i < h->capacity; i++)
                if (ent[i].person_id == 99)
                    ent[i].seq |= 1;
            e = entry(99, "fresh");
            e.bbs_userlevel = 5;
            CHECK(person_shm_put(&e) == 0);
            CHECK(person_shm_get(99, &out) == 99 && out.bbs_userlevel == 5);
            CHECK(!h->dirty);
            h->dirty = 1;
            munmap(h, sz);
        }
        CHECK(person_shm_make(100) == 0);
        person_shm_set_ready(1);
        CHECK(person_shm_get(99, NULL) == 0);
    }

    person_shm_retire();
    CHECK(!person_shm_ready());
    printf(fails ? "FAILED %d\n" : "OK person_shm\n", fails);
    return fails != 0;
}
