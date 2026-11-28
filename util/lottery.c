/*
 * lottery: the board lotteries.
 *
 *   lottery -o <board> <bet> [bm_userid]
 *     Draws the lottery of a board (mbbsd runs it when a moderator draws):
 *     pays the winners, or refunds with bet 99, and posts the result.
 *   lottery -c
 *     Lists the boards whose lottery mark (boardheader_t.lottery) differs
 *     from their ticket files.
 *   lottery -f
 *     Sets those marks from the files.
 *
 * mbbsd lists the lotteries (X > Hot Topics > Lottery) from the marks in
 * the board cache: hold_lottery() marks a board before its lottery opens,
 * and -o clears the mark after the draw. A board is to be marked while it
 * has ticket, ticket.end or ticket.end.lock. The byte held an unused
 * petition limit before, so run -f once when upgrading, and again if the
 * marks are suspected to be wrong.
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
    home_mail_t hm;
    FILE *out = home_mail_begin(&hm, userid);
    time4_t now = (time4_t)time(NULL);

    if (!out)
        return -1;
    fprintf(out, "作者: %s 看板: %s\n標題: %s\n時間: %s\n\n", BBSMNAME "彩券", "Mail", title, ctime4(&now));
    if (body_text)
        fputs(body_text, out);
    fputc('\n', out);
    return home_mail_end(&hm, BBSMNAME "彩券", title, FILE_READ);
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

    char path[PATHLEN];
    setbpath(path, brdname);

    char betname[MAX_ITEM][MAX_ITEM_SIZE] = {{0}};
    int price = 100;
    int count = load_ticket_items_data(path, betname, &price);
    if (count <= 0) {
        fprintf(stderr, "Error: no ticket items on board '%s'.\n", brdname);
        return 1;
    }

    if ((bet < 1 || bet > count) && bet != 99) {
        fprintf(stderr, "Error: invalid winning bet %d (valid: 1..%d, or 99 for refund).\n", bet, count);
        return 1;
    }

    bignum_t ticket[MAX_ITEM] = {0};
    bignum_t total = load_records(path, ticket);

    char buf[PATHLEN], outcome[PATHLEN];
    setbfile(buf, brdname, FN_TICKET_LOCK);
    FILE *fp_lock = fopen(buf, "r");
    if (!fp_lock) {
        setbfile(buf, brdname, FN_TICKET_END);
        fp_lock = fopen(buf, "r");
        if (!fp_lock) {
            fprintf(stderr, "Error: neither lock file nor end file exists for '%s'.\n", brdname);
            return 1;
        }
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
        int fee = price * 10;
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
        bof_edit_community_t ed = { .bbs_id = bid, .bbs_header = &nbh };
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

static int
has_lottery(const char *brdname)
{
    static const char *const files[] = {
        FN_TICKET, FN_TICKET_END, FN_TICKET_LOCK,
    };
    char fn[PATHLEN];

    for (size_t i = 0; i < ARRAY_SIZE(files); i++) {
        setbfile(fn, brdname, files[i]);
        if (dashf(fn))
            return 1;
    }
    return 0;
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

// Lists (and with fix, sets) the lottery marks that differ from the files.
static int
check_marks(int fix)
{
    int bid, marked = 0, wrong = 0, failed = 0;

    for (bid = 1; bid <= num_boards(); bid++) {
        boardheader_t bh;
        int want;

        if (get_boardheader(&bh, bid) <= 0 || !bh.brdname[0])
            continue;
        want = !(bh.brdattr & (BRD_GROUPBOARD | BRD_SYMBOLIC)) &&
               has_lottery(bh.brdname);
        marked += want;
        // A mark set by hold_lottery() before the lottery opens is kept.
        if (!want == !bh.lottery || (!want && setting_up(bh.brdname)))
            continue;
        printf("%s: %d -> %d\n", bh.brdname, bh.lottery, want);
        wrong++;
        if (!fix)
            continue;
        bh.lottery = want;
        bof_edit_community_t ed = { .bbs_id = bid, .bbs_header = &bh };
        if (bof_edit_community(NULL, &ed) != BOF_OK) {
            fprintf(stderr, "Error: cannot write the header of %s\n",
                    bh.brdname);
            failed++;
        }
    }
    printf("%d boards with a lottery; %d marks %s, %d failed.\n", marked,
           wrong - failed, fix ? "fixed" : "wrong", failed);
    return failed || (!fix && wrong) ? 1 : 0;
}

static void
usage(const char *prog)
{
    fprintf(stderr,
            "Usage: %s -o <board> <winning_bet_number (1..8 or 99)> [bm_userid]\n"
            "       %s -c     list the wrong lottery marks\n"
            "       %s -f     fix them\n", prog, prog, prog);
}

int
main(int argc, char **argv)
{
    const char *mode = argc > 1 ? argv[1] : "";

    if (!strcmp(mode, "-o") ? (argc < 4 || argc > 5) :
        (strcmp(mode, "-c") && strcmp(mode, "-f")) || argc != 2) {
        usage(argv[0]);
        return 2;
    }
    if (chdir(BBSHOME) != 0) {
        perror(BBSHOME);
        return 1;
    }
    attach_SHM();
    resolve_boards();

    if (!strcmp(mode, "-o"))
        return draw(argv[2], atoi(argv[3]), argc > 4 ? argv[4] : "");
    return check_marks(!strcmp(mode, "-f"));
}
