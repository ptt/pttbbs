/*
 * boardlinks.c - board symbolic links stored in $BBSHOME/.BRD.links.
 *
 * Each line holds "<group_bid>\t<target_bid>\t<created_at>" (1-based bids,
 * 64-bit Unix timestamp). Writes lock FN_BOARD_LINKS_LOCK and replace the
 * file atomically via rename().
 */

#include <errno.h>
#include <fcntl.h>
#include <inttypes.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/file.h>
#include <time.h>
#include <unistd.h>
#include "cmsys.h"
#include "cmbbs.h"
#include "common.h"

static int
links_lock(void)
{
    int fd = open(FN_BOARD_LINKS_LOCK, O_CREAT | O_RDWR, 0644);
    if (fd < 0)
        return -1;
    if (flock(fd, LOCK_EX) < 0) {
        close(fd);
        return -1;
    }
    return fd;
}

static void
links_unlock(int fd)
{
    if (fd >= 0) {
        flock(fd, LOCK_UN);
        close(fd);
    }
}

int
board_links_load(const char *path, board_link_t *out, int max)
{
    const char *fn = path ? path : FN_BOARD_LINKS;
    FILE *fp = fopen(fn, "r");
    if (!fp)
        return errno == ENOENT ? 0 : -1;

    char line[128];
    int count = 0;
    while (fgets(line, sizeof(line), fp)) {
        char *p = line;
        while (*p == ' ' || *p == '\t')
            p++;
        if (*p == '\0' || *p == '\n' || *p == '\r' || *p == '#')
            continue;

        char *end = NULL;
        long long g = strtoll(p, &end, 10);
        if (end == p)
            continue;
        p = end;
        long long t = strtoll(p, &end, 10);
        if (end == p)
            continue;
        p = end;
        long long ts = strtoll(p, &end, 10);
        if (end == p || ts < 0)
            ts = 0;

        if (g < 1 || g > MAX_BOARD || t < 1 || t > MAX_BOARD || g == t)
            continue;

        int dup = 0;
        if (out) {
            for (int i = 0; i < count && i < max; i++) {
                if (out[i].group_bid == (int32_t)g &&
                    out[i].target_bid == (int32_t)t) {
                    dup = 1;
                    break;
                }
            }
        }
        if (dup)
            continue;

        if (out && count < max) {
            out[count].group_bid = (int32_t)g;
            out[count].target_bid = (int32_t)t;
            out[count].created_at = (int64_t)ts;
        }
        count++;
    }
    fclose(fp);
    return count;
}

int
board_links_save(const char *path, const board_link_t *links, int count)
{
    const char *fn = path ? path : FN_BOARD_LINKS;
    char tmp[PATHLEN];
    snprintf(tmp, sizeof(tmp), "%s.tmp.%d", fn, (int)getpid());

    int fd = open(tmp, O_WRONLY | O_CREAT | O_TRUNC, 0644);
    if (fd < 0)
        return -1;
    FILE *fp = fdopen(fd, "w");
    if (!fp) {
        close(fd);
        unlink(tmp);
        return -1;
    }

    int err = 0;
    if (fputs("# board_links v1\n", fp) == EOF)
        err = 1;
    for (int i = 0; !err && i < count; i++) {
        if (fprintf(fp, "%d\t%d\t%" PRId64 "\n",
                    links[i].group_bid, links[i].target_bid,
                    links[i].created_at) < 0)
            err = 1;
    }
    if (!err && fflush(fp) != 0)
        err = 1;
    if (!err && fsync(fileno(fp)) != 0)
        err = 1;
    if (fclose(fp) != 0)
        err = 1;
    if (err || rename(tmp, fn) != 0) {
        unlink(tmp);
        return -1;
    }
    return 0;
}

int
board_links_add(int group_bid, int target_bid, int64_t created_at)
{
    if (group_bid < 1 || group_bid > MAX_BOARD ||
        target_bid < 1 || target_bid > MAX_BOARD || group_bid == target_bid)
        return -1;

    int lfd = links_lock();
    if (lfd < 0)
        return -1;

    board_link_t *links = malloc(sizeof(board_link_t) * (MAX_BOARD_LINKS + 1));
    if (!links) {
        links_unlock(lfd);
        return -1;
    }
    int n = board_links_load(NULL, links, MAX_BOARD_LINKS);
    if (n < 0) {
        free(links);
        links_unlock(lfd);
        return -1;
    }
    if (n > MAX_BOARD_LINKS)
        n = MAX_BOARD_LINKS;

    for (int i = 0; i < n; i++) {
        if (links[i].group_bid == group_bid &&
            links[i].target_bid == target_bid) {
            free(links);
            links_unlock(lfd);
            return 1;
        }
    }
    if (n >= MAX_BOARD_LINKS) {
        free(links);
        links_unlock(lfd);
        return -2;
    }

    links[n].group_bid = group_bid;
    links[n].target_bid = target_bid;
    links[n].created_at = created_at > 0 ? created_at : (int64_t)time(NULL);
    int ret = board_links_save(NULL, links, n + 1);
    free(links);
    links_unlock(lfd);
    return ret;
}

int
board_links_delete(int group_bid, int target_bid)
{
    int lfd = links_lock();
    if (lfd < 0)
        return -1;

    board_link_t *links = malloc(sizeof(board_link_t) * MAX_BOARD_LINKS);
    if (!links) {
        links_unlock(lfd);
        return -1;
    }
    int n = board_links_load(NULL, links, MAX_BOARD_LINKS);
    if (n < 0) {
        free(links);
        links_unlock(lfd);
        return -1;
    }
    if (n > MAX_BOARD_LINKS)
        n = MAX_BOARD_LINKS;

    int out_n = 0, found = 0;
    for (int i = 0; i < n; i++) {
        if (links[i].group_bid == group_bid &&
            links[i].target_bid == target_bid) {
            found = 1;
            continue;
        }
        if (out_n != i)
            links[out_n] = links[i];
        out_n++;
    }
    int ret = found ? board_links_save(NULL, links, out_n) : 1;
    free(links);
    links_unlock(lfd);
    return ret;
}

int
board_links_remove_board(int bid, int *removed_targets, int *removed_groups)
{
    if (removed_targets)
        *removed_targets = 0;
    if (removed_groups)
        *removed_groups = 0;
    if (bid < 1 || bid > MAX_BOARD)
        return 0;

    int lfd = links_lock();
    if (lfd < 0)
        return -1;

    board_link_t *links = malloc(sizeof(board_link_t) * MAX_BOARD_LINKS);
    if (!links) {
        links_unlock(lfd);
        return -1;
    }
    int n = board_links_load(NULL, links, MAX_BOARD_LINKS);
    if (n < 0) {
        free(links);
        links_unlock(lfd);
        return -1;
    }
    if (n > MAX_BOARD_LINKS)
        n = MAX_BOARD_LINKS;

    int out_n = 0, rt = 0, rg = 0;
    for (int i = 0; i < n; i++) {
        if (links[i].target_bid == bid || links[i].group_bid == bid) {
            if (links[i].target_bid == bid)
                rt++;
            if (links[i].group_bid == bid)
                rg++;
            continue;
        }
        if (out_n != i)
            links[out_n] = links[i];
        out_n++;
    }
    int removed = n - out_n;
    int ret = 0;
    if (removed > 0)
        ret = board_links_save(NULL, links, out_n);
    free(links);
    links_unlock(lfd);
    if (ret < 0)
        return -1;
    if (removed_targets)
        *removed_targets = rt;
    if (removed_groups)
        *removed_groups = rg;
    return removed;
}
