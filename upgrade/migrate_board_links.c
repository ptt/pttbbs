/*
 * migrate_board_links: extracts BRD_SYMBOLIC entries from .BRD into
 * .BRD.links (group_bid, target_bid, created_at) and clears their .BRD slots.
 *
 * Run offline once with the BBS stopped, before starting the new mbbsd:
 *   upgrade/migrate_board_links        # dry run
 *   upgrade/migrate_board_links -w     # write .BRD.links and clear .BRD slots
 * Then run `shmctl reloadbcache` (and `nest.ctl import-boards` with CONFIG_NEST).
 */
#define _UTIL_C_
#include <errno.h>
#include <fcntl.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/file.h>
#include <sys/stat.h>
#include <time.h>
#include <unistd.h>

#include "bbs.h"

static void
usage(const char *prog)
{
    fprintf(stderr,
            "Usage: %s [-w] [-v] [--no-backup] [path_to_.BRD]\n"
            "Migrate BRD_SYMBOLIC records from .BRD into .BRD.links.\n\n"
            "  -w           write .BRD.links and clear BRD_SYMBOLIC slots (default: dry run)\n"
            "  -v           list every link migrated or dropped\n"
            "  --no-backup  do not copy .BRD to .BRD.bak first\n\n"
            "If path_to_.BRD is omitted, " BBSHOME "/" FN_BOARD " is used.\n",
            prog);
}

static int
has_link(const board_link_t *links, int n, int g, int t)
{
    for (int i = 0; i < n; i++) {
        if (links[i].group_bid == g && links[i].target_bid == t)
            return 1;
    }
    return 0;
}

int
main(int argc, char **argv)
{
    const char *brd_path = BBSHOME "/" FN_BOARD;
    int opt_write = 0, opt_verbose = 0, opt_backup = 1;

    for (int i = 1; i < argc; i++) {
        if (strcmp(argv[i], "-w") == 0) {
            opt_write = 1;
        } else if (strcmp(argv[i], "-v") == 0) {
            opt_verbose = 1;
        } else if (strcmp(argv[i], "--no-backup") == 0) {
            opt_backup = 0;
        } else if (argv[i][0] != '-') {
            brd_path = argv[i];
        } else {
            usage(argv[0]);
            return strcmp(argv[i], "-h") == 0 ? 0 : 1;
        }
    }

    char links_path[PATHLEN + 16];
    snprintf(links_path, sizeof(links_path), "%s.links", brd_path);

    int fd = open(brd_path, opt_write ? O_RDWR : O_RDONLY);
    if (fd < 0) {
        fprintf(stderr, "%s: %s\n", brd_path, strerror(errno));
        return 1;
    }
    if (flock(fd, opt_write ? LOCK_EX : LOCK_SH) < 0) {
        perror("flock .BRD");
        close(fd);
        return 1;
    }
    struct stat st;
    if (fstat(fd, &st) < 0) {
        perror("fstat .BRD");
        close(fd);
        return 1;
    }

    int total = (int)(st.st_size / sizeof(boardheader_t));
    if (total <= 0) {
        printf("%s: empty\n", brd_path);
        close(fd);
        return 0;
    }

    boardheader_t *brd = calloc(total, sizeof(boardheader_t));
    board_link_t *links = calloc(MAX_BOARD_LINKS, sizeof(board_link_t));
    if (!brd || !links) {
        fprintf(stderr, "out of memory\n");
        free(brd);
        free(links);
        close(fd);
        return 1;
    }
    if (pread(fd, brd, (size_t)total * sizeof(boardheader_t), 0) !=
        (ssize_t)((size_t)total * sizeof(boardheader_t))) {
        perror("read .BRD");
        free(brd);
        free(links);
        close(fd);
        return 1;
    }

    int nlinks = board_links_load(links_path, links, MAX_BOARD_LINKS);
    if (nlinks < 0) {
        fprintf(stderr, "cannot read %s: %s\n", links_path, strerror(errno));
        free(brd);
        free(links);
        close(fd);
        return 1;
    }
    if (nlinks > MAX_BOARD_LINKS)
        nlinks = MAX_BOARD_LINKS;
    int existing_links = nlinks;

    // Locate BN_LOSTGROUP if present.
    int lost_gid = 0;
    for (int i = 0; i < total; i++) {
        if (brd[i].brdname[0] && (brd[i].brdattr & BRD_GROUPBOARD) &&
            strcmp(brd[i].brdname, BN_LOSTGROUP) == 0) {
            lost_gid = i + 1;
            break;
        }
    }

    int64_t now_ts = (int64_t)time(NULL);
    int found_sym = 0, migrated = 0;
    int drop_lost = 0, drop_bad_group = 0, drop_bad_target = 0;
    int drop_group_target = 0, drop_same_group = 0, drop_dup = 0, drop_full = 0;

    for (int i = 0; i < total; i++) {
        const boardheader_t *bh = &brd[i];
        if (!bh->brdname[0] || !(bh->brdattr & BRD_SYMBOLIC))
            continue;
        found_sym++;

        int g = bh->gid;
        int t = bh->deprecated_link_target;
        const char *reason = NULL;

        if (lost_gid && g == lost_gid) {
            drop_lost++;
            reason = "in " BN_LOSTGROUP;
        } else if (g < 1 || g > total ||
                   (g != 1 && !GROUP_LISTS_BOARDS(&brd[g - 1]))) {
            drop_bad_group++;
            reason = "invalid group";
        } else if (t < 1 || t > total || !brd[t - 1].brdname[0] ||
                   (brd[t - 1].brdattr & BRD_SYMBOLIC)) {
            drop_bad_target++;
            reason = "invalid target";
        } else if (brd[t - 1].brdattr & BRD_GROUPBOARD) {
            drop_group_target++;
            reason = "target is group";
        } else if (g == t || brd[t - 1].gid == g) {
            drop_same_group++;
            reason = "same group";
        } else if (has_link(links, nlinks, g, t)) {
            drop_dup++;
            reason = "duplicate";
        } else if (nlinks >= MAX_BOARD_LINKS) {
            drop_full++;
            reason = "MAX_BOARD_LINKS exceeded";
        } else {
            links[nlinks].group_bid = g;
            links[nlinks].target_bid = t;
            links[nlinks].created_at = now_ts;
            nlinks++;
            migrated++;
        }

        if (opt_verbose) {
            const char *gname = (1 <= g && g <= total && brd[g - 1].brdname[0]) ?
                                brd[g - 1].brdname : "(none)";
            const char *tname = (1 <= t && t <= total && brd[t - 1].brdname[0]) ?
                                brd[t - 1].brdname : "(none)";
            if (reason)
                printf("DROP    slot %5d %-13s (gid %5d %-12s -> %5d %-12s): %s\n",
                       i + 1, bh->brdname, g, gname, t, tname, reason);
            else
                printf("MIGRATE slot %5d %-13s (gid %5d %-12s -> %5d %-12s)\n",
                       i + 1, bh->brdname, g, gname, t, tname);
        }
    }

    if (opt_write && found_sym > 0) {
        if (opt_backup) {
            char bak[PATHLEN + 8];
            snprintf(bak, sizeof(bak), "%s.bak", brd_path);
            if (copy_file(brd_path, bak) != 0) {
                fprintf(stderr, "cannot back up to %s: %s\n", bak,
                        strerror(errno));
                free(brd);
                free(links);
                close(fd);
                return 1;
            }
            printf("Backup: %s\n", bak);
        }
        if (board_links_save(links_path, links, nlinks) != 0) {
            fprintf(stderr, "cannot write %s: %s\n", links_path,
                    strerror(errno));
            free(brd);
            free(links);
            close(fd);
            return 1;
        }
        boardheader_t zero;
        memset(&zero, 0, sizeof(zero));
        for (int i = 0; i < total; i++) {
            if (!brd[i].brdname[0] || !(brd[i].brdattr & BRD_SYMBOLIC))
                continue;
            off_t off = (off_t)i * sizeof(boardheader_t);
            if (pwrite(fd, &zero, sizeof(zero), off) != (ssize_t)sizeof(zero)) {
                fprintf(stderr, "cannot clear slot %d\n", i + 1);
                free(brd);
                free(links);
                close(fd);
                return 1;
            }
        }
        fsync(fd);
    }

    free(brd);
    free(links);
    close(fd);

    printf("%s: %d slots, %d BRD_SYMBOLIC found (%d existing in %s):\n"
           "  migrated: %d (total in .BRD.links: %d)\n"
           "  dropped:  %d (ZLostGroup: %d, bad group: %d, bad target: %d, "
           "group target: %d, same group: %d, dup: %d, full: %d)\n",
           brd_path, total, found_sym, existing_links, links_path,
           migrated, nlinks,
           found_sym - migrated, drop_lost, drop_bad_group, drop_bad_target,
           drop_group_target, drop_same_group, drop_dup, drop_full);
    if (!opt_write)
        printf("Dry run only; pass -w to write %s and clear .BRD slots.\n",
               links_path);
    else if (found_sym > 0)
        printf("Done. Run `shmctl reloadbcache` (and `nest.ctl import-boards` "
               "with CONFIG_NEST).\n");
    return drop_full ? 1 : 0;
}
