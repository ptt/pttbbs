/* Tests of utmp_shm.c, on a SHM of its own. */
#include <stdio.h>
#include <string.h>
#include <sys/mman.h>
#include <unistd.h>
#include "cmbbs.h"
#include "utmp_shm.h"

// What libcmbbs needs of a program (util_var.c).
SHM_t *SHM;
boardheader_t *bcache;
time4_t now;
char * const str_reply = "Re: ";
char * const str_forward = "Fw: ";

static int fails;
#define CHECK(c) do { if (!(c)) { fails++; printf("FAIL %s:%d: %s\n", __FILE__, __LINE__, #c); } } while (0)

int
main(void)
{
    char name[64];

    snprintf(name, sizeof(name), "/test_utmp_shm_%d", (int)getpid());
    utmp_shm_set_name(name);
    CHECK(!utmp_shm_ready());
    CHECK(utmp_shm_make() == 0);
    CHECK(UTMP && UTMP->ready && !UTMP->retired);
    CHECK(UTMP->size == sizeof(utmp_shm_t));

    // A session, found by person.
    userinfo_t *u = &UTMP->uinfo[5];
    u->pid = 1234;
    u->person_id = 42;
    strlcpy(u->userid, "tester", sizeof(u->userid));
    add_to_utmp_user(5, 42);
    CHECK(utmp_person(42, 1) == u);
    CHECK(get_utmp_slot(u) == 5);

    // Made again (utmp.svc restarted): reused in-place, session stays.
    utmp_shm_t *old = UTMP;
    UTMP = NULL;
    CHECK(utmp_shm_make() == 0);
    CHECK(!old->retired);
    CHECK(UTMP && UTMP->ready && utmp_person(42, 1) != NULL);
    munmap(old, sizeof(utmp_shm_t));

    // Another layout: made again, the session is gone.
    UTMP->layout ^= 1;
    CHECK(utmp_shm_make() == 0);
    CHECK(UTMP && UTMP->ready && !UTMP->retired && !utmp_person(42, 1));
    add_to_utmp_user(5, 42);

    // Reset (shmctl reset): retired (a session ends) and removed, not made.
    utmp_shm_t *sess = UTMP;
    UTMP = NULL;
    CHECK(attach_utmp_shm() == 0 && UTMP != sess);
    CHECK(utmp_shm_reset() == 1);
    CHECK(sess->retired && !UTMP && !utmp_shm_ready());
    CHECK(utmp_shm_reset() == 0);
    munmap(sess, sizeof(utmp_shm_t));
    CHECK(utmp_shm_make() == 0);
    CHECK(UTMP && UTMP->ready && !UTMP->retired && !utmp_person(42, 1));

    // Retired SHM: a session stays on old, a service maps the new one.
    old = UTMP;
    UTMP->retired = 1;
    UTMP = NULL;
    CHECK(utmp_shm_make() == 0);
    utmp_shm_t *made = UTMP;
    UTMP = old;
    utmp_shm_follow = 0;
    CHECK(utmp_shm_ready() && UTMP == old && utmp_shm_retired());
    utmp_shm_follow = 1;
    munmap(made, sizeof(utmp_shm_t));
    CHECK(utmp_shm_ready() && !utmp_shm_retired());
    CHECK(UTMP->ready && !utmp_person(42, 1));

    shm_unlink(name);
    if (fails)
        return 1;
    puts("OK utmp_shm");
    return 0;
}
