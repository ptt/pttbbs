/*
 * fix_title: repairs truncated "Re:" titles in board .DIR files.
 *
 * Scans a .DIR for replies whose full title length is at least minlen
 * (default DISP_TTLEN - 4 = 42), finds a unique earlier non-reply whose
 * subject strictly extends the reply's subject, ensures no non-reply has
 * the exact truncated subject, and restores "Re: <full subject>".
 *
 * Without CONFIG_NEST (or on a standalone .DIR), updates .DIR in place
 * under a record lock and rewrites the article's header "Title:" line
 * when it matches the old reply title (preserving mtime). With
 * CONFIG_NEST on a live board, updates through BoF (bbs_edit_post).
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#define _UTIL_C_
#include "bbs.h"

#include <errno.h>
#include <fcntl.h>
#include <getopt.h>
#include <limits.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/file.h>
#include <sys/stat.h>
#include <unistd.h>

#define DEFAULT_MIN_LEN (DISP_TTLEN - 4)
#define HEADER_PEEK_SIZE 4096
#define HEADER_MAX_LINES 8
#define COPY_BUF_SIZE 65536

typedef struct {
    const char *subj;
    size_t len;
    size_t first_idx;
    time4_t first_ts;
} orig_entry_t;

typedef struct {
    size_t scanned;
    size_t candidates;
    size_t fixed;
    size_t header_fixed;
    size_t ambiguous;
    size_t overlong;
    size_t failed;
} fix_stats_t;

static int opt_all = 0;
static int opt_write = 0;
static int opt_quiet = 0;
static int opt_verbose = 0;
static int opt_minlen = DEFAULT_MIN_LEN;

static void
usage(const char *prog)
{
    fprintf(stderr,
            "Usage: %s [-a] [-w] [-m minlen] [-q] [-v] [<board | dir | .DIR> ...]\n"
            "  -a         Scan all boards in %s/%s\n"
            "  -w         Write changes (default: dry-run)\n"
            "  -m minlen  Min full Re: title length in bytes (default: %d)\n"
            "  -q         Quiet (only errors and summary)\n"
            "  -v         Verbose (also show skipped boards and ambiguous/overlong)\n"
            "  -h         Show this help\n",
            prog, BBSHOME, FN_BOARD, DEFAULT_MIN_LEN);
}

static int
cmp_orig(const void *pa, const void *pb)
{
    const orig_entry_t *a = (const orig_entry_t *)pa;
    const orig_entry_t *b = (const orig_entry_t *)pb;
    int c = strcmp(a->subj, b->subj);
    if (c != 0)
        return c;
    if (a->first_idx < b->first_idx)
        return -1;
    if (a->first_idx > b->first_idx)
        return 1;
    return 0;
}

static size_t
lower_bound_orig(const orig_entry_t *arr, size_t n, const char *key)
{
    size_t lo = 0, hi = n;
    while (lo < hi) {
        size_t mid = lo + (hi - lo) / 2;
        if (strcmp(arr[mid].subj, key) < 0)
            lo = mid + 1;
        else
            hi = mid;
    }
    return lo;
}

static int
write_all(int fd, const void *buf, size_t len)
{
    const char *p = (const char *)buf;
    while (len > 0) {
        ssize_t n = write(fd, p, len);
        if (n < 0) {
            if (errno == EINTR)
                continue;
            return -1;
        }
        p += n;
        len -= (size_t)n;
    }
    return 0;
}

/* Finds the header title line if the post starts with an author header and
 * its title equals old_title verbatim. */
static int
find_header_title_line(const char *buf, size_t len, const char *old_title,
                       size_t *out_start, size_t *out_end, int *out_cr)
{
    const size_t tprefix_len = strlen(STR_POST_TITLE);
    const size_t old_len = strlen(old_title);
    size_t pos = 0;

    for (int lineno = 0; lineno < HEADER_MAX_LINES && pos < len; lineno++) {
        const char *nl = (const char *)memchr(buf + pos, '\n', len - pos);
        if (!nl)
            return 0;
        size_t end = (size_t)(nl - buf) + 1;
        size_t l_len = (size_t)(nl - (buf + pos));
        int cr = 0;
        if (l_len > 0 && buf[pos + l_len - 1] == '\r') {
            cr = 1;
            l_len--;
        }
        if (lineno == 0) {
            if (!((l_len >= strlen(STR_AUTHOR1) &&
                   memcmp(buf + pos, STR_AUTHOR1, strlen(STR_AUTHOR1)) == 0) ||
                  (l_len >= strlen(STR_AUTHOR2) &&
                   memcmp(buf + pos, STR_AUTHOR2, strlen(STR_AUTHOR2)) == 0)))
                return 0;
        } else if (l_len == 0) {
            return 0;
        } else if (l_len >= tprefix_len &&
                   memcmp(buf + pos, STR_POST_TITLE, tprefix_len) == 0) {
            const char *val = buf + pos + tprefix_len;
            size_t vlen = l_len - tprefix_len;
            if (vlen > 0 && *val == ' ') {
                val++;
                vlen--;
            }
            if (vlen == old_len && memcmp(val, old_title, old_len) == 0) {
                *out_start = pos;
                *out_end = end;
                *out_cr = cr;
                return 1;
            }
            return 0;
        }
        pos = end;
    }
    return 0;
}

static int
peek_article_header_match(const char *article_path, const char *old_title)
{
    int fd = open(article_path, O_RDONLY);
    if (fd < 0)
        return 0;
    char buf[HEADER_PEEK_SIZE];
    ssize_t n = read(fd, buf, sizeof(buf));
    close(fd);
    if (n <= 0)
        return 0;
    size_t s = 0, e = 0;
    int cr = 0;
    return find_header_title_line(buf, (size_t)n, old_title, &s, &e, &cr);
}

/* Rewrites only the matching header title line atomically, preserving mtime.
 * Returns 1 if updated, 0 if unchanged/skipped, -1 on error. */
static int
update_article_header_title(const char *article_path, const char *old_title,
                            const char *new_title)
{
    int fd = open(article_path, O_RDONLY);
    if (fd < 0)
        return 0;

    struct stat st;
    if (fstat(fd, &st) != 0 || !S_ISREG(st.st_mode) || st.st_size <= 0) {
        close(fd);
        return 0;
    }
    if (flock(fd, LOCK_EX) != 0) {
        close(fd);
        return -1;
    }

    char head[HEADER_PEEK_SIZE];
    ssize_t hn = read(fd, head, sizeof(head));
    if (hn <= 0) {
        close(fd);
        return 0;
    }
    size_t line_start = 0, line_end = 0;
    int has_cr = 0;
    if (!find_header_title_line(head, (size_t)hn, old_title,
                                &line_start, &line_end, &has_cr)) {
        close(fd);
        return 0;
    }

    char dir[PATH_MAX], tmp_path[PATH_MAX];
    strlcpy(dir, article_path, sizeof(dir));
    char *slash = strrchr(dir, '/');
    if (slash)
        *slash = '\0';
    else
        strlcpy(dir, ".", sizeof(dir));
    if (snprintf(tmp_path, sizeof(tmp_path), "%s/.fix_title.XXXXXX", dir) >=
        (int)sizeof(tmp_path)) {
        close(fd);
        return -1;
    }

    int tfd = mkstemp(tmp_path);
    if (tfd < 0) {
        close(fd);
        return -1;
    }
    fchmod(tfd, st.st_mode & 07777);

    char new_line[TTLEN + 64];
    int nl_len = snprintf(new_line, sizeof(new_line), "%s %s%s",
                          STR_POST_TITLE, new_title, has_cr ? "\r\n" : "\n");
    int err = 0;
    if (nl_len < 0 || nl_len >= (int)sizeof(new_line) ||
        write_all(tfd, head, line_start) != 0 ||
        write_all(tfd, new_line, (size_t)nl_len) != 0 ||
        write_all(tfd, head + line_end, (size_t)hn - line_end) != 0) {
        err = -1;
    }

    if (!err) {
        char *cbuf = (char *)malloc(COPY_BUF_SIZE);
        if (!cbuf) {
            err = -1;
        } else {
            for (;;) {
                ssize_t r = read(fd, cbuf, COPY_BUF_SIZE);
                if (r < 0) {
                    if (errno == EINTR)
                        continue;
                    err = -1;
                    break;
                }
                if (r == 0)
                    break;
                if (write_all(tfd, cbuf, (size_t)r) != 0) {
                    err = -1;
                    break;
                }
            }
            free(cbuf);
        }
    }

    if (!err) {
        struct timespec times[2] = { st.st_atim, st.st_mtim };
        (void)futimens(tfd, times);
    }
    if (close(tfd) != 0)
        err = -1;

    /* Skip replacing if the article changed concurrently. */
    struct stat st2;
    if (!err &&
        (stat(article_path, &st2) != 0 ||
         st2.st_dev != st.st_dev || st2.st_ino != st.st_ino ||
         st2.st_size != st.st_size ||
         st2.st_mtim.tv_sec != st.st_mtim.tv_sec ||
         st2.st_mtim.tv_nsec != st.st_mtim.tv_nsec)) {
        err = -1;
    }
    if (!err && rename(tmp_path, article_path) != 0)
        err = -1;
    if (err)
        unlink(tmp_path);

    close(fd);
    return err ? -1 : 1;
}

/* Updates only title under record lock, verifying filename and old_title. */
static int
update_dir_title(const char *dir_path, int ent, const char *filename,
                 const char *old_title, const char *new_title)
{
    off_t offset = (off_t)(ent - 1) * (off_t)sizeof(fileheader_t);
    int fd = open(dir_path, O_RDWR);
    if (fd < 0)
        return -1;
    PttLock(fd, offset, sizeof(fileheader_t), F_WRLCK);
    fileheader_t cur;
    int rc = -1;
    if (pread(fd, &cur, sizeof(cur), offset) == (ssize_t)sizeof(cur)) {
        cur.filename[sizeof(cur.filename) - 1] = '\0';
        cur.title[sizeof(cur.title) - 1] = '\0';
        if (strcmp(cur.filename, filename) == 0 &&
            strcmp(cur.title, old_title) == 0) {
            strlcpy(cur.title, new_title, sizeof(cur.title));
            if (pwrite(fd, &cur, sizeof(cur), offset) == (ssize_t)sizeof(cur))
                rc = 0;
        }
    }
    PttLock(fd, offset, sizeof(fileheader_t), F_UNLCK);
    close(fd);
    return rc;
}

static int
fix_via_bof(const char *board, int ent, const fileheader_t *fh,
            const char *new_title)
{
    int orig_cwd = open(".", O_RDONLY | O_DIRECTORY);
    if (orig_cwd < 0)
        return -1;
    if (chdir(BBSHOME) != 0) {
        close(orig_cwd);
        return -1;
    }

    char bof_dir[PATHLEN];
    setbfile(bof_dir, board, FN_DIR);
    bof_actor_t sys = { .name = "system" };
    bof_edit_post_t req = {
        .post = {
            .community = board,
            .bbs_dir = bof_dir,
            .bbs_index = ent,
            .bbs_header = BOF_POST(fh),
        },
        .name = new_title,
    };
    bof_error_t err = bbs_edit_post(&sys, &req, NULL);

    if (fchdir(orig_cwd) != 0)
        perror("fchdir");
    close(orig_cwd);
    return err == BOF_OK ? 0 : -1;
}

static int
load_dir(const char *dir_path, fileheader_t **out_recs, size_t *out_n)
{
    int fd = open(dir_path, O_RDONLY);
    if (fd < 0) {
        fprintf(stderr, "fix_title: cannot open %s: %s\n",
                dir_path, strerror(errno));
        return -1;
    }
    struct stat st;
    if (fstat(fd, &st) != 0 || !S_ISREG(st.st_mode)) {
        fprintf(stderr, "fix_title: not a regular file: %s\n", dir_path);
        close(fd);
        return -1;
    }
    if (st.st_size % (off_t)sizeof(fileheader_t) != 0 && !opt_quiet) {
        fprintf(stderr, "fix_title: [WARN] %s size %lld not multiple of %zu\n",
                dir_path, (long long)st.st_size, sizeof(fileheader_t));
    }
    size_t n = (size_t)(st.st_size / (off_t)sizeof(fileheader_t));
    if (n == 0) {
        close(fd);
        *out_recs = NULL;
        *out_n = 0;
        return 0;
    }
    fileheader_t *recs = (fileheader_t *)calloc(n, sizeof(fileheader_t));
    if (!recs) {
        fprintf(stderr, "fix_title: out of memory (%zu records)\n", n);
        close(fd);
        return -1;
    }
    size_t want = n * sizeof(fileheader_t), got = 0;
    char *p = (char *)recs;
    while (got < want) {
        ssize_t r = read(fd, p + got, want - got);
        if (r < 0) {
            if (errno == EINTR)
                continue;
            fprintf(stderr, "fix_title: read %s: %s\n",
                    dir_path, strerror(errno));
            free(recs);
            close(fd);
            return -1;
        }
        if (r == 0)
            break;
        got += (size_t)r;
    }
    close(fd);
    n = got / sizeof(fileheader_t);
    for (size_t i = 0; i < n; i++) {
        recs[i].filename[sizeof(recs[i].filename) - 1] = '\0';
        recs[i].owner[sizeof(recs[i].owner) - 1] = '\0';
        recs[i].title[sizeof(recs[i].title) - 1] = '\0';
    }
    *out_recs = recs;
    *out_n = n;
    return 0;
}

static int
resolve_target(const char *arg, char *dir_path, size_t dsz,
               char *board, size_t bsz)
{
    board[0] = '\0';
    if (dashf(arg)) {
        strlcpy(dir_path, arg, dsz);
        bfile_to_brdname(dir_path, board, bsz);
        return 0;
    }
    if (dashd(arg)) {
        snprintf(dir_path, dsz, "%s/%s", arg, FN_DIR);
        if (!dashf(dir_path)) {
            fprintf(stderr, "fix_title: missing %s\n", dir_path);
            return -1;
        }
        bpath_to_brdname(arg, board, bsz);
        return 0;
    }
    if (arg[0] && arg[0] != '.' && !strchr(arg, '/')) {
        snprintf(dir_path, dsz, "%s/boards/%c/%s/%s",
                 BBSHOME, arg[0], arg, FN_DIR);
        if (dashf(dir_path)) {
            strlcpy(board, arg, bsz);
            return 0;
        }
    }
    fprintf(stderr, "fix_title: cannot find .DIR for %s\n", arg);
    return -1;
}

static int
process_dir(const char *dir_path, const char *board,
            fix_stats_t *total, int quiet_empty)
{
    fileheader_t *recs = NULL;
    size_t n = 0;
    if (load_dir(dir_path, &recs, &n) != 0)
        return -1;

    int use_bof = (BOF_FILES_ARE_CACHE && board[0] != '\0');
    const char *tag = (opt_all && board[0]) ? board : "";
    const char *sep = tag[0] ? " " : "";
    fix_stats_t st = { .scanned = n };

    orig_entry_t *origs = n ? (orig_entry_t *)malloc(n * sizeof(*origs)) : NULL;
    if (n && !origs) {
        fprintf(stderr, "fix_title: out of memory\n");
        free(recs);
        return -1;
    }

    size_t norig = 0;
    for (size_t i = 0; i < n; i++) {
        if (!recs[i].filename[0] || recs[i].owner[0] == '-' ||
            bof_bbs_is_hidden_mode(recs[i].filemode))
            continue;
        int ptype = SUBJECT_NORMAL;
        const char *subj = subject_ex(recs[i].title, &ptype);
        if (ptype == SUBJECT_REPLY || !*subj)
            continue;
        origs[norig++] = (orig_entry_t){
            .subj = subj,
            .len = strlen(subj),
            .first_idx = i,
            .first_ts = get_fhdr_stamp_ts(recs[i].filename),
        };
    }

    if (norig > 1) {
        qsort(origs, norig, sizeof(*origs), cmp_orig);
        size_t w = 1;
        for (size_t r = 1; r < norig; r++) {
            if (strcmp(origs[r].subj, origs[w - 1].subj) != 0)
                origs[w++] = origs[r];
        }
        norig = w;
    }

    for (size_t i = 0; i < n; i++) {
        if (!recs[i].filename[0] || recs[i].owner[0] == '-' ||
            bof_bbs_is_hidden_mode(recs[i].filemode))
            continue;
        int ptype = SUBJECT_NORMAL;
        const char *subj = subject_ex(recs[i].title, &ptype);
        if (ptype != SUBJECT_REPLY || !*subj)
            continue;
        if (strlen(recs[i].title) < (size_t)opt_minlen)
            continue;

        size_t slen = strlen(subj);
        time4_t reply_ts = get_fhdr_stamp_ts(recs[i].filename);
        size_t pos = lower_bound_orig(origs, norig, subj);

        int exact = 0;
        size_t matches = 0, best = 0;
        for (size_t k = pos; k < norig; k++) {
            if (origs[k].len < slen || memcmp(origs[k].subj, subj, slen) != 0)
                break;
            if (origs[k].len == slen) {
                exact = 1;
                break;
            }
            if (origs[k].first_idx >= i)
                continue;
            if (origs[k].first_ts && reply_ts &&
                !time4_le(origs[k].first_ts, reply_ts))
                continue;
            if (matches == 0)
                best = k;
            matches++;
        }

        if (exact || matches == 0)
            continue;

        st.candidates++;
        int ent = (int)(i + 1);
        if (matches > 1) {
            st.ambiguous++;
            if (opt_verbose && !opt_quiet) {
                printf("[AMBIGUOUS] %s%s#%d %s (%zu matches): \"%s\"\n",
                       tag, sep, ent, recs[i].filename, matches, recs[i].title);
            }
            continue;
        }

        char new_title[TTLEN + 1];
        int nw = snprintf(new_title, sizeof(new_title), "%s %s",
                          str_reply, origs[best].subj);
        if (nw < 0 || nw >= TTLEN) {
            st.overlong++;
            if (opt_verbose && !opt_quiet) {
                printf("[OVERLONG] %s%s#%d %s (%d bytes): \"%s\" -> \"%s %s\"\n",
                       tag, sep, ent, recs[i].filename, nw, recs[i].title,
                       str_reply, origs[best].subj);
            }
            continue;
        }
        if (strcmp(new_title, recs[i].title) == 0)
            continue;

        char article_path[PATH_MAX];
        setdirpath(article_path, dir_path, recs[i].filename);

        if (!opt_write) {
            int hdr = use_bof ? 1 : peek_article_header_match(article_path,
                                                              recs[i].title);
            st.fixed++;
            if (hdr > 0)
                st.header_fixed++;
            if (!opt_quiet) {
                printf("[DRY-RUN] %s%s#%d %s (hdr=%s): \"%s\" -> \"%s\"\n",
                       tag, sep, ent, recs[i].filename, hdr > 0 ? "yes" : "no",
                       recs[i].title, new_title);
            }
            continue;
        }

        if (use_bof) {
            if (fix_via_bof(board, ent, &recs[i], new_title) != 0) {
                st.failed++;
                fprintf(stderr, "fix_title: [FAIL] %s%s#%d %s via bof: \"%s\"\n",
                        tag, sep, ent, recs[i].filename, recs[i].title);
                continue;
            }
            st.fixed++;
            st.header_fixed++;
            if (!opt_quiet) {
                printf("[FIXED] %s%s#%d %s (bof): \"%s\" -> \"%s\"\n",
                       tag, sep, ent, recs[i].filename, recs[i].title, new_title);
            }
        } else {
            if (update_dir_title(dir_path, ent, recs[i].filename,
                                 recs[i].title, new_title) != 0) {
                st.failed++;
                fprintf(stderr, "fix_title: [FAIL] %s%s#%d %s .DIR update failed\n",
                        tag, sep, ent, recs[i].filename);
                continue;
            }
            int hrc = update_article_header_title(article_path, recs[i].title,
                                                  new_title);
            st.fixed++;
            if (hrc > 0)
                st.header_fixed++;
            else if (hrc < 0)
                fprintf(stderr, "fix_title: [WARN] %s%s#%d %s header update failed\n",
                        tag, sep, ent, recs[i].filename);
            if (!opt_quiet) {
                printf("[FIXED] %s%s#%d %s (hdr=%s): \"%s\" -> \"%s\"\n",
                       tag, sep, ent, recs[i].filename,
                       hrc > 0 ? "yes" : (hrc == 0 ? "no" : "err"),
                       recs[i].title, new_title);
            }
        }
    }

    if (total) {
        total->scanned += st.scanned;
        total->candidates += st.candidates;
        total->fixed += st.fixed;
        total->header_fixed += st.header_fixed;
        total->ambiguous += st.ambiguous;
        total->overlong += st.overlong;
        total->failed += st.failed;
    }

    if (!quiet_empty || st.candidates > 0 || st.failed > 0 || opt_verbose) {
        printf("%s: scanned=%zu candidates=%zu %s=%zu header=%zu ambiguous=%zu "
               "overlong=%zu failed=%zu%s\n",
               dir_path, st.scanned, st.candidates,
               opt_write ? "fixed" : "would_fix", st.fixed, st.header_fixed,
               st.ambiguous, st.overlong, st.failed,
               opt_write ? (use_bof ? " (bof)" : "") : " (dry-run)");
    }

    free(origs);
    free(recs);
    return st.failed > 0 ? -1 : 0;
}

static int
process_all_boards(void)
{
    char brd_path[PATH_MAX];
    snprintf(brd_path, sizeof(brd_path), "%s/%s", BBSHOME, FN_BOARD);

    int fd = open(brd_path, O_RDONLY);
    if (fd < 0) {
        fprintf(stderr, "fix_title: cannot open %s: %s\n",
                brd_path, strerror(errno));
        return -1;
    }
    struct stat st;
    if (fstat(fd, &st) != 0 || !S_ISREG(st.st_mode)) {
        fprintf(stderr, "fix_title: not a regular file: %s\n", brd_path);
        close(fd);
        return -1;
    }

    size_t nboards = (size_t)(st.st_size / (off_t)sizeof(boardheader_t));
    boardheader_t *bhs = nboards ? (boardheader_t *)calloc(nboards, sizeof(*bhs)) : NULL;
    if (nboards && !bhs) {
        fprintf(stderr, "fix_title: out of memory (%zu boards)\n", nboards);
        close(fd);
        return -1;
    }
    size_t want = nboards * sizeof(boardheader_t), got = 0;
    char *p = (char *)bhs;
    while (got < want) {
        ssize_t r = read(fd, p + got, want - got);
        if (r < 0) {
            if (errno == EINTR)
                continue;
            fprintf(stderr, "fix_title: read %s: %s\n",
                    brd_path, strerror(errno));
            free(bhs);
            close(fd);
            return -1;
        }
        if (r == 0)
            break;
        got += (size_t)r;
    }
    close(fd);
    nboards = got / sizeof(boardheader_t);

    fix_stats_t total = {0};
    size_t scanned_boards = 0;
    int rc = 0;

    for (size_t i = 0; i < nboards; i++) {
        bhs[i].brdname[sizeof(bhs[i].brdname) - 1] = '\0';
        const char *name = bhs[i].brdname;
        if (!name[0] || (bhs[i].brdattr & BRD_GROUPBOARD) ||
            name[0] == '.' || strchr(name, '/') != NULL)
            continue;

        char dir_path[PATH_MAX];
        snprintf(dir_path, sizeof(dir_path), "%s/boards/%c/%s/%s",
                 BBSHOME, name[0], name, FN_DIR);
        if (!dashf(dir_path))
            continue;

        scanned_boards++;
        if (process_dir(dir_path, name, &total, 1) != 0)
            rc = -1;
    }

    printf("TOTAL: boards=%zu scanned=%zu candidates=%zu %s=%zu header=%zu "
           "ambiguous=%zu overlong=%zu failed=%zu%s\n",
           scanned_boards, total.scanned, total.candidates,
           opt_write ? "fixed" : "would_fix", total.fixed, total.header_fixed,
           total.ambiguous, total.overlong, total.failed,
           opt_write ? (BOF_FILES_ARE_CACHE ? " (bof)" : "") : " (dry-run)");

    free(bhs);
    return rc;
}

int
main(int argc, char **argv)
{
    int ch;
    while ((ch = getopt(argc, argv, "awm:qvh")) != -1) {
        switch (ch) {
            case 'a':
                opt_all = 1;
                break;
            case 'w':
                opt_write = 1;
                break;
            case 'm': {
                char *end = NULL;
                long v = strtol(optarg, &end, 10);
                if (!end || *end != '\0' || v < 4 || v >= TTLEN) {
                    fprintf(stderr, "fix_title: invalid -m value: %s\n", optarg);
                    return 2;
                }
                opt_minlen = (int)v;
                break;
            }
            case 'q':
                opt_quiet = 1;
                break;
            case 'v':
                opt_verbose = 1;
                break;
            case 'h':
            default:
                usage(argv[0]);
                return ch == 'h' ? 0 : 2;
        }
    }

    if (opt_all) {
        if (optind < argc) {
            fprintf(stderr, "fix_title: -a cannot be combined with targets\n");
            usage(argv[0]);
            return 2;
        }
        return process_all_boards() == 0 ? 0 : 1;
    }

    if (optind >= argc) {
        usage(argv[0]);
        return 2;
    }

    int rc = 0;
    int ntargets = argc - optind;
    size_t scanned_boards = 0;
    fix_stats_t total = {0};
    for (int i = optind; i < argc; i++) {
        char dir_path[PATH_MAX], board[BRDNAME_SIZE];
        if (resolve_target(argv[i], dir_path, sizeof(dir_path),
                           board, sizeof(board)) != 0) {
            rc = 1;
            continue;
        }
        scanned_boards++;
        if (process_dir(dir_path, board, &total, 0) != 0)
            rc = 1;
    }
    if (ntargets > 1) {
        printf("TOTAL: boards=%zu scanned=%zu candidates=%zu %s=%zu header=%zu "
               "ambiguous=%zu overlong=%zu failed=%zu%s\n",
               scanned_boards, total.scanned, total.candidates,
               opt_write ? "fixed" : "would_fix", total.fixed,
               total.header_fixed, total.ambiguous, total.overlong,
               total.failed, opt_write ? "" : " (dry-run)");
    }
    return rc;
}
