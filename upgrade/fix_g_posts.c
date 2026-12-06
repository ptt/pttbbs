/*
 * fix_g_posts - turn the G.* records of the board lists into posts (M.*).
 *
 * G.* were the copies of the old board digest (.Names): g copied a post
 * there and the post itself stayed M.* in .DIR. Some .DIR have G.* records
 * all the same (util/buildir took every M, D, S, G and H file of a board
 * directory, and the digest copies were there), standing for posts whose
 * M.* is long gone. digest_to_gem -r then removed the G.* files with the
 * old digest, and those posts went missing; their copies are in the gem
 * area now (the directory "DIGEST", named M.*).
 *
 * For each G.* record of the .DIR of a board, this takes the content (the
 * G.* file if still there, else the post as BoF gives it, nest.svc with
 * CONFIG_NEST, else the copy in the digest of the gem area), and puts it
 * back as a post named M.*, with the same record (author, date, title,
 * modes, money). The time in the name is kept if it is between those of the
 * records before and after it; else it becomes the middle of the two, so
 * that the list stays in the order of time (AIDs are found by it, and
 * nest.svc lists by it). The G.* record is purged (through BoF, so nest.svc
 * takes it down too) and the M.* record put back in its place, in the order
 * of time (bof_files_put_back_record()); nest.svc imports the post from its
 * file.
 *
 * A G.* whose M.* (the same name otherwise) is in the list already is a
 * duplicate: it is left alone, or purged with -d. A G.* whose content is
 * nowhere is left alone, or purged with -x.
 *
 * The posts get new AIDs (M.* rather than G.*, and a new time if it was
 * wrong); the old #AID of a G.* is still found in the digest.
 *
 * It writes through BoF, and reads the gem area through gem.svc, which must
 * be running.
 *
 * Usage: make fix_g_posts; ./fix_g_posts [-w] [-d] [-x] [-v] [-b BBSHOME] [BOARD...]
 *   Dry run unless -w; all boards unless some are given.
 */
#define _UTIL_C_
#include "bbs.h"
#include "gem.h"

#include <getopt.h>

static int write_mode, drop_dups, drop_missing, verbose;
static int nboards, nfixed, nretimed, ndups, nmissing, nfailed;

typedef struct {
    int index;                  /* 1-based, in the .DIR read */
    fileheader_t old;           /* the G.* record */
    char newname[FNSIZE];        /* M.*, or "" for a duplicate */
    time4_t stamp;              /* the time in newname */
} plan_t;

static void
usage(const char *prog)
{
    printf("Usage: %s [-w] [-d] [-x] [-v] [-b BBSHOME] [BOARD...]\n\n"
           "Turns the G.* records of the .DIR of the boards (all boards, or\n"
           "those given) into posts named M.*, from the G.* file, the backend\n"
           "or the copy in the digest of the gem area (\"" GEM_DIGEST_DIR "\"),\n"
           "with the time in the name fixed to be between the records around\n"
           "it. Dry run unless -w (--write); -d (--drop-duplicates) purges the\n"
           "G.* records whose M.* is in the list already; -x (--drop-missing)\n"
           "purges those whose content is nowhere.\n", prog);
}

static int
is_g(const fileheader_t *fh)
{
    return fh->filename[0] == 'G' && fh->filename[1] == '.';
}

static int
cmp_name(const void *a, const void *b)
{
    return strncmp((const char *)a, (const char *)b, FNSIZE);
}

// The names of the list (sorted, FNSIZE each), to tell which are taken.
typedef struct {
    char (*names)[FNSIZE];
    int n, cap;
} nameset_t;

static int
nameset_add(nameset_t *s, const char *name)
{
    if (s->n == s->cap) {
        int cap = s->cap ? s->cap * 2 : 1024;
        char (*more)[FNSIZE] = realloc(s->names, cap * sizeof(*more));
        if (!more)
            return -1;
        s->names = more;
        s->cap = cap;
    }
    strlcpy(s->names[s->n++], name, FNSIZE);
    return 0;
}

static int
nameset_has(const nameset_t *s, const char *name)
{
    char key[FNSIZE];
    strlcpy(key, name, sizeof(key));
    return s->n && bsearch(key, s->names, s->n, FNSIZE, cmp_name) != NULL;
}

// Whether name (M.*) is free: not in the list, not planned, and none of
// its files (M.*, or L.* and X.* of a locked post) in the board directory.
static int
name_free(const char *board, const nameset_t *taken, const plan_t *plans,
          int nplans, const char *name)
{
    char fpath[PATHLEN], alt[FNSIZE];

    if (nameset_has(taken, name))
        return 0;
    for (int i = 0; i < nplans; i++)
        if (!strcmp(plans[i].newname, name))
            return 0;
    strlcpy(alt, name, sizeof(alt));
    for (const char *p = "MLX"; *p; p++) {
        alt[0] = *p;
        if (alt[0] != 'M' && nameset_has(taken, alt))
            return 0;
        setbfile(fpath, board, alt);
        if (dashf(fpath))
            return 0;
    }
    return 1;
}

// The time of the nearest record before (dir -1) or after (+1) index i
// (0-based) that has one; G.* records after it are skipped, as they may be
// wrong too (those before are planned already: their new time is taken).
static time4_t
neighbor_stamp(const fileheader_t *ents, int n, int i, int dir,
               const plan_t *plans, int nplans)
{
    for (int j = i + dir; j >= 0 && j < n; j += dir) {
        const fileheader_t *fh = &ents[j];
        if (!fh->filename[0])
            continue;
        if (is_g(fh)) {
            if (dir > 0)
                continue;
            for (int k = nplans - 1; k >= 0; k--)
                if (plans[k].index == j + 1 && plans[k].newname[0])
                    return plans[k].stamp;
            continue;
        }
        time4_t ts = get_fhdr_stamp_ts(fh->filename);
        if (ts)
            return ts;
    }
    return 0;
}

// The time a G.* record should have: its own if it is between prev and next
// (either may be 0, unknown), else the middle of the two.
static time4_t
fixed_stamp(time4_t ts, time4_t prev, time4_t next)
{
    if ((!prev || !time4_lt(ts, prev)) && (!next || !time4_gt(ts, next)))
        return ts;
    if (prev && next)
        return (time4_t)(((uint64_t)(uint32_t)prev + (uint32_t)next) / 2);
    return prev ? prev + 1 : next - 1;
}

// Writes the content of the post of the G.* record p into tmp; returns
// where it came from, or NULL. In a dry run, only tells where it would.
static const char *
fetch_content(const char *board, const char *dir, const plan_t *p,
              const char *tmp)
{
    char fpath[PATHLEN], root[GEM_ROOT_SIZE], name[FNSIZE];
    bof_post_ref_t ref = {
        .community = board, .bbs_dir = dir,
        .bbs_index = p->index, .bbs_header = &p->old,
    };

    setbfile(fpath, board, p->old.filename);
    if (dashs(fpath) > 0)
        return (!write_mode || Copy(fpath, tmp) == 0) ? "file" : NULL;

    if (BOF_FILES_ARE_CACHE) {
        bof_post_id_t id;
        // Without writing the file in a dry run: the ID is enough.
        if (!write_mode ? bof_bbs_get_post_id(&ref, &id) == BOF_OK :
            bof_bbs_get_post_file(&ref, fpath, sizeof(fpath)) == BOF_OK &&
            dashs(fpath) > 0 && Copy(fpath, tmp) == 0)
            return "backend";
    }

    // The digest names it as the post (M.*, see gem_digest_add()).
    snprintf(root, sizeof(root), "board:%s", board);
    strlcpy(name, p->old.filename, sizeof(name));
    name[0] = 'M';
    for (int i = 0; i < 2; i++, name[0] = 'G') {
        int idx = gem_digest_find(board, name);
        if (idx < 0)
            continue;
        if (!write_mode)
            return "digest";
        if (gem_get_to_file(root, GEM_DIGEST_DIR, idx, name, tmp) == 0 &&
            dashs(tmp) > 0)
            return "digest";
    }
    return NULL;
}

typedef struct {
    const char *name;
} purge_ctx_t;

static int
purge_selected(const fileheader_t *fh, int index GCC_UNUSED, void *ctx)
{
    const purge_ctx_t *c = ctx;
    return strncmp(fh->filename, c->name, FNSIZE) == 0;
}

// Purges the G.* record named name through BoF (nest.svc takes it down).
static int
purge_g(const char *board, const char *dir, const char *name)
{
    char fpath[PATHLEN];
    bof_actor_t sys = { .name = "system" };
    purge_ctx_t ctx = { .name = name };
    bof_purge_posts_t req = {
        .community = board, .bbs_dir = dir,
        .bbs_selected = purge_selected, .bbs_ctx = &ctx,
        .reason = "fix_g_posts",
    };
    int n = 0;

    // Its file first, so that nest.svc does not import it only to take it
    // down (it has the post already, or never will).
    setbfile(fpath, board, name);
    unlink(fpath);
    if (bof_purge_posts(&sys, &req, &n) != BOF_OK || n != 1)
        return -1;
    return 0;
}

// The 1-based index of the record named name in dir (into *out), or 0. A
// scan, not search_dir_by_filename(): the list may be out of the order of
// time, which its search by AID needs.
static int
find_record(const char *dir, const char *name, fileheader_t *out)
{
    fileheader_t fh;
    int fd, i, found = 0;

    if ((fd = open(dir, O_RDONLY)) < 0)
        return 0;
    for (i = 1; read_fileheader(fd, &fh) == 1; i++) {
        if (strncmp(fh.filename, name, FNSIZE) == 0) {
            *out = fh;
            found = i;
            break;
        }
    }
    close(fd);
    return found;
}

// Tells of the posts put back (plans) that are out of the order of time
// with the records around them: the list was out of order there already.
static void
check_order(const char *board, const char *dir, const plan_t *plans,
            int nplans)
{
    fileheader_t fh;
    time4_t prev = 0;
    char last[FNSIZE] = "";
    int fd;

    if ((fd = open(dir, O_RDONLY)) < 0)
        return;
    while (read_fileheader(fd, &fh) == 1) {
        time4_t ts = get_fhdr_stamp_ts(fh.filename);
        if (!fh.filename[0] || !ts)
            continue;
        // The one put back just before: not later than this one.
        if (last[0] && time4_lt(ts, prev))
            printf("  %s: %s is later than the next record %s\n", board,
                   last, fh.filename);
        last[0] = '\0';
        for (int i = 0; i < nplans; i++) {
            if (strcmp(plans[i].newname, fh.filename) != 0)
                continue;
            if (prev && time4_lt(ts, prev))
                printf("  %s: %s is earlier than the record before it\n",
                       board, fh.filename);
            strlcpy(last, fh.filename, sizeof(last));
            break;
        }
        prev = ts;
    }
    close(fd);
}

// Puts the post of plan p back as p->newname, its content in tmp.
static int
apply_plan(const char *board, const char *dir, const plan_t *p,
           const char *tmp)
{
    char fpath[PATHLEN];
    fileheader_t rec = p->old;
    int idx;

    setbfile(fpath, board, p->newname);
    if (dashf(fpath) || Copy(tmp, fpath) != 0) {
        fprintf(stderr, "Error: %s: cannot write %s\n", board, p->newname);
        return -1;
    }
    if (purge_g(board, dir, p->old.filename) != 0) {
        fprintf(stderr, "Error: %s: cannot purge %s; %s left as a file\n",
                board, p->old.filename, p->newname);
        unlink(fpath);
        return -1;
    }
    strlcpy(rec.filename, p->newname, sizeof(rec.filename));
    if (bof_files_put_back_record(dir, &rec) != 0) {
        fprintf(stderr, "Error: %s: %s purged but its record %s could not "
                "be added; the file is there, run nest.ctl sync-dir %s "
                "--add-missing (or buildir) to list it\n",
                board, p->old.filename, p->newname, board);
        return -1;
    }
    if ((idx = find_record(dir, p->newname, &rec)) <= 0) {
        fprintf(stderr, "Error: %s: %s is not in the list after it was "
                "added\n", board, p->newname);
        return -1;
    }
    if (BOF_FILES_ARE_CACHE) {
        // nest.svc imports the post from its file when it is first asked.
        bof_post_ref_t ref = {
            .community = board, .bbs_dir = dir,
            .bbs_index = idx, .bbs_header = &rec,
        };
        bof_post_id_t id;
        if (bof_bbs_get_post_id(&ref, &id) != BOF_OK)
            fprintf(stderr, "Warning: %s: the backend did not import %s; "
                    "run nest.ctl sync-dir %s --rebuild\n",
                    board, p->newname, board);
    }
    log_filef("log/fix_g_posts.log", "%s: %s -> %s\n",
              board, p->old.filename, p->newname);
    return 0;
}

// Fixes the G.* records of board; returns -1 if anything failed.
static int
fix_board(const char *board)
{
    char dir[PATHLEN], tmp[PATHLEN];
    fileheader_t *ents = NULL;
    plan_t *plans = NULL;
    nameset_t taken = { 0 };
    int n, nplans = 0, failed = 0, fixed = 0, retimed = 0, dups = 0;
    int missing = 0;

    setbfile(dir, board, FN_DIR);
    if ((n = get_num_records(dir, sizeof(fileheader_t))) <= 0)
        return 0;
    if (!(ents = calloc(n, sizeof(fileheader_t))) ||
        !(plans = calloc(n, sizeof(plan_t)))) {
        fprintf(stderr, "Error: out of memory for %s\n", board);
        free(ents);
        return -1;
    }
    if (get_fileheaders(dir, ents, 1, n) != n) {
        fprintf(stderr, "Error: cannot read %s\n", dir);
        free(ents);
        free(plans);
        return -1;
    }

    for (int i = 0; i < n; i++) {
        if (ents[i].filename[0] && nameset_add(&taken, ents[i].filename) < 0) {
            fprintf(stderr, "Error: out of memory for %s\n", board);
            failed = 1;
            break;
        }
    }
    qsort(taken.names, taken.n, FNSIZE, cmp_name);

    for (int i = 0; !failed && i < n; i++) {
        plan_t *p = &plans[nplans];
        char name[FNSIZE];
        time4_t ts, prev, next;
        unsigned int hex;

        if (!is_g(&ents[i]))
            continue;
        p->index = i + 1;
        p->old = ents[i];
        // A tombstone: nothing to put back.
        if (ents[i].owner[0] == '-') {
            if (verbose)
                printf("  %s: %s is a deleted record; skipped\n", board,
                       ents[i].filename);
            continue;
        }
        strlcpy(name, ents[i].filename, sizeof(name));
        name[0] = 'M';
        if (nameset_has(&taken, name)) {
            printf("  %s: %s duplicates %s%s\n", board, ents[i].filename,
                   name, drop_dups ? ", to purge" : "; left alone (-d)");
            dups++;
            if (drop_dups)
                nplans++;
            continue;
        }

        ts = get_fhdr_stamp_ts(ents[i].filename);
        prev = neighbor_stamp(ents, n, i, -1, plans, nplans);
        next = neighbor_stamp(ents, n, i, +1, plans, nplans);
        p->stamp = fixed_stamp(ts, prev, next);
        hex = get_fhdr_stamp_hex(ents[i].filename);
        // A name nothing has yet: the next suffix if this one is taken.
        for (int tries = 0; tries <= 0xFFF; tries++) {
            snprintf(p->newname, sizeof(p->newname), "M.%u.A.%03X",
                     (unsigned)p->stamp, (hex + tries) & 0xFFF);
            if (name_free(board, &taken, plans, nplans, p->newname))
                break;
            p->newname[0] = '\0';
        }
        if (!p->newname[0]) {
            fprintf(stderr, "Error: %s: no free name for %s\n", board,
                    ents[i].filename);
            failed = 1;
            continue;
        }
        if (p->stamp != ts) {
            retimed++;
            printf("  %s: %s at %d: time %u is not between %u and %u, "
                   "now %u\n", board, ents[i].filename, i + 1, (unsigned)ts,
                   (unsigned)prev, (unsigned)next, (unsigned)p->stamp);
        }
        nplans++;
    }

    if (nplans > 0 || dups > 0)
        nboards++;
    snprintf(tmp, sizeof(tmp), "tmp/fix_g_posts.%d", (int)getpid());
    for (int i = 0; i < nplans; i++) {
        const plan_t *p = &plans[i];
        const char *from;

        if (!p->newname[0]) {
            // A duplicate, with -d.
            if (write_mode && purge_g(board, dir, p->old.filename) != 0) {
                fprintf(stderr, "Error: %s: cannot purge %s\n", board,
                        p->old.filename);
                failed = 1;
            }
            continue;
        }
        unlink(tmp);
        if (!(from = fetch_content(board, dir, p, tmp))) {
            printf("  %s: %s: no content anywhere (file, backend, digest); "
                   "%s\n", board, p->old.filename,
                   drop_missing ? "to purge" : "left alone (-x)");
            missing++;
            if (write_mode && drop_missing &&
                purge_g(board, dir, p->old.filename) != 0) {
                fprintf(stderr, "Error: %s: cannot purge %s\n", board,
                        p->old.filename);
                failed = 1;
            }
            continue;
        }
        if (verbose || !write_mode)
            printf("  %s: %s -> %s (from the %s)\n", board, p->old.filename,
                   p->newname, from);
        if (write_mode && apply_plan(board, dir, p, tmp) != 0) {
            failed = 1;
            continue;
        }
        fixed++;
    }
    unlink(tmp);
    if (write_mode && fixed)
        check_order(board, dir, plans, nplans);

    if (fixed || retimed || dups || missing || failed) {
        printf("%s: %d G.* %s (%d with a new time), %d duplicates, "
               "%d without content%s\n", board, fixed,
               write_mode ? "fixed" : "to fix", retimed, dups, missing,
               failed ? ", errors" : "");
        if (write_mode && fixed) {
            int bid = getbnum(board);
            if (bid > 0)
                touchbtotal(bid);
        }
    }
    nfixed += fixed;
    nretimed += retimed;
    ndups += dups;
    nmissing += missing;
    nfailed += failed;

    free(taken.names);
    free(plans);
    free(ents);
    return failed ? -1 : 0;
}

int
main(int argc, char **argv)
{
    static struct option opts[] = {
        { "write",           no_argument,       0, 'w' },
        { "drop-duplicates", no_argument,       0, 'd' },
        { "drop-missing",    no_argument,       0, 'x' },
        { "verbose",         no_argument,       0, 'v' },
        { "bbshome",         required_argument, 0, 'b' },
        { "help",            no_argument,       0, 'h' },
        { 0, 0, 0, 0 }
    };
    const char *bbshome = BBSHOME;
    int c;

    while ((c = getopt_long(argc, argv, "wdxvb:h", opts, NULL)) != -1) {
        switch (c) {
        case 'w': write_mode = 1; break;
        case 'd': drop_dups = 1; break;
        case 'x': drop_missing = 1; break;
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

    printf("%s: %d boards with G.* records: %d %s (%d with a new time), "
           "%d duplicates%s, %d without content%s, %d boards with errors.\n",
           write_mode ? "Done" : "Dry run", nboards, nfixed,
           write_mode ? "fixed" : "to fix", nretimed, ndups,
           drop_dups ? " purged" : "", nmissing,
           drop_missing ? " purged" : "", nfailed);
    return nfailed ? 1 : 0;
}
