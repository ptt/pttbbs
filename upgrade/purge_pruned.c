/*
 * purge_pruned - clean up after the accounts the upgrade left out.
 *
 * person.svc does not import the accounts it prunes on its first start
 * (db/person.db/legacy_slots.pruned, "slot userid reason" lines), so their
 * IDs and emails are free; their homes and what the services keep of them
 * stay until this runs. Each home moves to purged/home/<userid>.pruned and
 * goes through bof_purge_person() as a deleted account's (mail folder
 * and mails written there, read marks dropped). A name taken again since
 * is skipped: its registration cleaned up already.
 *
 * Run with the site up (the services and the person SHM are needed); it
 * may take hours, and -s resumes at a line. Dry run unless -w.
 *
 * Usage: make purge_pruned; ./purge_pruned [-w] [-v] [-s LINE] [-b BBSHOME] [list]
 */
#define _UTIL_C_
#include "bbs.h"

#include <getopt.h>

static void
usage(const char *prog)
{
    printf("Usage: %s [-w] [-v] [-s LINE] [-b BBSHOME] [list]\n\n"
           "Moves the homes of the accounts person.svc left out at the\n"
           "upgrade (list: db/person.db/legacy_slots.pruned) to purged/home\n"
           "and drops what the services keep of them. Dry run unless -w;\n"
           "-s starts at LINE (to resume).\n", prog);
}

static int
purge_one(const char *userid, int write_mode, int verbose)
{
    char home[PATHLEN], dst[PATHLEN], name[IDLEN + 16];

    sethomepath(home, userid);
    snprintf(name, sizeof(name), "%s.pruned", userid);
    purged_path(dst, sizeof(dst), DIR_PURGED_HOME, name);
    if (dashd(dst)) {
        snprintf(name, sizeof(name), "%s.pruned.%u", userid, (unsigned)now);
        purged_path(dst, sizeof(dst), DIR_PURGED_HOME, name);
    }
    if (verbose)
        printf("%s %s -> %s\n", write_mode ? "purge" : "would purge", home, dst);
    if (!write_mode)
        return 0;
    if (dashd(home) ? Rename(home, dst) != 0 : Mkdir(dst) != 0) {
        fprintf(stderr, "Error: %s: cannot move to %s: %s\n", userid, dst,
                strerror(errno));
        return -1;
    }
    bof_purge_person_t req = { .name = userid, .bbs_home = dst };
    if (bof_purge_person(NULL, &req) != BOF_OK) {
        fprintf(stderr, "Error: %s: services (see usies)\n", userid);
        return -1;
    }
    return 0;
}

int
main(int argc, char **argv)
{
    static struct option opts[] = {
        { "write",   no_argument,       0, 'w' },
        { "verbose", no_argument,       0, 'v' },
        { "start",   required_argument, 0, 's' },
        { "bbshome", required_argument, 0, 'b' },
        { "help",    no_argument,       0, 'h' },
        { 0, 0, 0, 0 }
    };
    const char *bbshome = BBSHOME, *list = "db/person.db/legacy_slots.pruned";
    int write_mode = 0, verbose = 0, c;
    long start = 1, line = 0, done = 0, taken = 0, bad = 0, failed = 0;
    char buf[256];
    FILE *fp;

    while ((c = getopt_long(argc, argv, "wvs:b:h", opts, NULL)) != -1) {
        switch (c) {
        case 'w': write_mode = 1; break;
        case 'v': verbose++; break;
        case 's': start = atol(optarg); break;
        case 'b': bbshome = optarg; break;
        case 'h': usage(argv[0]); return 0;
        default: usage(argv[0]); return 1;
        }
    }
    if (optind < argc)
        list = argv[optind];

    now = time(NULL);
    drop_privileges();
    if (chdir(bbshome) != 0) {
        fprintf(stderr, "Error: cannot chdir to %s: %s\n", bbshome,
                strerror(errno));
        return 1;
    }
    if (!attach_check_SHM()) {
        fprintf(stderr, "Error: unable to attach the shared memory of the "
                "BBS (is it set up?)\n");
        return 1;
    }
    require_person_svc();
    if (!(fp = fopen(list, "r"))) {
        fprintf(stderr, "Error: %s: %s\n", list, strerror(errno));
        return 1;
    }
    while (fgets(buf, sizeof(buf), fp)) {
        char userid[IDLEN + 2];

        if (++line < start)
            continue;
        if (sscanf(buf, "%*d %13s", userid) != 1 || !is_validuserid(userid)) {
            bad++;
            continue;
        }
        // Not found only means gone while the person SHM is built.
        if (!person_shm_ready()) {
            fprintf(stderr, "Error: person SHM not ready: stopped at line %ld\n", line);
            failed++;
            break;
        }
        if (searchuser(userid, NULL)) {
            taken++;
            continue;
        }
        int state = PERSON_STATE_NONE;
        if (person_svc_account_state(0, userid, &state, NULL, NULL) != 0) {
            failed++;
            continue;
        }
        if (state == PERSON_STATE_ACTIVE || state == PERSON_STATE_REMOVED) {
            taken++;
            continue;
        }
        if (purge_one(userid, write_mode, verbose) == 0)
            done++;
        else
            failed++;
        if (line % 10000 == 0)
            fprintf(stderr, "line %ld\n", line);
    }
    fclose(fp);

    printf("%s: %ld lines, %ld %s, %ld taken again, %ld bad, %ld failed.\n",
           write_mode ? "Done" : "Dry run", line, done,
           write_mode ? "purged" : "to purge", taken, bad, failed);
    return failed ? 1 : 0;
}
