/*
 * digest_to_gem - move the board digests (¬ÝªO¤åºK) into the gem areas.
 *
 * The digest was a list of its own in each board directory: .Names, with a
 * copy (G.*) of each post moderators collected with g, read in its own mode
 * (Tab). It is now the directory GEM_DIGEST_DIR ("DIGEST", titled
 * GEM_DIGEST_TITLE) of the gem area of the board, where g adds posts and Tab
 * enters (gem_digest_add(), include/gem.h). This adds the entries of .Names
 * there in order, named as the posts (M.*), so that what is already there (a
 * run before, or g since) is skipped; run it before the new mbbsd if the old
 * digest should come first.
 *
 * With CONFIG_GEM it writes through gem.svc, which must be running; else into
 * man/, which `gem.ctl import` takes along later.
 *
 * Usage: make digest_to_gem; ./digest_to_gem [-w] [-r] [-v] [-b BBSHOME] [BOARD...]
 *   Dry run unless -w. With -r, the .Names and G.* files of a board are
 *   removed once all its entries are in the gem area.
 */
#define _UTIL_C_
#include "bbs.h"
#include "gem.h"

#include <getopt.h>

static int write_mode, remove_old, verbose;
static int nboards, nadded, nexisting, nmissing, nfailed, nremoved;

static void
usage(const char *prog)
{
    printf("Usage: %s [-w] [-r] [-v] [-b BBSHOME] [BOARD...]\n\n"
           "Adds the entries of the board digests (.Names) to the directory\n"
           "\"" GEM_DIGEST_DIR "\" of the gem areas of the boards (all boards, or\n"
           "those given). Dry run unless -w (--write); -r (--remove) also\n"
           "removes .Names and its G.* files once a board is done.\n", prog);
}

// Moves the digest of board; returns -1 if anything failed.
static int
convert_board(const char *board)
{
    char names[PATHLEN], fpath[PATHLEN];
    fileheader_t *ents = NULL;
    int n, failed = 0, added = 0, existing = 0, missing = 0;

    setbfile(names, board, ".Names");
    if (!dashf(names))
        return 0;
    n = get_num_records(names, sizeof(fileheader_t));
    if (n > 0 && !(ents = calloc(n, sizeof(fileheader_t)))) {
        fprintf(stderr, "Error: out of memory for %s\n", board);
        return -1;
    }
    if (n > 0 && get_fileheaders(names, ents, 1, n) != n) {
        fprintf(stderr, "Error: cannot read %s\n", names);
        free(ents);
        return -1;
    }
    nboards++;

    for (int i = 0; i < n; i++) {
        const fileheader_t *fh = &ents[i];
        if (!fh->filename[0])
            continue;
        setbfile(fpath, board, fh->filename);
        if (!dashf(fpath)) {
            missing++;
            if (verbose)
                printf("  %s: missing %s\n", board, fh->filename);
            continue;
        }
        if (!write_mode) {
            added++;
            continue;
        }
        switch (gem_digest_add(board, fh, fpath, "SYSOP")) {
        case 0:
            added++;
            break;
        case 1:
            existing++;
            break;
        default:
            failed++;
            fprintf(stderr, "Error: %s: cannot add %s: %s\n", board,
                    fh->filename, IS_ENABLED(CONFIG_GEM) ?
                    gem_last_error() : strerror(errno));
            break;
        }
    }
    printf("%s: %d entries, %d %s, %d already there, %d missing, "
           "%d failed\n", board, n, added, write_mode ? "added" : "to add",
           existing, missing, failed);
    nadded += added;
    nexisting += existing;
    nmissing += missing;
    nfailed += failed;

    if (write_mode && remove_old && !failed) {
        for (int i = 0; i < n; i++) {
            if (ents[i].filename[0] != 'G')
                continue;
            setbfile(fpath, board, ents[i].filename);
            unlink(fpath);
        }
        unlink(names);
        nremoved++;
    }
    free(ents);
    return failed ? -1 : 0;
}

int
main(int argc, char **argv)
{
    static struct option opts[] = {
        { "write",   no_argument,       0, 'w' },
        { "remove",  no_argument,       0, 'r' },
        { "verbose", no_argument,       0, 'v' },
        { "bbshome", required_argument, 0, 'b' },
        { "help",    no_argument,       0, 'h' },
        { 0, 0, 0, 0 }
    };
    const char *bbshome = BBSHOME;
    int c;

    while ((c = getopt_long(argc, argv, "wrvb:h", opts, NULL)) != -1) {
        switch (c) {
        case 'w': write_mode = 1; break;
        case 'r': remove_old = 1; break;
        case 'v': verbose++; break;
        case 'b': bbshome = optarg; break;
        case 'h': usage(argv[0]); return 0;
        default: usage(argv[0]); return 1;
        }
    }

    now = time(NULL);
    drop_privileges();
    if (chdir(bbshome) != 0) {
        fprintf(stderr, "Error: cannot chdir to %s: %s\n", bbshome,
                strerror(errno));
        return 1;
    }

    if (optind < argc) {
        for (int i = optind; i < argc; i++)
            convert_board(argv[i]);
    } else {
        boardheader_t bh;
        FILE *fp = fopen(FN_BOARD, "rb");
        if (!fp) {
            fprintf(stderr, "Error: cannot read %s/%s\n", bbshome, FN_BOARD);
            return 1;
        }
        while (fread(&bh, sizeof(bh), 1, fp) == 1) {
            if (!bh.brdname[0] || (bh.brdattr & BRD_SYMBOLIC))
                continue;
            convert_board(bh.brdname);
        }
        fclose(fp);
    }

    printf("%s: %d boards with a digest: %d entries %s, %d already there, "
           "%d missing, %d failed; %d boards' old files removed.\n",
           write_mode ? "Done" : "Dry run", nboards, nadded,
           write_mode ? "added" : "to add", nexisting, nmissing, nfailed,
           nremoved);
    if (write_mode && nadded)
        log_filef("log/digest_to_gem.log",
                  "%s added %d digest entries of %d boards to the gem areas\n",
                  Cdatelite(&now), nadded, nboards);
    return nfailed ? 1 : 0;
}
