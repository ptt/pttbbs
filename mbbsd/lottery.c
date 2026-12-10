#include <inttypes.h>
#include "bbs.h"

#define MAX_ITEM	8	//最大 彩券項目(item) 個數
#define MAX_ITEM_SIZE	30	//最大 每一項目名字長度
#define MAX_ITEM_INPUT_LEN  9   //最大 每一項目(手動輸入時)名字長度
#define MAX_SUBJECT_LEN 650	//8*81 = 648 最大 主題長度
#define NARROW_ITEM_WIDTH   8   // old (narrow) item width

#ifndef GAMBLE_ACTION_DELAY_US
#define GAMBLE_ACTION_DELAY_US  (0) // 每個動作之前的 delay
#endif

// Use "%lld" format string whenever you access variables in bignum_t.
typedef long long bignum_t;

static bignum_t
load_ticket_record(const char *direct, bignum_t ticket[])
{
    FILE *fp;
    int i;
    bignum_t total = 0;

    AUTO_STR(buf, "%s/" FN_TICKET_RECORD, direct);
    if (!(fp = fopen(buf, "r")))
	return 0;
    for (i = 0; i < MAX_ITEM && fscanf(fp, "%lld ", &ticket[i]) == 1; i++)
	total += ticket[i];

    fclose(fp);
    return total;
}

/* The price in ticket.items' first line, or 0 for a broken file, with no
 * lottery to buy into or draw. *gen, if given, gets the generation. */
static int
parse_ticket_header(const char *line, unsigned *gen)
{
    return lottery_parse_header(line, gen, NULL);
}

/* Shows a lottery: returns its item count, negated once betting is closed,
 * or 0 if there is none to buy into or draw. *price gets its price, 0 if
 * ticket.items was read but is broken, or -1 if it could not be opened. */
static int
show_ticket_data(char betname[MAX_ITEM][MAX_ITEM_SIZE],
                 const char *direct, int *price, unsigned *pgen,
                 const boardheader_t * bh)
{
    int i, count, wide = 0, end = 0;
    FILE *fp;
    char            genbuf[256];
    bignum_t total = 0, ticket[MAX_ITEM] = {0};

    clear();
    if (bh) {
	SNPRINTF(genbuf, "%s 樂透", bh->brdname);
	time_t end = lottery_end(bh), cur = time4_to_time(now);
	if (end > cur && end - cur < 3600) {
	    showtitle(genbuf, TEMPFORMAT(25, "截止倒數 %d 秒", (int)(end - cur)));
	} else
	    showtitle(genbuf, BBSNAME);
    } else
	showtitle(BBSMNAME "彩券", BBSNAME);
    move(2, 0);
    *price = -1;
    SNPRINTF(genbuf, "%s/" FN_TICKET_ITEMS, direct);
    if (!(fp = fopen(genbuf, "r"))) {
	outs("\n目前並沒有舉辦樂透\n");
	SNPRINTF(genbuf, "%s/" FN_TICKET_OUTCOME, direct);
	more(genbuf, NA);
	return 0;
    }
    if (pgen)
	*pgen = 0;
    *price = 0;
    if (fgets(genbuf, sizeof(genbuf), fp))
	*price = parse_ticket_header(genbuf, pgen);
    if (!*price) {
	// Malformed or absent price line: treat as no open lottery rather than
	// charging a bogus price (and later dividing by zero at money/price),
	// and say so.
	outs("\n樂透的設定有誤，目前無法投注或開獎，請洽板主或站長。\n");
	fclose(fp);
	return 0;
    }
    for (count = 0; count < MAX_ITEM; count++) {
	if (!fgets(betname[count], MAX_ITEM_SIZE, fp))
	    break;
	chomp(betname[count]);
    }
    fclose(fp);

    prints(ANSI_COLOR(32) "站規:" ANSI_RESET
     " 1.可購買以下不同類型的彩券。每張要花 " ANSI_COLOR(32) "%d"
	 ANSI_RESET " " MONEYNAME "。\n"
"      2.%s\n"
"      3.開獎時只有一種彩券中獎, 有購買該彩券者, 則可依購買的張數均分總彩金。\n"
"      4.每筆獎金由系統抽取 5%% 之稅金%s。\n"
"      5." ANSI_COLOR(1;31) "如遇系統故障造成帳號回溯等各種問題，"
	 "原則上不予以賠償，風險自擔。" ANSI_RESET "\n"
	    ANSI_COLOR(32) "%s:" ANSI_RESET, *price,
	   bh ? "此樂透由板主負責舉辦並決定開獎時間結果, 站方不管, 結果自負。" :
	        "系統每天 2:00 11:00 16:00 21:00 開獎。",
	   bh ? ", 其中 0.05% 分給開獎板主, 最多 500" : "",
	   bh ? "板主自訂規則及說明" : "前幾次開獎結果");

    SNPRINTF(genbuf, "%s/" FN_TICKET, direct);
    if (!dashf(genbuf)) {
	SNPRINTF(genbuf, "%s/" FN_TICKET_END, direct);
	end = 1;
    }
    show_file(genbuf, 8, -1, SHOWFILE_ALLOW_ALL);
    move(15, 0); clrtobot();
    outs(ANSI_COLOR(1;32) "目前投注狀況:" ANSI_RESET "\n");

    total = load_ticket_record(direct, ticket);

    for (i = 0; i < count && !wide; i++) {
        if (stream_width(betname[i]) > NARROW_ITEM_WIDTH ||
            ticket[i] > 999999)
            wide = 1;
    }

    for (i = 0; i < count; i++) {
        prints(ANSI_COLOR(0;1) "%d."
               ANSI_COLOR(0;33)"%-*s: "
               ANSI_COLOR(1;33)"%-7lld%s",
               i + 1, (wide ? IDLEN : 8), betname[i],
               ticket[i], wide ? " " : "");
        if (wide) {
            if (i % 3 == 2)
                outc('\n');
        } else {
            if (i % 4 == 3)
                outc('\n');
        }
    }
    prints(ANSI_RESET "\n已投注總額: "
           ANSI_COLOR(1;33) "%lld" ANSI_RESET, total * (*price));
    if (end) {
	outs("，已經截止投注\n");
	return -count;
    }
    return count;
}

static unsigned
current_ticket_generation(const char *direct)
{
    FILE *fp;
    char genbuf[256];
    unsigned gen = 0;

    SNPRINTF(genbuf, "%s/" FN_TICKET_ITEMS, direct);
    if ((fp = fopen(genbuf, "r"))) {
	if (fgets(genbuf, sizeof(genbuf), fp))
	    parse_ticket_header(genbuf, &gen);
	fclose(fp);
    }
    return gen;
}

// Serialize a buyer recording a bet against a BM installing or clearing a
// lottery. The lock is the board directory -- a stable inode, unlike the
// ticket.* files that hold_lottery() renames and unlinks (an flock on a file
// that is unlinked and re-created gives no mutual exclusion). Returns an fd
// for unlock_ticket(), or -1 if the lock could not be taken.
static int
lock_ticket(const char *direct)
{
    int fd = open(direct, O_RDONLY);
    if (fd < 0)
	return -1;
    int r;
    while ((r = flock(fd, LOCK_EX)) < 0 && errno == EINTR)
	;
    if (r < 0) {
	close(fd);
	return -1;
    }
    return fd;
}

static void
unlock_ticket(int fd)
{
    if (fd >= 0)
	close(fd);  // releasing the fd releases the flock
}

/* Closes brdname's open lottery (ticket -> ticket.end) under the lottery
 * lock, so no buyer records into it afterwards: a draw then sees every
 * bet. Returns 1 when it closes it, 0 when it was not open, -1 if the
 * lock can't be taken or the rename fails. */
static int
close_ticket(const char *brdname)
{
    char dir[PATHLEN], fn_ticket[PATHLEN], fn_ticket_end[PATHLEN];

    setbpath(dir, brdname);
    setbfile(fn_ticket, brdname, FN_TICKET);
    setbfile(fn_ticket_end, brdname, FN_TICKET_END);
    int lkfd = lock_ticket(dir);
    if (lkfd < 0)
	return -1;
    int r = rename(fn_ticket, fn_ticket_end) == 0 ? 1 : errno == ENOENT ? 0 : -1;
    unlock_ticket(lkfd);
    return r;
}

static int
append_ticket_record(const char *direct, int ch, int n, int count,
                     unsigned paid_gen)
{
    FILE *fp;
    bignum_t ticket[8] = {0};
    int i, lkfd, ret = -1;
    char genbuf[256];

    // Hold the per-board lottery lock across the whole record: the checks
    // that the lottery is still open and is the one the buyer paid into,
    // the first-bet file creation, and both the ticket.user append and the
    // ticket.data update. Closing a lottery (close_ticket()) and installing
    // a new one (hold_lottery()) take the same lock, so a bet is either
    // recorded before the close, and drawn with the rest, or refused and
    // refunded by the caller. A draw needs a closed lottery, so it doesn't
    // take the lock.
    lkfd = lock_ticket(direct);
    if (lkfd < 0)
	return -1;  // can't serialize against a close or re-hold; refund

    SNPRINTF(genbuf, "%s/" FN_TICKET, direct);
    if (!dashf(genbuf))
	goto out;

    // Reject the purchase if this is no longer the lottery the buyer paid
    // into: hold_lottery() stamps each lottery with a fresh generation id in
    // ticket.items, so a changed id (even one that reused the same price)
    // means the ticket would be settled by a different lottery than it was
    // bought in -- the caller refunds instead of recording it.
    if (current_ticket_generation(direct) != paid_gen)
	goto out;

    SNPRINTF(genbuf, "%s/" FN_TICKET_RECORD, direct);

    if (!dashf(genbuf)) {
	// Not creat(), which truncates: during a rolling restart an old
	// binary may have just created and written it.
	int cfd = open(genbuf, O_WRONLY | O_CREAT, S_IRUSR | S_IWUSR);
	if (cfd >= 0)
	    close(cfd);
    }

    if (!(fp = fopen(genbuf, "r+")))
	goto out;
    // ticket.data's own flock too, which is all binaries from before the
    // board lock take: during a rolling restart they still buy.
    flock(fileno(fp), LOCK_EX);

    // ticket.user only once ticket.data is open: a buyer listed there is
    // paid at the draw, so a refunded one must not be.
    SNPRINTF(genbuf, "%s/" FN_TICKET_USER, direct);
    if (file_appendf(genbuf, "%s %d %d\n", cuser.userid, ch, n) < 0) {
	fclose(fp);
	goto out;
    }

    for (i = 0; i < MAX_ITEM; i++)
	if (fscanf(fp, "%lld ", &ticket[i]) != 1)
	    break;
    ticket[ch] += n;

    ftruncate(fileno(fp), 0);
    rewind(fp);
    for (i = 0; i < count; i++)
	fprintf(fp, "%lld ", ticket[i]);
    fflush(fp);

    fclose(fp);  // and its flock
    ret = 0;
out:
    unlock_ticket(lkfd);
    return ret;
}

/* Asks how many tickets to buy at price each: the number, or 0 if none, or
 * if the money isn't there. ticket() charges for them. */
static int
buy_ticket_ui(int price)
{
    int             num = 0;
    char            buf[5];

    // XXX defaults to 1?
    getdata_str(b_lines - 1, 0, "要買多少份呢:",
		buf, sizeof(buf), NUMECHO, "1");
    num = atoi(buf);
    if (num < 1)
	return 0;

    reload_money();
    if (cuser.money/price < num) {
	vmsg("現金不夠 !!!");
	return 0;
    }
    return num;
}

static int stop_gamble(void);

#define lockreturn0(unmode, state) if(lockutmpmode(unmode, state)) return 0
int
ticket(int bid)
{
    int             ch, end = 0;
    int	            n, price, count; /* 購買張數、單價、選項數 */
    char            path[128], fn_ticket[PATHLEN];
    char            betname[MAX_ITEM][MAX_ITEM_SIZE];
    boardheader_t  *bh = NULL;
    unsigned        paid_gen = 0;

    // No scripting.
    vkey_purge();
    usleep(2.5 * GAMBLE_ACTION_DELAY_US);   // delay longer

    if (bid <= 0)
        return -1;

    STATINC(STAT_GAMBLE);
    bh = getbcache(bid);
    setbpath(path, bh->brdname);
    setbfile(fn_ticket, bh->brdname, FN_TICKET);
    currbid = bid;

    lockreturn0(TICKET, LOCK_MULTI);
    while (1) {
	count = show_ticket_data(betname, path, &price, &paid_gen, bh);
	if (count <= 0) {
	    pressanykey();
	    break;
	}
	move(20, 0);
        vkey_purge();
	reload_money();
	prints("現有 " MONEYNAME ": " ANSI_COLOR(1;31) "%d" ANSI_RESET "\n"
               "請選擇要購買的種類(1~%d)[Q:離開]" ANSI_RESET ":",
               cuser.money, count);
	ch = vkey();
	/*--
	  Tim011127: a buy racing a close or a new lottery used to land in
	  the wrong lottery's records. append_ticket_record() now records
	  under the lottery lock, only into the open lottery the price was
	  read from, and refuses otherwise (ticket() refunds).
	--*/
	if (ch == 'q' || ch == 'Q')
	    break;
	outc(ch);
	ch -= '1';
	if (end || ch >= count || ch < 0)
	    continue;
	n = buy_ticket_ui(price);

	// Closed meanwhile, or past its deadline -- stop_gamble() closes it
	// then, as join_gamble() does on the way in: a buyer who waited at
	// the prompt can't bet once the result may be known. Nothing is
	// charged yet.
	syncnow();
	if (stop_gamble() || !dashf(fn_ticket))
	    goto doesnt_catch_up;

	if (n > 0) {
	    // Charge and record together, refunding if the record fails: a
	    // kick (SIGHUP) or a shutdown (SIGTERM) between them would leave
	    // the buyer charged without a bet. The receipt waits for a key,
	    // so it comes after.
	    // The debit is taken only if it is all there: pay() stops at zero,
	    // so two racing buys could both pass buy_ticket_ui()'s check and
	    // get tickets for one payment.
	    sigset_t old_set;
	    block_abort_signals(&old_set);
	    int paid = pay_if_enough(price * n, "%s彩券[種類%d,張數%d]",
				     bh->brdname, ch + 1, n) >= 0;
	    int recorded = paid && append_ticket_record(path, ch, n, count,
						       paid_gen) >= 0;
	    if (paid && !recorded)
		pay(-price * n, "投注失敗退費");
	    restore_abort_signals(&old_set);
	    if (!paid) {
		vmsg("現金不夠 !!!");
	    } else if (!recorded) {
		goto doesnt_catch_up;
	    } else {
		show_file("etc/buyticket", 5, 14, SHOWFILE_ALLOW_ALL);
		pressanykey();
		usleep(100000); // sleep 0.1s
	    }
	}
        usleep(GAMBLE_ACTION_DELAY_US);
    }
    unlockutmpmode();
    return 0;

doesnt_catch_up:
    // Closed before the charge, or refunded above when the record failed.
    vmsg("板主已經截止投注了");
    unlockutmpmode();
    return -1;
}

static void lottery_mark(int bid, int state);

int
openticket(int bid)
{
    if (!IS_ENABLED(CONFIG_LOTTERY))
        return 0;
    char            path[PATHLEN], buf[PATHLEN], outcome[PATHLEN];
    boardheader_t  *bh = getbcache(bid);
    char            betname[MAX_ITEM][MAX_ITEM_SIZE];
    int             bet, price;
    bignum_t        count;

    setbpath(path, bh->brdname);
    count = -show_ticket_data(betname, path, &price, NULL, bh);

    if (count == 0) {
	setbfile(buf, bh->brdname, FN_TICKET_ITEMS);
	if (price < 0 && dashf(buf)) {
	    // There but not opened: not known to be broken, so keep it.
	    vmsg("系統忙碌中，請稍後再試。");
	    return 0;
	}
	// A ticket.items show_ticket_data() read but found broken (its message
	// is on the screen) can be neither drawn nor refunded: ask before
	// ending the lottery, rather than end it unasked or leave the board
	// stuck. Set aside as ticket.items.bad, with ticket.user.bad (who bet
	// what, which the next lottery would clear) for a sysop, and logged.
	if (price >= 0) {
	    if (vans("要結束這期無法開獎的樂透嗎？已投注的" MONEYNAME
		     "無法退還 [y/N] ") != 'y')
		return 0;
	    char bad[PATHLEN];
	    setbfile(bad, bh->brdname, FN_TICKET_ITEMS ".bad");
	    if (rename(buf, bad) < 0) {
		vmsg("系統忙碌中，請稍後再試。");
		return 0;
	    }
	    setbfile(buf, bh->brdname, FN_TICKET_USER);
	    setbfile(bad, bh->brdname, FN_TICKET_USER ".bad");
	    rename(buf, bad);
	    bof_modlog_t log;
	    modlog(bh->brdname, NULL, bof_modlog_init(&log, "結束無法開獎的樂透"));
	}
	// No lottery (any more): drop a leftover ticket.end.
	setbfile(buf, bh->brdname, FN_TICKET_END);
	unlink(buf);
	lottery_mark(bid, BRD_LOTTERY_NONE);
        //Ptt:	有bug
        return 0;
    }
    lockreturn0(TICKET, LOCK_MULTI);
    int has_bets = lottery_has_bets(bh->brdname);

    do {
        const char *betname_sel = "取消退費";
	do {
	    getdata(20, 0, "選擇中獎的號碼(0:不開獎 99:取消退費):",
                    buf, 3, LCECHO);
	    bet = atoi(buf);
	} while ((bet < 0 || bet > count) && bet != 99);
	if (bet == 0) {
	    unlockutmpmode();
	    return 0;
	}
        if (bet == 99) {
            if (has_bets) {
                reload_money();
                if (cuser.money < price * 10) {
                    move(22, 0); clrtoeol();
                    vmsg("現金不足以支付取消退費手續費！");
                    continue;
                }
                move(22, 0); clrtoeol();
                prints(ANSI_COLOR(1;31) "請注意: 取消要扣手續費 $%d (您目前有 $%d)" ANSI_RESET,
                        price * 10, cuser.money);
            } else {
                move(22, 0); clrtoeol();
                prints(ANSI_COLOR(1;32) "目前無人投注，取消免收手續費" ANSI_RESET);
            }
        } else {
            betname_sel = betname[bet - 1];
        }
        move(20, 0); clrtoeol();
        prints("預計開獎項目: 編號:%d，名稱:%s\n", bet, betname_sel);
        getdata(21, 0, "輸入項目名稱以確認你的意識清醒(開錯無法回溯): ",
                buf, MAX_ITEM_INPUT_LEN, DOECHO);
        if (strcasecmp(buf, betname_sel) == 0) {
            SNPRINTF(buf, "%d", bet);
        } else {
            getdata(21, 0, "項目名稱不合。要改輸入項目編號嗎[y/N]? ",
                    buf, 3, LCECHO);
            if (buf[0] != 'y') {
                move(20, 0); clrtobot();
                continue;
            }
            getdata(21, 0, "輸入號碼以確認(無回溯機制，開錯責任自負):",
                    buf, 3, LCECHO);
        }
        move(21, 0); clrtoeol();
    } while (bet != atoi(buf));

    if (bet == 99 && has_bets) {
        reload_money();
        if (cuser.money < price * 10) {
            unlockutmpmode();
            vmsg("現金不足以支付取消退費手續費！");
            return 0;
        }
    }

    // before we fork to process,
    // confirm lock status is correct.
    setbfile(buf, bh->brdname, FN_TICKET_END);
    setbfile(outcome, bh->brdname, FN_TICKET_LOCK);

    if(access(outcome, 0) == 0)
    {
	unlockutmpmode();
	vmsg("已另有人開獎，系統稍後將自動公佈中獎結果於看板");
	return 0;
    }
    if(rename(buf, outcome) != 0)
    {
	unlockutmpmode();
	vmsg("無法準備開獎... 請至 " BN_BUGREPORT " 報告並附上板名。");
	return 0;

    }

    char bet_str[16];
    snprintf(bet_str, sizeof(bet_str), "%d", bet);

    pid_t pid = fork();
    if (pid < 0) {
        unlockutmpmode();
        vmsg("系統資源不足，無法執行開獎程式。");
        return 0;
    }
    if (pid == 0) {
        int devnull = open("/dev/null", O_RDWR);
        if (devnull >= 0) {
            dup2(devnull, 0);
            dup2(devnull, 1);
            dup2(devnull, 2);
            if (devnull > 2)
                close(devnull);
        }
        execl(BBSHOME "/bin/lottery", "lottery", "-o", bh->brdname, bet_str, cuser.userid, (char *)NULL);
        setbfile(buf, bh->brdname, FN_TICKET_END);
        setbfile(outcome, bh->brdname, FN_TICKET_LOCK);
        rename(outcome, buf);
        exit(1);
    }
    unlockutmpmode();
    vmsg("系統稍後將自動公佈於中獎結果看板(參加者多時要數分鐘)..");
    return 0;
}

/* Closes the board's lottery if its deadline has passed. Returns 0 if not due,
 * 1 if closed, or -1 if closing failed. */
static int
stop_gamble(void)
{
    boardheader_t  *bp = getbcache(currbid);
    assert(0<=currbid-1 && currbid-1<MAX_BOARD);
    time_t end = lottery_end(bp);
    if (!end || end > time4_to_time(now))
	return 0;

    // Past its end, so no buy either way; if the close failed, the next
    // try closes it.
    int r = close_ticket(currboard);
    if (r < 0)
	return -1;
    if (r > 0)
	lottery_mark(currbid, BRD_LOTTERY_CLOSED);
    if (bp->deprecated_endgamble) {
	bp->deprecated_endgamble = 0;
	assert(0<=currbid-1 && currbid-1<MAX_BOARD);
	save_board_header_sys(currbid, bp);
    }
    return 1;
}

int
join_gamble(int eng GCC_UNUSED, const fileheader_t * fhdr GCC_UNUSED,
            const char *direct GCC_UNUSED)
{
    if (!IS_ENABLED(CONFIG_LOTTERY))
        return DONOTHING;

    if (!HasBasicUserPerm(PERM_LOGINOK))
	return DONOTHING;
    if (stop_gamble() < 0) {
	vmsg("系統忙碌中，請稍後再試。");
	return DONOTHING;
    }
    assert(0<=currbid-1 && currbid-1<MAX_BOARD);
    ticket(currbid);
    return FULLUPDATE;
}

// The form to hold a lottery.
typedef struct {
    char title[20];
    int  price;
    int  days;          // Stops in days.
    char at[6];         // At HHMM or HH:MM; empty for the time now.
    char items[MAX_ITEM][MAX_ITEM_INPUT_LEN];
} lottery_form_t;

static const char *
lottery_price_class(int price)
{
    return price < 100 ? "迷你級" : price < 500 ? "平民級" :
           price < 1000 ? "貴族級" : price < 5000 ? "富豪級" : "傾家蕩產";
}

// Parses HHMM or HH:MM into minutes of the day, or -1.
static int
lottery_parse_at(const char *at)
{
    int h, m;
    char c;
    if (sscanf(at, "%d:%d%c", &h, &m, &c) != 2) {
        int v;
        if (strlen(at) < 3 || strspn(at, "0123456789") != strlen(at) ||
            sscanf(at, "%d", &v) != 1)
            return -1;
        h = v / 100;
        m = v % 100;
    }
    if (h < 0 || h > 23 || m < 0 || m > 59)
        return -1;
    return h * 60 + m;
}

// When the lottery of form stops, at second 0, or 0 for not stopping by
// itself (no days and no time).
static time4_t
lottery_end_time(const lottery_form_t *form)
{
    if (!form->days && !form->at[0])
        return 0;

    struct tm tm;
    localtime4_r(&now, &tm);
    tm.tm_mday += form->days;
    int at = form->at[0] ? lottery_parse_at(form->at) : -1;
    if (at >= 0) {
        tm.tm_hour = at / 60;
        tm.tm_min = at % 60;
    }
    tm.tm_sec = 0;
    tm.tm_isdst = -1;
    time_t t = mktime(&tm);
    return t > 0 ? (time4_t)t : 0;
}

static void
lottery_format_price(const vform_field_t *field GCC_UNUSED, const void *data,
                     char *buf, size_t bufsz)
{
    const lottery_form_t *form = data;
    snprintf(buf, bufsz, "%d (%s)", form->price,
             lottery_price_class(form->price));
}

// Shows when it stops, once the days are entered.
static void
lottery_format_days(const vform_field_t *field GCC_UNUSED, const void *data,
                    char *buf, size_t bufsz)
{
    const lottery_form_t *form = data;
    time4_t t = lottery_end_time(form);
    if (!t)
        strlcpy(buf, "0 (不自動截止)", bufsz);
    else if (form->days)
        snprintf(buf, bufsz, "%d 天後 (%s)", form->days, CdateHM(&t));
    else
        snprintf(buf, bufsz, "今天 (%s)", CdateHM(&t));
}

static void
lottery_format_at(const vform_field_t *field GCC_UNUSED, const void *data,
                  char *buf, size_t bufsz)
{
    const lottery_form_t *form = data;
    int at = form->at[0] ? lottery_parse_at(form->at) : -1;
    if (at >= 0)
        snprintf(buf, bufsz, "%02d:%02d", at / 60, at % 60);
    else
        strlcpy(buf, form->at, bufsz);
}

static const char *
lottery_at_validator(const vform_field_t *field GCC_UNUSED,
                     const void *val_ptr, void *priv GCC_UNUSED)
{
    const char *val = val_ptr;
    if (!val || !*val || lottery_parse_at(val) >= 0)
        return NULL;
    return "請輸入 HHMM 或 HH:MM，例如 2200";
}

static const char *
lottery_title_validator(const vform_field_t *field GCC_UNUSED,
                        const void *val_ptr, void *priv GCC_UNUSED)
{
    const char *val = val_ptr;
    return (val && *val) ? NULL : "請輸入樂透主題";
}

static const char *
lottery_form_validator(const vform_def_t *def GCC_UNUSED, const void *data,
                       void *priv GCC_UNUSED)
{
    const lottery_form_t *form = data;
    int n = 0;
    for (int i = 0; i < MAX_ITEM; i++)
        if (form->items[i][0])
            n++;
    if (n < 2)
        return "至少需要 2 個彩券項目";
    time4_t t = lottery_end_time(form);
    if (t && !time4_gt(t, now))
        return "截止時間必須晚於現在";
    return NULL;
}

#define LOTTERY_ITEM_FIELD(n) \
    VFORM_FIELD_TEXT("項目 " #n, "彩券項目名稱 (需提供 2~8 項，可留空)", \
                     NULL, lottery_form_t, items[n - 1], 0, NULL)

static const vform_field_t lottery_fields[] = {
    VFORM_FIELD_TEXT("主題", "樂透的主題 (確定後再編輯內容)", NULL,
                     lottery_form_t, title, 0, lottery_title_validator),
    { .label = "彩券價格", .hint = "一張彩券的價格 (10~10000)",
      .type = VFORM_INT, .offset = offsetof(lottery_form_t, price),
      .size = MEMBER_SIZE(lottery_form_t, price),
      .min_val = LOTTERY_MIN_PRICE, .max_val = LOTTERY_MAX_PRICE,
      .format_fn = lottery_format_price },
    { .label = "幾天後截止", .hint = "幾天後自動截止投注 (0 且不設時刻為不自動截止)",
      .type = VFORM_INT, .offset = offsetof(lottery_form_t, days),
      .size = MEMBER_SIZE(lottery_form_t, days),
      .min_val = 0, .max_val = 365, .format_fn = lottery_format_days },
    { .label = "截止時刻", .hint = "HHMM 或 HH:MM，例如 2200 (留空為現在的時刻)",
      .type = VFORM_TEXT, .offset = offsetof(lottery_form_t, at),
      .size = MEMBER_SIZE(lottery_form_t, at),
      .validator = lottery_at_validator, .format_fn = lottery_format_at },
    LOTTERY_ITEM_FIELD(1), LOTTERY_ITEM_FIELD(2), LOTTERY_ITEM_FIELD(3),
    LOTTERY_ITEM_FIELD(4), LOTTERY_ITEM_FIELD(5), LOTTERY_ITEM_FIELD(6),
    LOTTERY_ITEM_FIELD(7), LOTTERY_ITEM_FIELD(8),
};

static const vform_def_t lottery_form_def = {
    .title = "舉辦樂透",
    .subtitle = "設定主題項目後按 ^X, 儲存後再編輯說明內容, ^C q 放棄跳出。",
    .mode = VFORM_MODE_INPLACE,
    .fields = lottery_fields,
    .num_fields = ARRAY_SIZE(lottery_fields),
    .form_validator = lottery_form_validator,
    .submit_prompt = "確定設定並開始編輯樂透內容嗎？[Y/n] ",
};

/* A lottery is open, closed and awaiting its draw, or being drawn. */
static int
lottery_in_progress(const char *brdname)
{
    char fn[PATHLEN];

    setbfile(fn, brdname, FN_TICKET);
    if (dashf(fn))
	return 1;
    setbfile(fn, brdname, FN_TICKET_END);
    if (dashf(fn))
	return 1;
    setbfile(fn, brdname, FN_TICKET_LOCK);
    return dashf(fn);
}

/* Sets the lottery mark (BRD_LOTTERY_*) of board bid, which x_lotteries()
 * and the board list go by. */
static void
lottery_mark(int bid, int state)
{
    boardheader_t *bp = getbcache(bid);

    assert(0<=bid-1 && bid-1<MAX_BOARD);
    if (bp->lottery == state)
	return;
    bp->lottery = state;
    save_board_header_sys(bid, bp);
}

int
hold_lottery(void)
{
    if (!IS_ENABLED(CONFIG_LOTTERY))
        return DONOTHING;
    char            fn_ticket[128], fn_ticket_end[128], genbuf[128], msg[256] = "",
                    yn[10] = "";
    char tmp[128], fn_setup[PATHLEN];
    boardheader_t  *bp = getbcache(currbid);
    int             i;
    FILE           *fp = NULL;

    assert(0<=currbid-1 && currbid-1<MAX_BOARD);
    if (!CBRD_IS_BM())
	return 0;
    if (bp->brdattr & BRD_NOCREDIT ) {
        vmsg("本看板目前被設定為發文無獎勵，無法使用樂透");
        return 0;
    }

    setbfile(fn_ticket, currboard, FN_TICKET);
    setbfile(fn_ticket_end, currboard, FN_TICKET_END);
    setbfile(genbuf, currboard, FN_TICKET_LOCK);
    // Staged apart from ticket.end ("closed, awaiting the draw"), so a setup
    // cut short leaves no phantom pool.
    setbfile(fn_setup, currboard, FN_TICKET_SETUP);
    setbfile(tmp, currboard, FN_TICKET_SETUP ".items");

    if (dashf(fn_ticket)) {
	getdata(b_lines - 1, 0, "已經有舉辦樂透, "
		"是否要 [截止投注]?(N/y)：", yn, 3, LCECHO);
	if (yn[0] != 'y')
	    return FULLUPDATE;
	int r = close_ticket(currboard);
	if (r < 0) {
	    vmsg("系統忙碌中，請稍後再試。");
	    return FULLUPDATE;
	}
	if (r > 0)
	    lottery_mark(currbid, BRD_LOTTERY_CLOSED);
	bof_modlog_t log;
	modlog(currboard, NULL, bof_modlog_init(&log, "樂透截止投注"));
	if (bp->deprecated_endgamble) {
	    bp->deprecated_endgamble = 0;
	    assert(0<=currbid-1 && currbid-1<MAX_BOARD);
	    save_board_header(currbid, bp);

	}
	return FULLUPDATE;
    }
    if (dashf(fn_ticket_end)) {
	getdata(b_lines - 1, 0, "已經有舉辦樂透, "
		"是否要開獎 [否/是]?(N/y)：", yn, 3, LCECHO);
	if (yn[0] != 'y')
	    return FULLUPDATE;
        if(cpuload(NULL) > MAX_CPULOAD/4)
            {
	        vmsg("負荷過高 請於系統負荷低時開獎..");
		return FULLUPDATE;
	    }
	bof_modlog_t log;
	modlog(currboard, NULL, bof_modlog_init(&log, "樂透開獎"));
	openticket(currbid);
	return FULLUPDATE;
    } else if (dashf(genbuf)) {
	// A draw that died leaves its lock for good: put it back to draw again.
	if (lottery_draw_stuck(currboard)) {
	    if (vans("上次開獎沒有完成，要恢復成待開獎嗎？[y/N] ") != 'y')
		return FULLUPDATE;
	    if (lottery_unstick_draw(currboard) < 0) {
		vmsg("系統忙碌中，請稍後再試。");
		return FULLUPDATE;
	    }
	    bof_modlog_t log;
	    modlog(currboard, NULL, bof_modlog_init(&log, "恢復未完成的樂透開獎"));
	    vmsg("已恢復成待開獎，可以重新開獎。");
	    return FULLUPDATE;
	}
	vmsg(" 目前系統正在處理開獎事宜, 請結果出爐後再舉辦.......");
	return FULLUPDATE;
    }
    // One setup per board, under the setup lock until the lottery is live.
    // Not the lottery lock (lock_ticket()), which bets and closes wait for:
    // that one is held only to go live. Every failure goes through give_up.
    const char *why = NULL;
    int marked = 0;
    char lkpath[PATHLEN];
    int lkfd;
    setbfile(lkpath, currboard, FN_TICKET_SETUP_LOCK);
    lkfd = open(lkpath, O_RDONLY | O_CREAT | O_CLOEXEC, 0644);
    if (lkfd < 0) {
	vmsg("系統錯誤，無法舉辦樂透");
	return FULLUPDATE;
    }
    if (flock(lkfd, LOCK_EX | LOCK_NB) < 0) {
	int busy = (errno == EWOULDBLOCK);
	close(lkfd);
	vmsg(busy ? "其他板主已在處理樂透，請稍後再試"
	          : "系統錯誤，無法舉辦樂透");
	return FULLUPDATE;
    }
    if (lottery_in_progress(currboard)) {
	why = "其他板主已在處理樂透，請稍後再試";
	goto give_up;
    }
    // No lottery, so no end time: a past one left behind could close this
    // lottery as it goes live.
    if (bp->deprecated_endgamble) {
	bp->deprecated_endgamble = 0;
	assert(0<=currbid-1 && currbid-1<MAX_BOARD);
	save_board_header(currbid, bp);
    }
    lottery_form_t form = { .price = 100 };
    if (vform_run(&lottery_form_def, &form, NULL) <= 0)
	goto give_up;
    unlink(fn_setup);  // left from an aborted setup
    if (veditfile(fn_setup) < 0) {
	why = "取消舉辦樂透";
	goto give_up;
    }

    // Saved to the board once everything is set: the lottery stops
    // when it is due. Checked again after editing.
    time4_t endgamble = lottery_end_time(&form);
    if (endgamble && !time4_gt(endgamble, now)) {
	why = "截止時間已過，請重新舉辦";
	goto give_up;
    }

    if (!(fp = fopen(tmp, "w"))) {
	why = "系統錯誤，無法舉辦樂透";
	goto give_up;
    }
    unsigned gen = arc4random();
    if (!gen)
	gen = 1;
    fprintf(fp, "%d %u %" PRId64 "\n", form.price, gen,
	    endgamble ? (int64_t)time4_to_time(endgamble) : (int64_t)0);
    for (i = 0; i < MAX_ITEM; i++) {
	if (form.items[i][0])
	    fprintf(fp, "%s\n", form.items[i]);
    }
    fclose(fp);

    STRLCPY(msg, form.title);
    SNPRINTF(genbuf, "\n請到 %s 板 按'f'參與樂透!\n\n"
	     "一張 %d " MONEYNAME " (%s)\n%s%s\n",
	     currboard, form.price, lottery_price_class(form.price),
	     endgamble ? "樂透結束時間: " : "",
	     endgamble ? Cdate(&endgamble) : ""
	     );
    strcat(msg, genbuf);

    // Marked first: a lottery listed by mistake is checked out, not one
    // missed.
    lottery_mark(currbid, BRD_LOTTERY_OPEN);
    marked = 1;

    // Go live under the lottery lock, with the abort signals blocked (no
    // input until the restore), so a disconnect can't leave it half done.
    // Checked again: an older binary doesn't take the setup lock.
    char tkpath[PATHLEN];
    setbpath(tkpath, currboard);
    int tkfd = lock_ticket(tkpath);
    if (tkfd < 0) {
	why = "系統錯誤，無法舉辦樂透";
	goto give_up;
    }
    sigset_t old_set;
    block_abort_signals(&old_set);
    if (lottery_in_progress(currboard)) {
	unlock_ticket(tkfd);
	restore_abort_signals(&old_set);
	why = "其他板主已在處理樂透，請稍後再試";
	goto give_up;
    }
    // No lottery is open, so no bet is recorded into these.
    setbfile(genbuf, currboard, FN_TICKET_RECORD);
    unlink(genbuf); // Ptt: 防堵利用不同id同時舉辦樂透
    setbfile(genbuf, currboard, FN_TICKET_USER);
    unlink(genbuf); // Ptt: 防堵利用不同id同時舉辦樂透

    setbfile(genbuf, currboard, FN_TICKET_ITEMS);
    /* Tim 控制CS, 以免正在玩的user把資料已經寫進來 */
    // link() fails rather than replace a "ticket" an older binary just made.
    int live = (Rename(tmp, genbuf) == 0 && link(fn_setup, fn_ticket) == 0);
    /* 設定完才把檔名改過來 */
    if (live) {
	unlink(fn_setup);
	// The end time only once live.
	if (bp->deprecated_endgamble != endgamble) {
	    bp->deprecated_endgamble = endgamble;
	    assert(0<=currbid-1 && currbid-1<MAX_BOARD);
	    save_board_header(currbid, bp);
	}
	bof_modlog_t log;
	modlog(currboard, NULL, bof_modlog_init(&log, "舉辦樂透"));
    }
    // Unlock first: a kick held back exits at the restore.
    unlock_ticket(tkfd);
    restore_abort_signals(&old_set);
    if (!live) {
	why = "系統錯誤，無法舉辦樂透";
	goto give_up;
    }
    close(lkfd);

    // Announced outside the region: posting takes .DIR locks.
    SNPRINTF(genbuf, TN_ANNOUNCE " %s 板 開始舉辦樂透!", currboard);
    // On the board only (it used to be copied to Record too).
    post_msg(currboard, genbuf, msg, cuser.userid);

    vmsg("樂透彩券設定完成");
    return FULLUPDATE;

give_up:
    // Holding the setup lock, so the staging files are this setup's.
    unlink(fn_setup);
    unlink(tmp);
    if (marked && !lottery_in_progress(currboard))
	lottery_mark(currbid, BRD_LOTTERY_NONE);
    close(lkfd);
    if (why)
	vmsg(why);
    return FULLUPDATE;
}


// A lottery in x_lotteries().
typedef struct {
    int bid;            // index in bcache
    int closed;         // betting closed, awaiting the draw
    int price;
    bignum_t pool;
    time4_t end;        // 0 if closed or with no end time
    time4_t since;      // when it was held (its ticket file's mtime)
} lottery_entry_t;

static int
lottery_entry_cmp(const void *a, const void *b)
{
    const lottery_entry_t *x = a, *y = b;

    if (x->closed != y->closed)
	return x->closed - y->closed;
    if (!x->end != !y->end)
	return !x->end - !y->end;   // no end time last
    if (x->end != y->end)
	return time4_lt(x->end, y->end) ? -1 : 1;
    // Without an end time (or closed): the newest first.
    if (x->since != y->since)
	return time4_lt(y->since, x->since) ? -1 : 1;
    return strcasecmp(bcache[x->bid].brdname, bcache[y->bid].brdname);
}

/* Fills *e with the lottery of board bcache[bid] that the user can see.
 * Returns 0 if there is none. */
static int
lottery_entry_load(int bid, lottery_entry_t *e)
{
    boardheader_t *bh = &bcache[bid];
    char fn[PATHLEN], line[STRLEN];
    bignum_t ticket[MAX_ITEM] = {0};
    int closed, price = 0;
    FILE *fp;

    if (!bh->brdname[0] ||
	(bh->brdattr & (BRD_GROUPBOARD | BRD_SYMBOLIC)) ||
	!HasBoardPerm(bh))
	return 0;
    setbfile(fn, bh->brdname, FN_TICKET);
    closed = !dashf(fn);
    if (closed) {
	setbfile(fn, bh->brdname, FN_TICKET_END);
	if (!dashf(fn))
	    return 0;
    }
    time4_t since = dasht4(fn);
    setbfile(fn, bh->brdname, FN_TICKET_ITEMS);
    if (!(fp = fopen(fn, "r")))
	return 0;
    int64_t end = -1;
    if (fgets(line, sizeof(line), fp))
	price = lottery_parse_header(line, NULL, &end);
    fclose(fp);
    if (!price)
	return 0;
    if (end < 0)
	end = time4_to_time(bh->deprecated_endgamble);

    setbpath(fn, bh->brdname);
    *e = (lottery_entry_t) {
	.bid = bid,
	.closed = closed,
	.price = price,
	.pool = load_ticket_record(fn, ticket) * price,
	.end = closed ? 0 : time_to_time4(end),
	.since = time4_is_valid(since) ? since : 0,
    };
    // Past its end: stop_gamble() closes it on the next try to bet.
    if (e->end && !time4_gt(e->end, now)) {
	e->closed = 1;
	e->end = 0;
    }
    return 1;
}

// How long ago t was, in its largest unit: "5分鐘", "3天", ...
static const char *
lottery_age(time4_t t, char *buf, size_t size)
{
    int64_t d = t ? time4_diff(now, t) : -1;

    if (d < 0)
	snprintf(buf, size, "?");
    else if (d < 3600)
	snprintf(buf, size, "%d分鐘", (int)(d / 60));
    else if (d < DAY_SECONDS)
	snprintf(buf, size, "%d小時", (int)(d / 3600));
    else if (d < 365 * DAY_SECONDS)
	snprintf(buf, size, "%d天", (int)(d / DAY_SECONDS));
    else
	snprintf(buf, size, "%d年", (int)(d / (365 * DAY_SECONDS)));
    return buf;
}

/* Lists the lotteries on the boards the user can read: the open ones by
 * their end time, those without one newest first, then the ones awaiting
 * the draw, newest first. Only the boards marked in the board cache are
 * checked against their files. */
int
x_lotteries(void)
{
    if (!IS_ENABLED(CONFIG_LOTTERY))
	return DONOTHING;

    int i, n = 0, nboards = num_boards();
    lottery_entry_t *list = calloc(nboards > 0 ? nboards : 1, sizeof(*list));
    char path[PATHLEN];
    FILE *fp;
    int fd;

    if (!list)
	return FULLUPDATE;
    for (i = 0; i < nboards; i++) {
	if (bcache[i].lottery && lottery_entry_load(i, &list[n]))
	    n++;
    }
    if (n)
	qsort(list, n, sizeof(*list), lottery_entry_cmp);

    scratch_path(path, sizeof(path), "lotteries.XXXXXX");
    if ((fd = mkstemp(path)) < 0 || !(fp = fdopen(fd, "w"))) {
	if (fd >= 0) {
	    close(fd);
	    unlink(path);
	}
	free(list);
	vmsg("系統錯誤，請稍後再試");
	return FULLUPDATE;
    }
    fprintf(fp, ANSI_COLOR(1;33) "【進行中的樂透】" ANSI_RESET
	    " (只列出您能進入的看板，到看板按 f 參與)\n\n");
    if (!n) {
	fprintf(fp, "目前沒有進行中的樂透。\n");
    } else {
	fprintf(fp, ANSI_COLOR(1;37;44) " %-*s %-6s %6s %6s %12s  %-16s "
		ANSI_RESET "\n", IDLEN, "看板", "狀態", "已進行",
		"單價", "彩池",
		"截止時間");
	for (i = 0; i < n; i++) {
	    const lottery_entry_t *e = &list[i];
	    char age[16];

	    fprintf(fp, " %-*s %s %6s %6d %12lld  %s\n",
		    IDLEN, bcache[e->bid].brdname,
		    e->closed ? ANSI_COLOR(1;31) "待開獎" ANSI_RESET
			      : ANSI_COLOR(1;32) "投注中" ANSI_RESET,
		    lottery_age(e->since, age, sizeof(age)), e->price, e->pool,
		    e->closed ? "" : e->end ? CdateHM(&e->end) : "板主決定");
	}
    }
    fclose(fp);
    free(list);
    more(path, YEA);
    unlink(path);
    return FULLUPDATE;
}
