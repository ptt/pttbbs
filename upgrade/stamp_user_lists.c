/* stamp_user_lists: records in every user list the firstlogin of the
 * account each entry names (see common/bbs/userlist.c), so an entry no
 * longer grants anything to a later account of the same userid.
 *
 * An entry without one is for the account whose firstlogin is not after the
 * time the list was last changed; an account created later, or no account
 * at all, is not who was listed, and the entry is dropped.
 *
 * Run once with the BBS stopped (needs SHM: shmctl init). -n only reports. */
#define _UTIL_C_
#include <getopt.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#include <unistd.h>

#include "bbs.h"

static int opt_dry_run, opt_verbose;
static long n_files, n_changed, n_stamped, n_dropped;

static void
stamp(const char *fpath)
{
    char line[STRLEN], id[IDLEN + 1], out[STRLEN], tmp[PATHLEN];
    const char *desc;
    uint32_t fl, cur;
    struct stat st;
    FILE *fp, *nfp = NULL;
    int changed = 0;

    if (stat(fpath, &st) != 0 || !S_ISREG(st.st_mode) || !(fp = fopen(fpath, "r")))
        return;
    n_files++;
    snprintf(tmp, sizeof(tmp), "%s.stamp.%d", fpath, (int)getpid());
    if (!opt_dry_run && !(nfp = fopen(tmp, "w"))) {
        perror(tmp);
        fclose(fp);
        return;
    }
    while (fgets(line, sizeof(line), fp)) {
        if (!userlist_parse(line, id, sizeof(id), &fl, &desc) || fl) {
            if (nfp)
                fputs(line, nfp);
            continue;
        }
        changed = 1;
        if (get_user_firstlogin(id, &cur) < 1 || (time_t)cur > st.st_mtime) {
            n_dropped++;
            if (opt_verbose)
                printf("%s: drop %s\n", fpath, id);
            continue;
        }
        n_stamped++;
        if (nfp) {
            char d[STRLEN];
            STRLCPY(d, desc);
            d[strcspn(d, "\r\n")] = '\0';
            userlist_format(out, sizeof(out), id, cur, d);
            fprintf(nfp, "%s\n", out);
        }
    }
    fclose(fp);
    if (changed)
        n_changed++;
    if (!nfp)
        return;
    if (fclose(nfp) != 0 || !changed || chmod(tmp, st.st_mode & 07777) != 0 ||
        rename(tmp, fpath) != 0) {
        if (changed)
            perror(fpath);
        unlink(tmp);
    }
}

int
main(int argc, char **argv)
{
    static const char * const home_lists[] = {
        FN_OVERRIDES, FN_REJECT, FN_ALOHAED,
    };
    char fpath[PATHLEN], fn[16];
    int ch, i, j;

    while ((ch = getopt(argc, argv, "nvh")) != -1) {
        switch (ch) {
        case 'n': opt_dry_run = 1; break;
        case 'v': opt_verbose = 1; break;
        default:
            fprintf(stderr, "usage: %s [-n] [-v]\n"
                    "  -n  report only\n  -v  list the dropped entries\n",
                    argv[0]);
            return 1;
        }
    }

    chdir(BBSHOME);
    attach_SHM();

    for (i = 0; i < MAX_USERS; i++) {
        const char *uid = SHM->userid[i];
        struct stat st;
        if (!uid[0])
            continue;
        if (i % 100000 == 0)
            fprintf(stderr, "%d/%d users\r", i, MAX_USERS);
        sethomepath(fpath, uid);
        if (stat(fpath, &st) != 0 || !S_ISDIR(st.st_mode))
            continue;
        for (j = 0; j < (int)ARRAY_SIZE(home_lists); j++) {
            sethomefile(fpath, uid, home_lists[j]);
            stamp(fpath);
        }
        for (j = 0; j < MAX_SPECIAL_LIST; j++) {
            snprintf(fn, sizeof(fn), "list.%d", j);
            sethomefile(fpath, uid, fn);
            stamp(fpath);
        }
    }
    for (i = 0; i < MAX_BOARD; i++) {
        const char *brd = bcache[i].brdname;
        if (!brd[0])
            continue;
        setbfile(fpath, brd, FN_VISABLE);
        stamp(fpath);
        setbfile(fpath, brd, FN_POLL_VOTERS);
        stamp(fpath);
    }

    printf("%s%ld lists, %ld changed: %ld entries stamped, %ld dropped\n",
           opt_dry_run ? "(dry run) " : "", n_files, n_changed, n_stamped,
           n_dropped);
    return 0;
}
