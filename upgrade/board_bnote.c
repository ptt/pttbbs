/*
 * board_bnote: moves "show the notes on entering the board" from
 * boardheader_t.bupdate (a time4_t: 0, or a far future time for "always")
 * into the new uint8_t bnote (0/1), which took the place of
 * deprecated_chesscountry.
 *
 * Any nonzero deprecated_bupdate becomes bnote 1, as ReadBoard() treated
 * it. deprecated_bupdate is kept, so an older mbbsd still works.
 *
 * Run it once with the BBS stopped, then `shmctl reloadbcache`. Running it
 * again resets bnote from deprecated_bupdate, undoing what moderators set
 * since.
 */
#define _UTIL_C_
#include <errno.h>
#include <fcntl.h>
#include <stdio.h>
#include <string.h>
#include <sys/file.h>
#include <sys/stat.h>
#include <unistd.h>

#include "bbs.h"

static void
usage(const char *prog)
{
    fprintf(stderr,
            "Usage: %s [-w] [-v] [--no-backup] [path_to_.BRD]\n"
            "Copy boardheader_t.deprecated_bupdate (0 or not) into bnote.\n\n"
            "  -w           write (default: dry run)\n"
            "  -v           list every board changed\n"
            "  --no-backup  do not copy .BRD to .BRD.bak first\n\n"
            "If path_to_.BRD is omitted, " BBSHOME "/" FN_BOARD " is used.\n",
            prog);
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

    int fd = open(brd_path, opt_write ? O_RDWR : O_RDONLY);
    if (fd < 0) {
        fprintf(stderr, "%s: %s\n", brd_path, strerror(errno));
        return 1;
    }
    if (flock(fd, opt_write ? LOCK_EX : LOCK_SH) < 0) {
        perror("flock .BRD");
        return 1;
    }
    struct stat st;
    if (fstat(fd, &st) < 0) {
        perror("fstat .BRD");
        return 1;
    }

    if (opt_write && opt_backup) {
        char bak[PATHLEN + 8];
        snprintf(bak, sizeof(bak), "%s.bak", brd_path);
        if (copy_file(brd_path, bak) != 0) {
            fprintf(stderr, "cannot back up to %s: %s\n", bak,
                    strerror(errno));
            return 1;
        }
        printf("Backup: %s\n", bak);
    }

    int total = (int)(st.st_size / sizeof(boardheader_t));
    int changed = 0, shown = 0;
    for (int i = 0; i < total; i++) {
        boardheader_t bh;
        off_t off = (off_t)i * sizeof(bh);

        if (pread(fd, &bh, sizeof(bh), off) != (ssize_t)sizeof(bh)) {
            fprintf(stderr, "cannot read board %d\n", i + 1);
            return 1;
        }
        if (!bh.brdname[0])
            continue;

        uint8_t bnote = bh.deprecated_bupdate ? 1 : 0;
        shown += bnote;
        if (bh.bnote == bnote)
            continue;
        if (opt_verbose)
            printf("%5d %-13s bnote %u -> %u (bupdate %u)\n", i + 1,
                   bh.brdname, bh.bnote, bnote,
                   (uint32_t)bh.deprecated_bupdate);
        bh.bnote = bnote;
        if (opt_write &&
            pwrite(fd, &bh, sizeof(bh), off) != (ssize_t)sizeof(bh)) {
            fprintf(stderr, "cannot write board %d (%s)\n", i + 1,
                    bh.brdname);
            return 1;
        }
        changed++;
    }
    close(fd);

    printf("%s: %d boards, %d show the notes, %d %s.\n", brd_path, total,
           shown, changed, opt_write ? "changed" : "to change (dry run, -w "
           "to write)");
    if (opt_write && changed)
        printf("Now run `shmctl reloadbcache`.\n");
    return 0;
}
