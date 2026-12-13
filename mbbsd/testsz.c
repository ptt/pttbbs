#include <stdio.h>
#include <sys/types.h>
#include "bbs.h"

void
ensure(size_t sz1, size_t sz2, const char *name, const char *reason) {
    if (sz1 == sz2) {
        printf("sizeof(%s): %zu (OK)\n", name, sz1);
        return;
    }
    printf("%s: size unmatch (expected: %zu, actual: %zu).\n",
           name, sz1, sz2);
    if (reason && *reason)
        printf(" *** %s\n", reason);
    exit(1);
}

void
check(size_t sz, const char *name) {
    printf("sizeof(%s): %zu\n", name, sz);
}

#define ENSURE(x, y) ensure(sizeof(x), y, #x, "")
#define ENSURE3(x, y, reason) ensure(sizeof(x), y, #x, reason)
#define CHECK(x) check(sizeof(x), #x)

int main()
{
    // System type length.
    CHECK(size_t);
    CHECK(off_t);
    CHECK(int);
    CHECK(long);
    ENSURE3(time_t, 8, "the code base assumes a 64-bit time_t (Y2038)");

    // Per-site data length
    CHECK(userinfo_t);
    CHECK(msgque_t);
    CHECK(SHM_t);
    CHECK(utmp_shm_t);
    {
        const size_t hp = 2UL * 1024 * 1024;
        size_t pshm = person_shm_size(MAX_USERS);
        size_t p_main = (sizeof(SHM_t) + hp - 1) / hp;
        size_t p_utmp = (sizeof(utmp_shm_t) + hp - 1) / hp;
        size_t p_person = (pshm + hp - 1) / hp;
        size_t steady = p_main + p_utmp + p_person;
        printf("person_shm(MAX_USERS=%d): %zu\n", MAX_USERS, pshm);
        printf("SHM hugepages (2MB): vm.nr_hugepages >= %zu (%zu+%zu+%zu)\n",
               steady, p_main, p_utmp, p_person);
    }

    // Data types that need to be checked.
    ENSURE(time4_t, 4);
    ENSURE(time8_t, 8);
    ENSURE(userec_t, 512);
    ENSURE(fileheader_t, 128);
    assert(offsetof(fileheader_t, downvote) == 26);
    assert(offsetof(fileheader_t, upvote) == 32);
    assert(offsetof(fileheader_t, owner) == 34);
    ENSURE(boardheader_t, 256);
    assert(offsetof(boardheader_t, moderator_notes) == 62);
    ENSURE(user_t, 8);
    ENSURE(fav_board_t, 12);
    ENSURE(fav_type_t, 16);

    assert(FRIEND_ONLINE_SLOT_BITS + FRIEND_ONLINE_UID_BITS + FRIEND_ONLINE_STAT_BITS == 32);
    assert(USHM_SIZE <= (1 << FRIEND_ONLINE_SLOT_BITS));
    assert((ST_FRIEND | ST_SUPER | ST_REJECT) <= (int)FRIEND_ONLINE_STAT_MASK);
    {
        unsigned int packed = FRIEND_ONLINE_PACK(ST_FRIEND | ST_REJECT, MAX_USERS, USHM_SIZE - 1);
        assert(FRIEND_ONLINE_SLOT(packed) == USHM_SIZE - 1);
        assert(FRIEND_ONLINE_RAW_STAT(packed) == (ST_FRIEND | ST_SUPER | ST_REJECT));
        assert(FRIEND_ONLINE_STAT(packed) == (ST_FRIEND | ST_SUPER));
        assert(FRIEND_ONLINE_VALID_UID(packed, MAX_USERS));

        unsigned int packed_rej = FRIEND_ONLINE_PACK(ST_REJECT, MAX_USERS, USHM_SIZE - 1);
        assert(FRIEND_ONLINE_STAT(packed_rej) == ST_REJECT);
    }

    // Y2038 overflow verification test (Year 2040 & Year 2100)
    time4_t t2040 = (time4_t)2208988800U; // 2040-01-01 00:00:00 UTC
    struct tm *tm2040 = localtime4(&t2040);
    if (!tm2040 || tm2040->tm_year != 140) {
        fprintf(stderr, "Y2038 verification failed for Year 2040!\n");
        return 1;
    }
    printf("Y2038 Year 2040 test passed: %s\n", Cdate4(&t2040));

    time4_t t2100 = (time4_t)4102444800U; // 2100-01-01 00:00:00 UTC
    struct tm *tm2100 = localtime4(&t2100);
    if (!tm2100 || tm2100->tm_year != 200) {
        fprintf(stderr, "Y2038 verification failed for Year 2100!\n");
        return 1;
    }
    printf("Y2038 Year 2100 test passed: %s\n", Cdate4(&t2100));

    return 0;
}
