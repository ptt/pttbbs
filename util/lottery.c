/*
 * lottery: the board lotteries.
 *
 *   lottery -o <board> <bet> [bm_userid]
 *     Draws the lottery of a board (mbbsd runs it when a moderator draws):
 *     pays the winners, or refunds with bet 99, and posts the result.
 *   lottery -c
 *     Lists what is wrong with the lotteries of the boards: a lottery mark
 *     (boardheader_t.lottery) that differs from the ticket files, a draw
 *     that died (ticket.end.lock left), and a lottery without valid items
 *     (ticket.items missing or with a bad price) that no one bet on.
 *   lottery -f
 *     Fixes them: the draw is put back to be drawn again (ticket.end), and
 *     the lottery without items is set aside as ticket.end.bad (or
 *     ticket.bad); nothing with bets is touched.
 *   lottery -p <days> [-a] [-n]
 *     Deletes the lotteries no one bet on that nothing happened to
 *     (ticket.*'s mtimes) for the days: closed ones, and open ones on boards
 *     without moderators, which no one can close; with -a every open one
 *     too. -n only lists them.
 *
 * mbbsd lists the lotteries (X > Hot Topics > Lottery) from the marks in
 * the board cache: hold_lottery() marks a board before its lottery opens,
 * closing it marks it closed, and -o clears the mark after the draw. A
 * board is to be marked open (BRD_LOTTERY_OPEN) while it has ticket, and
 * closed while it has ticket.end or ticket.end.lock. The byte held an unused
 * petition limit before, so run -f once when upgrading, and again if the
 * marks are suspected to be wrong. Older mbbsd left a ticket.end without
 * ticket.items when a moderator was cut off setting up a lottery.
 */
#define _UTIL_C_
#include "bbs.h"

#define MAX_ITEM          8
#define MAX_ITEM_SIZE      30
#define NARROW_ITEM_WIDTH 10
typedef long long bignum_t;

int sendalert_uid(int uid, int alert)
{
    userinfo_t *uentp = NULL;
    if ((uentp = (userinfo_t *)search_ulistn(uid, 1)))
        uentp->alerts |= alert;
    return 0;
}

// The bets of a lottery (ticket.user: "<userid> <item> <count>" lines) are
// kept in log/lottery_bets.log, which bin/rotatelog archives in adm/YYYY/,
// a line each: "<time> <board> <userid> <count> <item name>". They used to
// be posted to Security, which only admins read; the board has the result.
static void
archive_bets(const char *brdname, char betname[MAX_ITEM][MAX_ITEM_SIZE],
             int count, time4_t now)
{
    char path[PATHLEN], userid[IDLEN + 1];
    int item, num;
    FILE *in, *out;

    setbfile(path, brdname, FN_TICKET_USER);
    if (!(in = fopen(path, "r")))
        return;
    if (!(out = fopen("log/lottery_bets.log", "a"))) {
        fclose(in);
        return;
    }
    while (fscanf(in, "%12s %d %d\n", userid, &item, &num) == 3)
        fprintf(out, "%s %s %s %d %s\n", Cdate(&now), brdname, userid, num,
                item >= 0 && item < count ? betname[item] : "?");
    fclose(in);
    fclose(out);
}

static int post_result_file(const char *bname, const char *title, const char *filename, const char *author)
{
    char fname[PATHLEN];
    FILE *fp, *fin;
    int bid;
    fileheader_t fhdr;
    char dirfn[PATHLEN];
    char buf[512];
    time4_t now = (time4_t)time(NULL);

    fin = fopen(filename, "r");
    if (!fin)
        return -1;

    setbpath(fname, bname);
    stampfile(fname, &fhdr);
    fp = fopen(fname, "w");
    if (!fp) {
        fclose(fin);
        return -1;
    }

    fprintf(fp, "作者: %s 看板: %s\n標題: %s\n時間: %s\n\n", author, bname, title, ctime4(&now));
    while (fgets(buf, sizeof(buf), fin))
        fputs(buf, fp);
    fclose(fin);
    fclose(fp);

    STRLCPY(fhdr.title, title);
    STRLCPY(fhdr.owner, author);
    setbfile(dirfn, bname, FN_DIR);
    bof_actor_t sys = { .name = author };
    bof_create_post_t req = {
        .community = bname, .bbs_dir = dirfn, .bbs_header = &fhdr,
    };
    if (bof_create_post(&sys, &req, NULL) != BOF_OK) {
        // Not a post (e.g. nest.svc failed): the file written for it goes.
        unlink(fname);
        return -1;
    }
    if ((bid = getbnum(bname)) > 0)
        setbtotal(bid);
    return 0;
}

static int send_winner_mail(const char *userid, const char *title, const char *body_text)
{
    bof_bbs_mail_t hm;
    FILE *out = bof_bbs_mail_begin(&hm);
    time4_t now = (time4_t)time(NULL);

    if (!out)
        return -1;
    fprintf(out, "作者: %s 看板: %s\n標題: %s\n時間: %s\n\n", BBSMNAME "彩券", "Mail", title, ctime4(&now));
    if (body_text)
        fputs(body_text, out);
    fputc('\n', out);
    return bof_bbs_mail_to(&hm, userid, BBSMNAME "彩券", title, FILE_READ);
}

static int load_ticket_items_data(const char *direct, char betname[MAX_ITEM][MAX_ITEM_SIZE], int *pPrice)
{
    char genbuf[PATHLEN];
    FILE *fp;
    int i;
    int count = 0;

    *pPrice = 100;
    snprintf(genbuf, sizeof(genbuf), "%s/" FN_TICKET_ITEMS, direct);
    if ((fp = fopen(genbuf, "r"))) {
        if (fgets(genbuf, sizeof(genbuf), fp) && *genbuf)
            *pPrice = atoi(genbuf);
        for (i = 0; i < MAX_ITEM && fgets(betname[i], MAX_ITEM_SIZE, fp); i++) {
            chomp(betname[i]);
            count++;
        }
        fclose(fp);
    }
    return count;
}

static bignum_t load_records(const char *direct, bignum_t ticket[MAX_ITEM])
{
    FILE *fp;
    bignum_t total = 0;
    int i;

    AUTO_STR(buf, "%s/" FN_TICKET_RECORD, direct);
    if (!(fp = fopen(buf, "r")))
        return 0;
    for (i = 0; i < MAX_ITEM && fscanf(fp, "%lld ", &ticket[i]) == 1; i++)
        total += ticket[i];
    fclose(fp);
    return total;
}

static int
draw(const char *board_name, int bet, const char *bm_userid)
{
    int bid = getbnum(board_name);
    if (bid <= 0) {
        fprintf(stderr, "Error: board '%s' not found.\n", board_name);
        return 1;
    }
    boardheader_t *bh = getbcache(bid);
    const char *brdname = bh->brdname;

    char path[PATHLEN], buf[PATHLEN], outcome[PATHLEN];
    setbpath(path, brdname);

    // mbbsd renames ticket.end to ticket.end.lock before it runs this; run
    // by hand, it is done here. The flock, kept until the end, tells a
    // running draw from one that died (lottery_draw_stuck()).
    setbfile(buf, brdname, FN_TICKET_LOCK);
    setbfile(outcome, brdname, FN_TICKET_END);
    if (!dashf(buf) && rename(outcome, buf) < 0) {
        fprintf(stderr, "Error: no lottery to draw on '%s'.\n", brdname);
        return 1;
    }
    if (lottery_lock_draw(brdname) < 0) {
        fprintf(stderr, "Error: '%s' is being drawn.\n", brdname);
        return 1;
    }

    char betname[MAX_ITEM][MAX_ITEM_SIZE] = {{0}};
    int price = 100;
    int count = load_ticket_items_data(path, betname, &price);
    if (count <= 0 || ((bet < 1 || bet > count) && bet != 99)) {
        if (count <= 0)
            fprintf(stderr, "Error: no ticket items on board '%s'.\n", brdname);
        else
            fprintf(stderr, "Error: invalid winning bet %d (valid: 1..%d, or 99 for refund).\n", bet, count);
        // Not drawn: to be drawn again, not left as a draw in progress.
        rename(buf, outcome);
        return 1;
    }

    bignum_t ticket[MAX_ITEM] = {0};
    bignum_t total = load_records(path, ticket);

    FILE *fp_lock = fopen(buf, "r");
    if (!fp_lock) {
        fprintf(stderr, "Error: cannot open the lock file of '%s'.\n", brdname);
        rename(buf, outcome);
        return 1;
    }

    int win_idx = bet - 1; /* 0..count-1, or 98 for cancel/refund */
    if (bet == 99)
        win_idx = 98;

    bignum_t money = 0;
    time4_t now = (time4_t)time(NULL);

    if (win_idx != 98) {
        money = total * price;
        int forBM = (int)(money * 0.0005);
        if (forBM > 500)
            forBM = 500;
        if (forBM > 0 && bm_userid && *bm_userid) {
            int bmuid = searchuser((char *)bm_userid, NULL);
            if (bmuid > 0) {
                int oldm = moneyof(bmuid);
                deumoney(bmuid, forBM);
                int newm = moneyof(bmuid);
                AUTO_STR(reason, "%s 彩金抽成", brdname);
                char fn_pay[PATHLEN];
                sethomefile(fn_pay, bm_userid, FN_RECENTPAY);
                log_payment(fn_pay, -forBM, oldm, newm, reason, now);
            }
        }
        money = ticket[win_idx] ? (bignum_t)(money * 0.95 / ticket[win_idx]) : 9999999;
    } else {
        money = price;
        int fee = lottery_has_bets(brdname) ? price * 10 : 0;
        if (fee > 0 && bm_userid && *bm_userid) {
            int bmuid = searchuser((char *)bm_userid, NULL);
            // Debit atomically: a check then deumoney(), which stops at zero,
            // would let another login of the BM spend the money meanwhile
            // and cancel for free.
            int newm = bmuid > 0 ? deumoney_if_enough(bmuid, -fee) : -1;
            if (newm < 0) {
                fprintf(stderr, "Error: BM '%s' does not have enough money (%d < %d) for refund fee.\n",
                        bm_userid, bmuid > 0 ? moneyof(bmuid) : 0, fee);
                fclose(fp_lock);
                char end_buf[PATHLEN];
                setbfile(end_buf, brdname, FN_TICKET_END);
                rename(buf, end_buf);
                return 1;
            }
            int oldm = newm + fee;
            AUTO_STR(reason, "%s 樂透退費手續費", brdname);
            char fn_pay[PATHLEN];
            sethomefile(fn_pay, bm_userid, FN_RECENTPAY);
            log_payment(fn_pay, fee, oldm, newm, reason, now);
        }
    }

    setbfile(outcome, brdname, FN_TICKET_OUTCOME);
    FILE *fp = fopen(outcome, "w");
    if (fp) {
        int wide = 0;
        fprintf(fp, "樂透說明\n");
        while (fgets(buf, sizeof(buf), fp_lock)) {
            buf[sizeof(buf) - 1] = 0;
            fputs(buf, fp);
        }

        fprintf(fp, "\n投注情況\n");
        for (int i = 0; i < count && !wide; i++) {
            if (stream_width(betname[i]) > NARROW_ITEM_WIDTH || ticket[i] > 999999)
                wide = 1;
        }
        for (int i = 0; i < count; i++) {
            if (i % (wide ? 3 : 4) == 0)
                fputc('\n', fp);
            fprintf(fp, "%d.%-*s: %-7lld%s",
                    i + 1, (wide ? IDLEN : 8), betname[i],
                    ticket[i], wide ? " " : "");
        }
        fputs("\n\n", fp);

        if (win_idx != 98) {
            fprintf(fp,
                    "開獎時間: %s\n"
                    "開獎結果: %s\n"
                    "投注總額: %lld\n"
                    "中獎比例: %lld張/%lld張  (%f)\n"
                    "每張中獎彩券可得 %lld " MONEYNAME "\n\n",
                    Cdatelite(&now), betname[win_idx],
                    total * price,
                    ticket[win_idx], total,
                    total ? (double)ticket[win_idx] / total : (double)0,
                    money);

            fprintf(fp, "%s 開出:%s 總額:%lld 彩金/張:%lld 機率:%1.2f\n\n",
                    Cdatelite(&now), betname[win_idx], total * price, money,
                    total ? (double)ticket[win_idx] / total : (double)0);
        } else {
            fprintf(fp, "樂透取消退回: %s\n\n", Cdatelite(&now));
        }
    }
    fclose(fp_lock);

    /* Pay winners */
    setbfile(buf, brdname, FN_TICKET_USER);
    FILE *fp1 = fopen(buf, "r");
    if ((win_idx == 98 || ticket[win_idx]) && fp1) {
        int mybet, num;
        char userid[IDLEN + 1];

        while (fscanf(fp1, "%s %d %d\n", userid, &mybet, &num) != EOF) {
            if (win_idx == 98 && mybet >= 0 && mybet < count) {
                if (fp)
                    fprintf(fp, "%-*s 買了 %3d 張 %s, 退回 %5lld " MONEYNAME "\n",
                            IDLEN, userid, num, betname[mybet], money * num);
                snprintf(buf, sizeof(buf), "%s 樂透退費! $ %lld", brdname, money * num);
            } else if (mybet == win_idx) {
                if (fp)
                    fprintf(fp, "恭喜 %-*s 買了 %3d 張 %s, 獲得 %5lld " MONEYNAME "\n",
                            IDLEN, userid, num, betname[mybet], money * num);
                snprintf(buf, sizeof(buf), "%s 中獎咧! $ %lld", brdname, money * num);
            } else {
                if (fp)
                    fprintf(fp, "     %-*s 買了 %3d 張 %s\n",
                            IDLEN, userid, num, betname[mybet]);
                continue;
            }

            int uid = searchuser(userid, NULL);
            if (uid <= 0)
                continue;

            int oldm = moneyof(uid);
            deumoney(uid, money * num);
            int newm = moneyof(uid);
            const char *body;
            AUTO_STR(reason, "%s (%s x %d)",
                     win_idx == 98 ? "樂透彩退費" : "彩券中獎",
                     betname[mybet], num);
            if (win_idx == 98) {
                body = "樂透取消，投注金額已全額退回。";
            } else {
                body = "恭喜中獎！";
            }
            char fn_pay[PATHLEN];
            sethomefile(fn_pay, userid, FN_RECENTPAY);
            log_payment(fn_pay, -(money * num), oldm, newm, reason, now);

            send_winner_mail(userid, buf, body);
        }
        fclose(fp1);
    }

    if (fp) {
        fprintf(fp, "\n--\n" STR_POST_MARK "開獎站 : %s (%s)\n", BBSNAME, MYHOSTNAME);
        fclose(fp);
    }

    /* Post the result to the board; Record and Security had copies. */
    AUTO_STR(post_title, TN_ANNOUNCE " %s %s", brdname,
             win_idx != 98 ? "樂透開獎" : "樂透取消");
    post_result_file(brdname, post_title, outcome, "[彩券]");

    archive_bets(brdname, betname, count, now);
    setbfile(buf, brdname, FN_TICKET_USER);
    unlink(buf);

    setbfile(buf, brdname, FN_TICKET_RECORD);
    unlink(buf);

    // Cleared while the lock keeps a new lottery from being held.
    boardheader_t nbh;
    if (get_boardheader(&nbh, bid) > 0 && nbh.lottery) {
        nbh.lottery = 0;
        bof_edit_community_t ed = { .bbs_board_id = bid, .bbs_header = &nbh };
        if (bof_edit_community(NULL, &ed) != BOF_OK)
            fprintf(stderr, "Error: cannot clear the lottery mark of '%s'.\n", brdname);
    }

    setbfile(buf, brdname, FN_TICKET_LOCK);
    unlink(buf);

    setbfile(buf, brdname, FN_TICKET_END);
    unlink(buf);

    log_filef("log/openticket.log", "[%s] Board %s ticket opened by %s: bet=%d, total=%lld\n",
              Cdatelite(&now), brdname, bm_userid, bet, total);

    return 0;
}

// The lottery mark (BRD_LOTTERY_*) brdname should have, from its files.
static int
lottery_state(const char *brdname)
{
    char fn[PATHLEN];

    setbfile(fn, brdname, FN_TICKET);
    if (dashf(fn))
        return BRD_LOTTERY_OPEN;
    setbfile(fn, brdname, FN_TICKET_END);
    if (dashf(fn))
        return BRD_LOTTERY_CLOSED;
    setbfile(fn, brdname, FN_TICKET_LOCK);
    if (dashf(fn))
        return BRD_LOTTERY_CLOSED;
    return BRD_LOTTERY_NONE;
}

// Whether a moderator is setting up a lottery: hold_lottery() holds the lock.
static int
setting_up(const char *brdname)
{
    char fn[PATHLEN];
    int fd, busy;

    setbfile(fn, brdname, FN_TICKET_SETUP_LOCK);
    if ((fd = open(fn, O_RDONLY | O_CLOEXEC)) < 0)
        return 0;
    busy = flock(fd, LOCK_SH | LOCK_NB) < 0;
    close(fd);
    return busy;
}

// Sets aside an open or closed lottery without valid items: one no one bet
// on, since none could (show_ticket_data() offers no bet without a price).
static int
discard_broken(const char *brdname)
{
    static const char *const files[] = {
        FN_TICKET, FN_TICKET_END, FN_TICKET_ITEMS,
    };
    char fn[PATHLEN], bad[PATHLEN];
    int ret = 0;

    for (size_t i = 0; i < ARRAY_SIZE(files); i++) {
        setbfile(fn, brdname, files[i]);
        snprintf(bad, sizeof(bad), "%s.bad", fn);
        if (dashf(fn) && rename(fn, bad) < 0)
            ret = -1;
    }
    return ret;
}

// Lists (and with fix, fixes) what is wrong with the lotteries.
static int
check(int fix)
{
    int bid, marked = 0, wrong = 0, left = 0, failed = 0;

    for (bid = 1; bid <= num_boards(); bid++) {
        boardheader_t bh;
        char fn[PATHLEN];
        int want;

        if (get_boardheader(&bh, bid) <= 0 || !bh.brdname[0] ||
            (bh.brdattr & BRD_SYMBOLIC))
            continue;
        if (lottery_draw_stuck(bh.brdname)) {
            printf("%s: a draw that died\n", bh.brdname);
            wrong++;
            if (fix && lottery_unstick_draw(bh.brdname) < 0) {
                fprintf(stderr, "Error: cannot put back the draw of %s\n",
                        bh.brdname);
                failed++;
            }
        }
        setbfile(fn, bh.brdname, FN_TICKET);
        int open = dashf(fn);
        setbfile(fn, bh.brdname, FN_TICKET_END);
        if ((open || dashf(fn)) && !lottery_price(bh.brdname) &&
            !setting_up(bh.brdname)) {
            int bets = lottery_has_bets(bh.brdname);

            printf("%s: no valid items%s\n", bh.brdname,
                   bets ? ", with bets: left alone" : "");
            if (bets)
                left++;
            else
                wrong++;
            if (fix && !bets && discard_broken(bh.brdname) < 0) {
                fprintf(stderr, "Error: cannot set aside the lottery of %s\n",
                        bh.brdname);
                failed++;
            }
        }

        want = (bh.brdattr & BRD_GROUPBOARD) ? BRD_LOTTERY_NONE :
               lottery_state(bh.brdname);
        marked += !!want;
        // A mark set by hold_lottery() before the lottery opens is kept.
        if (want == bh.lottery || (!want && setting_up(bh.brdname)))
            continue;
        printf("%s: lottery mark %d -> %d\n", bh.brdname, bh.lottery, want);
        wrong++;
        if (!fix)
            continue;
        bh.lottery = want;
        bof_edit_community_t ed = { .bbs_board_id = bid, .bbs_header = &bh };
        if (bof_edit_community(NULL, &ed) != BOF_OK) {
            fprintf(stderr, "Error: cannot write the header of %s\n",
                    bh.brdname);
            failed++;
        }
    }
    printf("%d boards with a lottery; %d problems %s, %d failed, "
           "%d left alone.\n", marked, wrong - failed,
           fix ? "fixed" : "found", failed, left);
    return failed || (!fix && wrong) ? 1 : 0;
}

// When anything last happened to the lottery of brdname.
static time_t
last_change(const char *brdname)
{
    static const char *const files[] = {
        FN_TICKET, FN_TICKET_END, FN_TICKET_ITEMS, FN_TICKET_RECORD,
        FN_TICKET_USER,
    };
    char fn[PATHLEN];
    time_t last = 0, t;

    for (size_t i = 0; i < ARRAY_SIZE(files); i++) {
        setbfile(fn, brdname, files[i]);
        if ((t = dasht(fn)) > last)
            last = t;
    }
    return last;
}

static int
has_moderators(const boardheader_t *bh)
{
    for (int m = 0; m < MAX_BMs; m++)
        if (bh->moderators[m].unum > 0)
            return 1;
    return 0;
}

// Closes an open lottery as close_ticket() in mbbsd does: under the lock
// bets take (an flock on the board directory), if still without bets.
static int
close_unbet(const char *brdname)
{
    char dir[PATHLEN], tk[PATHLEN], end[PATHLEN];
    int fd, ret = -1;

    setbpath(dir, brdname);
    setbfile(tk, brdname, FN_TICKET);
    setbfile(end, brdname, FN_TICKET_END);
    if ((fd = open(dir, O_RDONLY | O_CLOEXEC)) < 0)
        return -1;
    if (flock(fd, LOCK_EX) == 0 && !lottery_has_bets(brdname) && !dashf(end))
        ret = rename(tk, end);
    close(fd);
    return ret;
}

// Deletes the lotteries without bets left for the days: closed ones, and
// open ones on boards without moderators (no one can close or draw them),
// or with all_open every open one.
static int
prune(int days, int all_open, int dry)
{
    static const char *const files[] = {
        FN_TICKET_ITEMS, FN_TICKET_RECORD, FN_TICKET_USER,
    };
    time_t now_t = time(NULL);
    int bid, pruned = 0, failed = 0;

    for (bid = 1; bid <= num_boards(); bid++) {
        boardheader_t bh;
        char tk[PATHLEN], end[PATHLEN], lock[PATHLEN], fn[PATHLEN];
        int fd, is_open;

        if (get_boardheader(&bh, bid) <= 0 || !bh.brdname[0] ||
            (bh.brdattr & BRD_SYMBOLIC))
            continue;
        setbfile(tk, bh.brdname, FN_TICKET);
        setbfile(end, bh.brdname, FN_TICKET_END);
        setbfile(lock, bh.brdname, FN_TICKET_LOCK);
        is_open = dashf(tk);
        if ((is_open ? !all_open && has_moderators(&bh) : !dashf(end)) ||
            lottery_has_bets(bh.brdname) ||
            now_t - last_change(bh.brdname) < (time_t)days * DAY_SECONDS)
            continue;
        printf("%s: %s, untouched for %ld days, no bets%s\n", bh.brdname,
               !is_open ? "closed" : has_moderators(&bh) ? "open" :
               "open without moderators",
               (long)((now_t - last_change(bh.brdname)) / DAY_SECONDS),
               dry ? "" : ": deleted");
        if (dry) {
            pruned++;
            continue;
        }
        if (is_open && close_unbet(bh.brdname) < 0) {
            fprintf(stderr, "Error: cannot close the lottery of %s\n",
                    bh.brdname);
            failed++;
            continue;
        }
        // Taken as a draw would take it, so no draw starts meanwhile.
        if (dashf(lock) || rename(end, lock) < 0 ||
            (fd = lottery_lock_draw(bh.brdname)) < 0) {
            fprintf(stderr, "Error: %s is being drawn\n", bh.brdname);
            failed++;
            continue;
        }
        for (size_t i = 0; i < ARRAY_SIZE(files); i++) {
            setbfile(fn, bh.brdname, files[i]);
            unlink(fn);
        }
        unlink(lock);
        close(fd);
        pruned++;
        if (bh.lottery) {
            bh.lottery = 0;
            bof_edit_community_t ed = {
                .bbs_board_id = bid, .bbs_header = &bh };
            if (bof_edit_community(NULL, &ed) != BOF_OK)
                fprintf(stderr, "Error: cannot clear the lottery mark of %s\n",
                        bh.brdname);
        }
    }
    printf("%d lotteries %s, %d failed.\n", pruned,
           dry ? "to delete" : "deleted", failed);
    return failed ? 1 : 0;
}

static void
usage(const char *prog)
{
    fprintf(stderr,
            "Usage: %s -o <board> <winning_bet_number (1..8 or 99)> [bm_userid]\n"
            "       %s -c     list what is wrong with the lotteries\n"
            "       %s -f     fix it\n"
            "       %s -p <days> [-a] [-n]\n"
            "                 delete the lotteries without bets left for the\n"
            "                 days, closed or on boards without moderators\n"
            "                 (-a: open ones too; -n: only list them)\n",
            prog, prog, prog, prog);
}

int
main(int argc, char **argv)
{
    const char *mode = argc > 1 ? argv[1] : "";

    int days = argc > 2 ? atoi(argv[2]) : 0;
    int all_open = 0, dry = 0, bad = 0;

    for (int i = 3; !strcmp(mode, "-p") && i < argc; i++) {
        if (!strcmp(argv[i], "-a"))
            all_open = 1;
        else if (!strcmp(argv[i], "-n"))
            dry = 1;
        else
            bad = 1;
    }
    if (!strcmp(mode, "-o") ? (argc < 4 || argc > 5) :
        !strcmp(mode, "-p") ? (days <= 0 || bad) :
        (strcmp(mode, "-c") && strcmp(mode, "-f")) || argc != 2) {
        usage(argv[0]);
        return 2;
    }
    if (chdir(BBSHOME) != 0) {
        perror(BBSHOME);
        return 1;
    }
    attach_SHM();

    if (!strcmp(mode, "-o"))
        return draw(argv[2], atoi(argv[3]), argc > 4 ? argv[4] : "");
    if (!strcmp(mode, "-p"))
        return prune(days, all_open, dry);
    return check(!strcmp(mode, "-f"));
}
