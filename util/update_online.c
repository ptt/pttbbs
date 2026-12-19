#define _UTIL_C_
#include "bbs.h"

/* Update user online info: count today in numlogindays for the users who
 * have been online since an earlier day (and so did not log in today). */

static int verbose = 0;

/* The beginning (0:00am) of the day of firstlogin, the base of the days of
 * a user, as in pwcuLoginSave() of mbbsd/passwd.c. */
static time4_t
day_base(time4_t firstlogin)
{
    struct tm tm;

    if (!localtime4_r(&firstlogin, &tm))
        return firstlogin;
    tm.tm_sec = tm.tm_min = tm.tm_hour = 0;
    return time_to_time4(mktime(&tm));
}

typedef struct {
    uint32_t person;
    char userid[IDLEN + 1];
} online_t;

static int
cmp_online(const void *a, const void *b)
{
    uint32_t x = ((const online_t *)a)->person, y = ((const online_t *)b)->person;
    return x < y ? -1 : x > y;
}

void fastcheck()
{
    int i, n = 0;
    static online_t online[USHM_SIZE];
    userec_t urec;
    userinfo_t u;
    time4_t base;

    for (i = 0; i < USHM_SIZE; i++) {
        memcpy(&u, UTMP->uinfo + i, sizeof(u));
        if (!u.userid[0])
            continue;
        if (verbose > 2)
            fprintf(stderr, "scanning: %s (person %u, PID:%d)\n", u.userid, u.person_id, u.pid);
        if (u.mode == DEBUGSLEEPING ||
            (u.userlevel & PERM_VIOLATELAW) ||
            !(u.userlevel & PERM_ACCEPTED) ||
            u.pid <= 0 ||
            kill(u.pid, 0) != 0)
            continue;
        if ((int)u.person_id <= 0)
            continue;
        online[n].person = u.person_id;
        STRLCPY(online[n].userid, u.userid);
        n++;
    }
    // Each person once, however many sessions.
    qsort(online, n, sizeof(*online), cmp_online);

    for (i = 0; i < n; i++) {
        int unum = (int)online[i].person;
        if (i > 0 && online[i - 1].person == online[i].person)
            continue;

        passwd_query(unum, &urec);
        if (strcmp(urec.userid, online[i].userid) != 0) {
            if (verbose)
                fprintf(stderr, "warning: UTMP (%s) does not match PW(%s).\n",
                        online[i].userid, urec.userid);
            continue;
        }
        if (verbose > 1)
            fprintf(stderr, "checking: %s (%s)\n", urec.userid, Cdatelite4(&urec.lastlogin));

        // Count a day once, like logins do (pwcuLoginSave): only if the
        // last login (or update) was on an earlier day. So it doesn't matter
        // when or how many times a day this runs.
        base = day_base(urec.firstlogin);
        if (time4_days_elapsed(now, base) <= time4_days_elapsed(urec.lastlogin, base))
            continue;

        if (verbose)
            fprintf(stderr, "update: %s (%s, %d) ->", urec.userid,
                    Cdatelite4(&urec.lastlogin), urec.numlogindays);
        /* user still online, let's mock it. */
        bof_bbs_adjust_t a = {
            .person.bbs_local_user = bof_bbs_local_user(unum, urec.firstlogin),
            .numlogindays = 1, .set = BOF_BBS_SET_LASTLOGIN,
            .lastlogin = time4_to_time(now) };
        bof_bbs_counters_t c;
        bof_error_t err = bof_bbs_adjust(NULL, &a, &c);
        if (err != BOF_OK) {
            fprintf(stderr, "%s: %s\n", urec.userid, bof_error_name(err));
            continue;
        }
        bof_bbs_counters_into(&c, &urec);
        if (verbose)
            fprintf(stderr, "(%s, %d).\n", Cdatelite4(&urec.lastlogin), urec.numlogindays);
    }
}

int main(int argc GCC_UNUSED, char **argv GCC_UNUSED)
{
    const char *prog = argv[0];
    while (argc > 1) {
        if (strcmp(argv[1], "-v") == 0) {
            verbose++;
            argc--, argv++;
        } else {
            fprintf(stderr, "usage: %s [-v]\n", prog);
            return -1;
        }
    }
    now = time(NULL);
    chdir(BBSHOME);

    attach_SHM();
    require_person_svc();
    require_utmp_shm();
    fastcheck();
    return 0;
}
