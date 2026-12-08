/*
 * The state of a board lottery, which is kept in files of the board
 * directory: ticket (open), ticket.end (closed, to draw) or ticket.end.lock
 * (being drawn), with ticket.items ("price [generation [end]]" and the
 * items; end is when betting stops, 0 for never),
 * ticket.data (the tickets of each item) and ticket.user (the bets).
 *
 * mbbsd (lottery.c) runs a lottery, and util/lottery draws it and checks
 * the boards; what both need to agree on is here.
 */
#include <fcntl.h>
#include <inttypes.h>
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

/* Parses ticket.items' first line: returns the price, or 0 if it is missing
 * or out of range. *gen is 0 for a lottery from before generations, *end -1
 * for one from before end times were kept here (in .BRD). */
int
lottery_parse_header(const char *line, unsigned *gen, int64_t *end)
{
    int price = 0;
    unsigned g = 0;
    int64_t e = -1;
    int n = sscanf(line, "%d %u %" SCNd64, &price, &g, &e);

    if (n < 1)
        price = 0;
    if (n < 3 || e < 0)
        e = -1;
    if (gen)
        *gen = g;
    if (end)
        *end = e;
    return (price >= LOTTERY_MIN_PRICE && price <= LOTTERY_MAX_PRICE) ?
        price : 0;
}

/* When betting on the board's lottery stops, or 0 for no end time (or no
 * lottery). Lotteries held by older binaries have it in .BRD only. */
time_t
lottery_end(const boardheader_t *bh)
{
    char fn[PATHLEN], line[STRLEN];
    int64_t end = -1;
    FILE *fp;

    setbfile(fn, bh->brdname, FN_TICKET_ITEMS);
    if (!(fp = fopen(fn, "r")))
        return 0;
    if (fgets(line, sizeof(line), fp))
        lottery_parse_header(line, NULL, &end);
    fclose(fp);
    return end >= 0 ? end : time4_to_time(bh->deprecated_endgamble);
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
