/*
 * hide_locked_posts - turn the records of locked posts into hidden ones.
 *
 * mbbsd locked a post (what BoF now calls hiding it) by renaming its
 * record in .DIR to L.<stamp> and its file to X.<stamp> (the oldest locks
 * left the file as L.<stamp>). Records now keep M.<stamp> with FILE_HIDE,
 * and the content stays X.<stamp>; mbbsd reads both, but the L.* records
 * are turned once with this, through BoF (bof_bbs_hide_post()), so that
 * nest.svc follows with CONFIG_NEST.
 *
 * FILE_HIDE (0x0020) was FILE_BID on boards, which nothing sets since
 * bidding went away; records still having it would be taken as hidden. It
 * is cleared from the other records of the lists (nest.svc never imported
 * them, as it skipped that bit).
 *
 * A locked post whose content is nowhere (no X.* or L.* file) is left
 * alone and counted: nest.svc never had it, so it cannot be hidden there;
 * nest.ctl sync-dir --prune-missing drops such records.
 *
 * Run it with the BBS stopped, before the new mbbsd (and nest.svc) serve.
 *
 * Usage: make hide_locked_posts; ./hide_locked_posts [-w] [-v] [-b BBSHOME] [BOARD...]
 *   Dry run unless -w; all boards unless some are given.
 */
#define _UTIL_C_
#include "bbs.h"

#include <getopt.h>

static int write_mode, verbose;
static int nboards, nlocked, nbids, nmissing, nfailed;

static void
usage(const char *prog)
{
    printf("Usage: %s [-w] [-v] [-b BBSHOME] [BOARD...]\n\n"
           "Turns the records of locked posts (L.*) in the .DIR of the boards\n"
           "(all boards, or those given) into M.* with FILE_HIDE, and clears\n"
           "FILE_HIDE (once FILE_BID) from the other records. Dry run unless\n"
           "-w (--write).\n", prog);
}

static void
clear_hide(fileheader_t *fh, const void *ctx GCC_UNUSED)
{
    fh->filemode &= ~FILE_HIDE;
}

// Whether the locked post fh in the board directory of dir has its content
// (X.<stamp>, or L.<stamp> from the oldest locks).
static int
has_content(const char *dir, const fileheader_t *fh)
{
    char name[FNLEN + 1], path[PATHLEN];

    strlcpy(name, fh->filename, sizeof(name));
    for (const char *p = "XLM"; *p; p++) {
        name[0] = *p;
        setdirpath(path, dir, name);
        if (dashf(path))
            return 1;
    }
    return 0;
}

static void
fix_board(const char *board)
{
    char dir[PATHLEN];
    fileheader_t *recs = NULL;
    int n, i, locked = 0, bids = 0, missing = 0, failed = 0;
    bof_actor_t sys = { .name = "system" };

    setbfile(dir, board, FN_DIR);
    n = get_num_records(dir, sizeof(fileheader_t));
    if (n <= 0)
        return;
    if (!(recs = calloc(n, sizeof(*recs))) ||
        (n = get_fileheaders(dir, recs, 1, n)) < 0) {
        fprintf(stderr, "%s: cannot read %s\n", board, dir);
        free(recs);
        nfailed++;
        return;
    }
    for (i = 0; i < n; i++) {
        fileheader_t *fh = &recs[i];
        int legacy = fh->filename[0] == 'L' && fh->filename[1] == '.';

        if (!legacy && !(fh->filemode & FILE_HIDE))
            continue;
        if (legacy && !has_content(dir, fh)) {
            if (verbose)
                printf("  %s: %s locked, without content\n", board,
                       fh->filename);
            missing++;
            continue;
        }
        if (verbose)
            printf("  %s: %s %s\n", board, fh->filename,
                   legacy ? "locked" : "FILE_BID");
        if (legacy)
            locked++;
        else
            bids++;
        if (!write_mode)
            continue;
        if (legacy) {
            bof_bbs_hide_post_t req = {
                .post = { .community = board, .bbs_dir = dir,
                          .bbs_index = i + 1, .bbs_header = fh },
                .hidden = 1,
            };
            bof_error_t err = bof_bbs_hide_post(&sys, &req, NULL);
            if (err != BOF_OK) {
                fprintf(stderr, "%s: cannot hide %s: %s\n", board,
                        fh->filename, bof_error_name(err));
                failed++;
            }
        } else if (bof_files_update_record(dir, i + 1, fh->filename,
                                           clear_hide, NULL, NULL) != 0) {
            fprintf(stderr, "%s: cannot clear %s\n", board, fh->filename);
            failed++;
        }
    }
    free(recs);
    if (locked || bids || missing) {
        nboards++;
        printf("%s: %d locked, %d locked without content, %d FILE_BID\n",
               board, locked, missing, bids);
    }
    nlocked += locked;
    nbids += bids;
    nmissing += missing;
    if (failed)
        nfailed++;
}

int
main(int argc, char **argv)
{
    static struct option opts[] = {
        { "write",   no_argument,       0, 'w' },
        { "verbose", no_argument,       0, 'v' },
        { "bbshome", required_argument, 0, 'b' },
        { "help",    no_argument,       0, 'h' },
        { 0, 0, 0, 0 }
    };
    const char *bbshome = BBSHOME;
    int c;

    while ((c = getopt_long(argc, argv, "wvb:h", opts, NULL)) != -1) {
        switch (c) {
        case 'w': write_mode = 1; break;
        case 'v': verbose++; break;
        case 'b': bbshome = optarg; break;
        case 'h': usage(argv[0]); return 0;
        default: usage(argv[0]); return 1;
        }
    }

    drop_privileges();
    if (chdir(bbshome) != 0) {
        fprintf(stderr, "Error: cannot chdir to %s: %s\n", bbshome,
                strerror(errno));
        return 1;
    }
    attach_SHM();

    if (optind < argc) {
        for (int i = optind; i < argc; i++)
            fix_board(argv[i]);
    } else {
        boardheader_t bh;
        FILE *fp = fopen(FN_BOARD, "rb");
        if (!fp) {
            fprintf(stderr, "Error: cannot read %s/%s\n", bbshome, FN_BOARD);
            return 1;
        }
        while (fread(&bh, sizeof(bh), 1, fp) == 1) {
            if (!bh.brdname[0] || (bh.brdattr & (BRD_SYMBOLIC | BRD_GROUPBOARD)))
                continue;
            fix_board(bh.brdname);
        }
        fclose(fp);
    }

    printf("%s: %d boards: %d locked posts %s, %d without content (left), "
           "%d FILE_BID records %s, %d boards with errors.\n",
           write_mode ? "Done" : "Dry run", nboards, nlocked,
           write_mode ? "hidden" : "to hide", nmissing, nbids,
           write_mode ? "cleared" : "to clear", nfailed);
    return nfailed ? 1 : 0;
}
