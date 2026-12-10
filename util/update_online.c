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

// Whether person is in seen (n sorted); adds it if not.
static int
seen_person(uint32_t *seen, int *n, uint32_t person)
{
    int lo = 0, hi = *n;
    while (lo < hi) {
        int mid = (lo + hi) / 2;
        if (seen[mid] < person)
            lo = mid + 1;
        else
            hi = mid;
    }
    if (lo < *n && seen[lo] == person)
        return 1;
    memmove(seen + lo + 1, seen + lo, sizeof(*seen) * (*n - lo));
    seen[lo] = person;
    (*n)++;
    return 0;
}

void fastcheck()
{
    int i, nseen = 0;
    static uint32_t seen[USHM_SIZE];
    userec_t urec;
    userinfo_t u;
    time4_t base;

    for (i = 0; i < USHM_SIZE; i++) {
        memcpy(&u, SHM->uinfo + i, sizeof(u));
        if (!u.userid[0])
            continue;
        if (verbose > 2)
            fprintf(stderr, "scanning: %s (person %u, PID:%d)\n", u.userid, u.person_id, u.pid);
        if (u.mode == DEBUGSLEEPING ||
            (u.userlevel & PERM_VIOLATELAW) ||
            !(u.userlevel & PERM_LOGINOK) ||
            u.pid <= 0 ||
            kill(u.pid, 0) != 0)
            continue;
        int unum = (int)u.person_id;
        if (unum <= 0 || seen_person(seen, &nseen, u.person_id))
            continue;

        // Found new online user.
        passwd_query(unum, &urec);
        if (strcmp(urec.userid, u.userid) != 0) {
            if (verbose)
                fprintf(stderr, "warning: UTMP (%s) does not match PW(%s).\n",
                        u.userid, urec.userid);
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
    fastcheck();
    return 0;
}
