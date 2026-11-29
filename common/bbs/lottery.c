/*
 * The state of a board lottery, which is kept in files of the board
 * directory: ticket (open), ticket.end (closed, to draw) or ticket.end.lock
 * (being drawn), with ticket.items ("price [generation]" and the items),
 * ticket.data (the tickets of each item) and ticket.user (the bets).
 *
 * mbbsd (lottery.c) runs a lottery, and util/lottery draws it and checks
 * the boards; what both need to agree on is here.
 */
#include <fcntl.h>
#include <stdio.h>
#include <sys/file.h>
#include <sys/stat.h>
#include <time.h>
#include <unistd.h>

#include "cmbbs.h"
#include "cmsys.h"
#include "common.h"

// A draw that took longer than this is taken as dead (older draws take no
// flock): a rename sets the ctime, so it counts from the draw's start.
#ifndef LOTTERY_DRAW_TIMEOUT
#define LOTTERY_DRAW_TIMEOUT (60 * 60)
#endif

int
lottery_price(const char *brdname)
{
    char fn[PATHLEN], line[STRLEN];
    int price = 0;
    FILE *fp;

    setbfile(fn, brdname, FN_TICKET_ITEMS);
    if (!(fp = fopen(fn, "r")))
        return 0;
    if (!fgets(line, sizeof(line), fp) || sscanf(line, "%d", &price) != 1)
        price = 0;
    fclose(fp);
    return (price >= LOTTERY_MIN_PRICE && price <= LOTTERY_MAX_PRICE) ?
        price : 0;
}

int
lottery_has_bets(const char *brdname)
{
    char fn[PATHLEN];
    long long n;
    int bets = 0;
    struct stat st;
    FILE *fp;

    setbfile(fn, brdname, FN_TICKET_USER);
    if (stat(fn, &st) == 0 && st.st_size > 0)
        return 1;
    setbfile(fn, brdname, FN_TICKET_RECORD);
    if (!(fp = fopen(fn, "r")))
        return 0;
    while (!bets && fscanf(fp, "%lld", &n) == 1)
        bets = n > 0;
    fclose(fp);
    return bets;
}

int
lottery_lock_draw(const char *brdname)
{
    char fn[PATHLEN];
    int fd;

    setbfile(fn, brdname, FN_TICKET_LOCK);
    if ((fd = open(fn, O_RDONLY | O_CLOEXEC)) < 0)
        return -1;
    if (flock(fd, LOCK_EX | LOCK_NB) < 0) {
        close(fd);
        return -1;
    }
    return fd;
}

// The flock of the draw, if ticket.end.lock was left by one that died.
static int
lock_stuck_draw(const char *brdname)
{
    char fn[PATHLEN];
    struct stat st;

    setbfile(fn, brdname, FN_TICKET_LOCK);
    if (stat(fn, &st) < 0 || time(NULL) - st.st_ctime < LOTTERY_DRAW_TIMEOUT)
        return -1;
    return lottery_lock_draw(brdname);
}

int
lottery_draw_stuck(const char *brdname)
{
    int fd = lock_stuck_draw(brdname);

    if (fd < 0)
        return 0;
    close(fd);
    return 1;
}

int
lottery_unstick_draw(const char *brdname)
{
    char lock[PATHLEN], end[PATHLEN];
    int fd = lock_stuck_draw(brdname), ret = -1;

    if (fd < 0)
        return -1;
    setbfile(lock, brdname, FN_TICKET_LOCK);
    setbfile(end, brdname, FN_TICKET_END);
    // link() keeps a ticket.end that is there; the flock keeps draws out.
    if (link(lock, end) == 0)
        ret = unlink(lock);
    close(fd);
    return ret;
}
