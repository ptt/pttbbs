/*
 * hide_locked_posts - turn the records of locked posts into hidden ones.
 *
 * mbbsd locked a post (what BoF now calls hiding it) by renaming its
 * record in .DIR to L.<stamp> and its file to X.<stamp> (the oldest locks
 * left the file as L.<stamp>; BoF of early 2026 kept M.<stamp> with
 * FILE_HIDE and the file as X.<stamp>). BoF now keeps M.<stamp> with
 * FILE_HIDE, the content in the time capsule (or nest.svc's history) and a
 * placeholder in the file. These older locks are converted once with this,
 * through BoF (bof_bbs_hide_post()), so that nest.svc follows with
 * CONFIG_NEST; posts hidden as BoF does now are left alone.
 *
 * FILE_HIDE (0x0020) was FILE_BID on boards, which nothing sets since
 * bidding went away; records still having it would be taken as hidden. It
 * is cleared from the other records of the lists, through BoF too, so that
 * nest.svc shows them if it imported them as hidden meanwhile.
 *
 * A locked post whose content is nowhere (no X.* or L.* file, and with
 * CONFIG_NEST not in nest.svc either) is counted apart. With the files
 * backend it is hidden all the same (nothing else keeps it), or purged with
 * -x; with CONFIG_NEST it is left alone, as nest.svc never had it, for
 * nest.ctl sync-dir --prune-missing.
 *
 * Run it with the BBS stopped, before the new mbbsd (and nest.svc) serve.
 * With -k (--keep-locked) it only clears FILE_BID and purges the locked
 * posts without content, leaving the other L.* records as the old mbbsd
 * keeps them: a first pass before the new mbbsd (with the new nest.svc).
 *
 * Usage: make hide_locked_posts; ./hide_locked_posts [-w] [-x] [-k] [-v] [-b BBSHOME] [BOARD...]
 *   Dry run unless -w; all boards unless some are given.
 */
#define _UTIL_C_
#include "bbs.h"

#include <getopt.h>

static int write_mode, drop_missing, keep_locked, verbose;
static int nboards, nlocked, nbids, nmissing, nfailed;

static void
usage(const char *prog)
{
    printf("Usage: %s [-w] [-x] [-k] [-v] [-b BBSHOME] [BOARD...]\n\n"
           "Turns the records of locked posts (L.*) in the .DIR of the boards\n"
           "(all boards, or those given) into M.* with FILE_HIDE, and clears\n"
           "FILE_HIDE (once FILE_BID) from the other records. Dry run unless\n"
           "-w (--write). Locked posts without content are hidden too with the\n"
           "files backend, or purged with -x (--drop-missing); with CONFIG_NEST\n"
           "they are left for nest.ctl sync-dir --prune-missing. -k\n"
           "(--keep-locked) only clears FILE_BID and purges the locked posts\n"
           "without content, for a first pass before the new mbbsd.\n", prog);
}

// Whether nest.svc has the post fh (at index of dir), with CONFIG_NEST.
static int
in_nest(const char *board, const char *dir, int index, const fileheader_t *fh)
{
    bof_post_ref_t ref = {
        .community = board, .bbs_dir = dir, .bbs_index = index,
        .bbs_header = fh,
    };
    bof_post_id_t id;

    return BOF_FILES_ARE_CACHE && bof_bbs_get_post_id(&ref, &id) == BOF_OK;
}

// Whether the locked post fh (at index of dir) has its content: X.<stamp>
// (or L.<stamp> from the oldest locks), or with CONFIG_NEST the post in
// nest.svc, whose files are only its cache.
static int
has_content(const char *board, const char *dir, int index,
            const fileheader_t *fh)
{
    char name[FNLEN + 1], path[PATHLEN];

    strlcpy(name, fh->filename, sizeof(name));
    for (const char *p = "XLM"; *p; p++) {
        name[0] = *p;
        setdirpath(path, dir, name);
        if (dashf(path))
            return 1;
    }
    return in_nest(board, dir, index, fh);
}

// Whether an older lock left the content of the M.* record fh as X.* or
// L.* (BoF of early 2026 kept M.* with FILE_HIDE and the file as X.*).
static int
has_locked_file(const char *dir, const fileheader_t *fh)
{
    char name[FNLEN + 1], path[PATHLEN];

    strlcpy(name, fh->filename, sizeof(name));
    for (const char *p = "XL"; *p; p++) {
        name[0] = *p;
        setdirpath(path, dir, name);
        if (dashf(path))
            return 1;
    }
    return 0;
}

// Whether the file of fh is what BoF leaves of a hidden post now.
static int
is_placeholder(const char *dir, const fileheader_t *fh)
{
    char path[PATHLEN], tmp[PATHLEN], a[4096], b[4096];
    FILE *fa, *fb;
    size_t na, nb;
    int same = 0;

    setdirpath(path, dir, fh->filename);
    snprintf(tmp, sizeof(tmp), "tmp/hide_locked_posts.%d", (int)getpid());
    if (dashf(path) && bof_files_write_hidden(path, tmp) == 0 &&
        dashs(path) == dashs(tmp) && (fa = fopen(path, "r"))) {
        if ((fb = fopen(tmp, "r"))) {
            do {
                na = fread(a, 1, sizeof(a), fa);
                nb = fread(b, 1, sizeof(b), fb);
                same = na == nb && memcmp(a, b, na) == 0;
            } while (same && na > 0);
            fclose(fb);
        }
        fclose(fa);
    }
    unlink(tmp);
    return same;
}

static void
clear_hide(fileheader_t *fh, const void *ctx GCC_UNUSED)
{
    fh->filemode &= ~FILE_HIDE;
}

static int
cmp_name(const void *a, const void *b)
{
    return strncmp((const char *)a, (const char *)b, FNSIZE);
}

// The records without content to purge (-x), by name (sorted).
typedef struct {
    char (*names)[FNSIZE];
    int n;
} purge_set_t;

static int
purge_selected(const fileheader_t *fh, int index GCC_UNUSED, void *ctx)
{
    const purge_set_t *set = ctx;
    char name[FNSIZE];

    strlcpy(name, fh->filename, sizeof(name));
    return bsearch(name, set->names, set->n, FNSIZE, cmp_name) != NULL;
}

static void
fix_board(const char *board)
{
    char dir[PATHLEN];
    fileheader_t *recs = NULL;
    int n, i, locked = 0, bids = 0, missing = 0, failed = 0;
    bof_actor_t sys = { .name = "system" };
    purge_set_t purge = { 0 };

    setbfile(dir, board, FN_DIR);
    n = get_num_records(dir, sizeof(fileheader_t));
    if (n <= 0)
        return;
    if (!(recs = calloc(n, sizeof(*recs))) ||
        !(purge.names = calloc(n, FNSIZE)) ||
        (n = get_fileheaders(dir, recs, 1, n)) < 0) {
        fprintf(stderr, "%s: cannot read %s\n", board, dir);
        free(recs);
        free(purge.names);
        nfailed++;
        return;
    }
    for (i = 0; i < n; i++) {
        fileheader_t *fh = &recs[i];
        int hide = fh->filemode & FILE_HIDE;
        int legacy = (fh->filename[0] == 'L' && fh->filename[1] == '.') ||
                     (hide && fh->filename[0] == 'M' &&
                      has_locked_file(dir, fh));
        int content;

        if (!legacy && !hide)
            continue;
        // Hidden as BoF does now: the placeholder, and the content kept.
        if (!legacy && fh->filename[0] == 'M' && is_placeholder(dir, fh))
            continue;
        content = legacy && has_content(board, dir, i + 1, fh);
        if (verbose)
            printf("  %s: %s %s %-*.*s %.*s\n", board, fh->filename,
                   !legacy ? "FILE_BID" :
                   content ? "locked" :
                   drop_missing ? "no content, purge" : "no content",
                   IDLEN, (int)sizeof(fh->owner), fh->owner,
                   (int)sizeof(fh->title), fh->title);
        if (!legacy) {
            bids++;
        } else if (content) {
            locked++;
            if (keep_locked)
                continue;
        } else {
            missing++;
            if (drop_missing) {
                strlcpy(purge.names[purge.n++], fh->filename, FNSIZE);
                continue;
            }
            // nest.svc never had it: left for sync-dir --prune-missing.
            // The files backend keeps nothing else, so it is hidden too.
            if (BOF_FILES_ARE_CACHE)
                continue;
        }
        if (!write_mode)
            continue;
        // FILE_BID: only the bit goes, unless nest.svc took the post as
        // hidden (then it shows it). Showing it in the files would pop the
        // last revision of an edited post.
        if (!legacy && (fh->filename[0] != 'M' ||
                        !in_nest(board, dir, i + 1, fh))) {
            if (bof_files_update_record(dir, i + 1, fh->filename, clear_hide,
                                        NULL, NULL) != 0) {
                fprintf(stderr, "%s: cannot clear %s\n", board, fh->filename);
                failed++;
            }
            continue;
        }
        // Hidden (an older lock), or shown in nest.svc.
        bof_bbs_hide_post_t req = {
            .post = { .community = board, .bbs_dir = dir,
                      .bbs_index = i + 1, .bbs_header = fh },
            .hidden = legacy,
        };
        bof_error_t err = bof_bbs_hide_post(&sys, &req, NULL);
        if (err != BOF_OK) {
            fprintf(stderr, "%s: cannot %s %s: %s\n", board,
                    legacy ? "hide" : "clear", fh->filename,
                    bof_error_name(err));
            failed++;
        }
    }
    // Purged at once, after the records above changed in place.
    if (write_mode && purge.n > 0) {
        bof_purge_posts_t req = {
            .community = board, .bbs_dir = dir,
            .bbs_selected = purge_selected, .bbs_ctx = &purge,
            .reason = "hide_locked_posts", .bbs_hidden_too = 1,
        };
        int purged = 0;

        qsort(purge.names, purge.n, FNSIZE, cmp_name);
        bof_error_t err = bof_purge_posts(&sys, &req, &purged);
        if (err != BOF_OK || purged != purge.n) {
            fprintf(stderr, "%s: purged %d of %d without content: %s\n",
                    board, purged, purge.n, bof_error_name(err));
            failed++;
        }
    }
    free(purge.names);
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
        { "drop-missing", no_argument,  0, 'x' },
        { "keep-locked", no_argument,   0, 'k' },
        { "verbose", no_argument,       0, 'v' },
        { "bbshome", required_argument, 0, 'b' },
        { "help",    no_argument,       0, 'h' },
        { 0, 0, 0, 0 }
    };
    const char *bbshome = BBSHOME;
    int c;

    while ((c = getopt_long(argc, argv, "wxkvb:h", opts, NULL)) != -1) {
        switch (c) {
        case 'w': write_mode = 1; break;
        case 'x': drop_missing = 1; break;
        case 'k': keep_locked = drop_missing = 1; break;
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

    printf("%s: %d boards: %d locked posts %s, %d without content %s, "
           "%d FILE_BID records %s, %d boards with errors.\n",
           write_mode ? "Done" : "Dry run", nboards, nlocked,
           keep_locked ? "kept as L.*" : write_mode ? "hidden" : "to hide",
           nmissing,
           drop_missing ? (write_mode ? "purged" : "to purge") :
           BOF_FILES_ARE_CACHE ? "(left)" :
           (write_mode ? "hidden" : "to hide"),
           nbids, write_mode ? "cleared" : "to clear", nfailed);
    return nfailed ? 1 : 0;
}
