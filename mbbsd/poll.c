#include "bbs.h"
#include "pollsvc.h"

// XXX TODO 開票還是給獨立的 utility 或 daemon 去跑比較好

#define MAX_POLL_NR	(20)
#define MAX_POLL_PAGE	(5)
#define ITEM_PER_PAGE	(30)

static const char * const STR_bv_control = "control";	/* 投票日期 選項 */
static const char * const STR_bv_desc    = "desc";	/* 投票目的 */
static const char * const STR_bv_ballots = "ballots";	/* 投的票 (per byte) */
static const char * const STR_bv_flags   = "flags";
static const char * const STR_bv_comments= "comments";	/* 投票者的建議 */
static const char * const STR_bv_limited = "limited";	/* 私人投票 */
static const char * const STR_bv_limits  = "limits";	/* 投票資格限制 */
static const char * const STR_bv_title   = "vtitle";
static const char * const STR_bv_lock    = "vlock";
static const char * const STR_bv_logs    = "vlogs";     /* 投票紀錄 */
static const char * const STR_bv_logconf = "logconf";   /* 投票紀錄設定 */

static const char * const STR_bv_results = "results";
// Who chose not to be asked about a poll again, laid out as its flags file.
static const char * const STR_bv_skips   = "skips";

// XXX TODO use macros to sync the length of strings above?
typedef struct {
    char control [sizeof("controlXX\0") ];
    char desc    [sizeof("descXX\0")    ];
    char ballots [sizeof("ballotsXX\0") ];
    char flags   [sizeof("flagsXX\0")   ];
    char comments[sizeof("commentsXX\0")];
    char limited [sizeof("limitedXX\0") ];
    char limits  [sizeof("limitsXX\0")  ];
    char title   [sizeof("vtitleXX\0")  ];
    char lock    [sizeof("vlockXX\0")   ];
    char logs    [sizeof("vlogsXX\0")   ];
    char logconf [sizeof("logconfXX\0") ];
    char skips   [sizeof("skipsXX\0")   ];
} poll_buffer_t;

typedef struct {
    int log_id;
    int log_ip;
    int log_date;
    int log_choice;
} poll_logconf_t;

// A poll listed: a slot of the files, or (slot -1) a poll of poll.svc.
// The files keep the polls opened before CONFIG_POLL_SVC until they close.
typedef struct {
    int     slot;
    int64_t id;
    uint8_t voted;
} poll_ref_t;

#define MAX_POLL_REFS (MAX_POLL_NR * 2)

static void
pollbuf_init(poll_buffer_t *vbuf, int n)
{
    assert(vbuf);
    SNPRINTF(vbuf->ballots, "%s%d", STR_bv_ballots, n);
    SNPRINTF(vbuf->control, "%s%d", STR_bv_control, n);
    SNPRINTF(vbuf->desc, "%s%d", STR_bv_desc,    n);
    SNPRINTF(vbuf->flags, "%s%d", STR_bv_flags,   n);
    SNPRINTF(vbuf->comments, "%s%d", STR_bv_comments,n);
    SNPRINTF(vbuf->limited, "%s%d", STR_bv_limited, n);
    SNPRINTF(vbuf->limits, "%s%d", STR_bv_limits,  n);
    SNPRINTF(vbuf->title, "%s%d", STR_bv_title,   n);
    SNPRINTF(vbuf->lock, "%s%d", STR_bv_lock,    n);
    SNPRINTF(vbuf->logs, "%s%d", STR_bv_logs,    n);
    SNPRINTF(vbuf->logconf, "%s%d", STR_bv_logconf, n);
    SNPRINTF(vbuf->skips, "%s%d", STR_bv_skips, n);
}

// Removes the files of a poll but its control file and its lock. Callers
// remove the control file first, so that the poll is gone before the rest.
static void
poll_unlink_files(const poll_buffer_t *vbuf, const char *bname)
{
    const char *names[] = {
        vbuf->flags, vbuf->ballots, vbuf->desc, vbuf->limited,
        vbuf->limits, vbuf->title, vbuf->logs, vbuf->comments,
        vbuf->logconf, vbuf->skips,
    };
    char buf[PATHLEN];

    for (size_t i = 0; i < ARRAY_SIZE(names); i++) {
        setbfile(buf, bname, names[i]);
        unlink(buf);
    }
}

// The number of items in a poll's control file: 0 when it has none, or its
// head cannot be read as poll_vote_one() reads it, as for an opening not
// done or cut off at the items.
static int
poll_item_count(const poll_buffer_t *vbuf, const char *bname)
{
    char buf[PATHLEN];
    short n = 0, tickets;
    int closetime;
    FILE *fp;

    setbfile(buf, bname, vbuf->control);
    if (!(fp = fopen(buf, "r")))
        return 0;
    if (fscanf(fp, "%hd,%hd\n%d\n", &n, &tickets, &closetime) != 3)
        n = 0;
    fclose(fp);
    return n > 0 ? n : 0;
}

// The number of polls on a board: the slots with a control file, as
// b_result() closes them and poll_view_all() lists them. npolls is set to
// this rather than counted up and down, so that it follows the files: an
// opening cut off before npolls++ left a poll that b_result_one() then
// counted down. Two counts at once can still leave a stale one, until the
// next. An empty control file is not counted: older mbbsd, still running
// during an upgrade, keeps it so while the items are typed, and counts the
// poll only when they are in.
static int
poll_count(const char *bname)
{
    poll_buffer_t vbuf;
    char buf[PATHLEN];
    int i, n = 0;

    for (i = 0; i < MAX_POLL_NR; i++) {
        pollbuf_init(&vbuf, i);
        setbfile(buf, bname, vbuf.control);
        if (dashs(buf) > 0)
            n++;
    }
    return n;
}

// The person poll.svc knows the user as.
static uint64_t
poll_person(void)
{
    return mbbsd_user_actor().bbs_local_user;
}

// The open polls of a board in poll.svc, -1 if it cannot tell.
static int
poll_svc_count(const char *bname)
{
    pollsvc_brief_t list[MAX_POLL_NR];
    int bid;

    if (!IS_ENABLED(CONFIG_POLL_SVC) || (bid = getbnum(bname)) <= 0)
	return 0;
    return pollsvc_list(bid, 0, list, MAX_POLL_NR);
}

// npolls of a board: its polls in the files and in poll.svc. When poll.svc
// cannot tell, the part of the old npolls beyond the files is kept.
static int
poll_total(const boardheader_t *fhp)
{
    int files = poll_count(fhp->brdname), svc = poll_svc_count(fhp->brdname);

    if (svc < 0)
	svc = MAX(0, (int)fhp->npolls - files);
    return MIN(files + svc, UINT8_MAX);
}

// Whether the user has some poll of poll.svc on the board to vote in or
// skip. Kept a while: the title of the board asks on each redraw.
#define POLL_UNVOTED_CACHE_SECS (60)
static int unvoted_bid;
static time4_t unvoted_at;
static int unvoted;

static int
poll_svc_has_unvoted(const char *bname)
{
    int bid = getbnum(bname);

    if (bid <= 0)
	return 0;
    if (bid == unvoted_bid && time4_diff(now, unvoted_at) < POLL_UNVOTED_CACHE_SECS)
	return unvoted;
    unvoted = pollsvc_has_unvoted(bid, poll_person()) > 0;
    unvoted_bid = bid;
    unvoted_at = now;
    return unvoted;
}

// After a vote or a skip.
static void
poll_svc_forget(void)
{
    unvoted_bid = 0;
}

// The user's byte in a per-user file of a poll (flags, skips); reads only,
// unlike poll_flag().
static int
poll_user_byte(const char *bname, const char *fname)
{
    char buf[PATHLEN], flag = 0;
    int fd;

    if (usernum < 1)
        return 0;
    setbfile(buf, bname, fname);
    if ((fd = open(buf, O_RDONLY)) < 0)
        return 0;
    if (pread(fd, &flag, 1, usernum - 1) != 1)
        flag = 0;
    close(fd);
    return flag != 0;
}

static int
poll_voted(const poll_buffer_t *vbuf, const char *bname)
{
    return poll_user_byte(bname, vbuf->flags);
}

static int
poll_skipped(const poll_buffer_t *vbuf, const char *bname)
{
    return poll_user_byte(bname, vbuf->skips);
}

// Asks no more about a poll; the user may still vote in it with V.
static void
poll_skip(const poll_buffer_t *vbuf, const char *bname)
{
    char buf[PATHLEN], flag = 1;
    int fd;

    if (usernum < 1)
        return;
    setbfile(buf, bname, vbuf->skips);
    if ((fd = OpenCreate(buf, O_WRONLY)) < 0)
        return;
    pwrite(fd, &flag, 1, usernum - 1);
    close(fd);
}

// Whether the user may vote and has neither voted in nor skipped some poll
// on the board.
int
poll_has_unvoted(const char *bname)
{
    poll_buffer_t vbuf;
    char buf[PATHLEN];
    int i;

    if (!HasBasicUserPerm(PERM_LOGINOK) || usernum < 1)
        return 0;
    for (i = 0; i < MAX_POLL_NR; i++) {
        pollbuf_init(&vbuf, i);
        setbfile(buf, bname, vbuf.control);
        if (dashs(buf) > 0 && !poll_voted(&vbuf, bname) &&
            !poll_skipped(&vbuf, bname))
            return 1;
    }
    return IS_ENABLED(CONFIG_POLL_SVC) && poll_svc_has_unvoted(bname);
}

// Sets npolls of board pos from its polls, and saves it, when it has
// drifted from them, as older code could leave it.
static void
poll_repair_count(boardheader_t *fhp, int pos)
{
    int n = poll_total(fhp);

    if (fhp->npolls == n)
        return;
    fhp->npolls = n;
    if (save_board_header(pos, fhp) == -1)
        outs(ERR_BOARD_UPDATE);
}

// A file for the report of a poll, aside (it is posted through bof).
static int
poll_stampfile(char *filepath, const char *boardname GCC_UNUSED)
{
    post_draft_path(filepath, PATHLEN);
    return 0;
}

void
b_suckinfile(FILE * fp, const char *fname)
{
    FILE *sfp;
    char inbuf[256];

    if ((sfp = fopen(fname, "r"))) {

	while (fgets(inbuf, sizeof(inbuf), sfp))
	    fputs(inbuf, fp);
	fclose(sfp);
    }
}

void
b_suckinfile_invis(FILE * fp, const char *fname, const char *boardname)
{
    FILE           *sfp;

    if ((sfp = fopen(fname, "r"))) {
	char            inbuf[256];
	if(fgets(inbuf, sizeof(inbuf), sfp))
	{
	    /* first time, try if boardname revealed. */
	    char *post = mbs_strstr(inbuf, STR_POST1);
	    if(!post) post = mbs_strstr(inbuf, STR_POST2);
	    if(post)
		post = mbs_strstr(post, boardname);
	    if(post) {
		/* found releaved stuff. */
		/*
		// mosaic method 1
		while(*boardname++)
		    *post++ = '?';
		    */
		// mosaic method 2
		// Write the label to fp: post may be too close to the end of
		// inbuf to hold it.
		*post = 0;
		fputs(inbuf, fp);
		fputs("(某隱形看板)\n", fp);
	    } else
		fputs(inbuf, fp);
	    while (fgets(inbuf, sizeof(inbuf), sfp))
		fputs(inbuf, fp);
	}
	fclose(sfp);
    }
}

static void
b_count(const char *buf, int counts[], short item_num, int *total)
{
    short	    choice;
    int             fd;

    memset(counts, 0, item_num * sizeof(counts[0]));
    *total = 0;
    if ((fd = open(buf, O_RDONLY)) != -1) {
	flock(fd, LOCK_EX);	/* Thor: 防止多人同時算 */
	while (read(fd, &choice, sizeof(short)) == sizeof(short)) {
	    if (choice >= item_num)
		continue;
	    counts[choice]++;
	    (*total)++;
	}
	flock(fd, LOCK_UN);
	close(fd);
    }
}

static int
b_nonzeroNum(const char *buf)
{
    int             i = 0;
    char            inchar;
    int             fd;

    if ((fd = open(buf, O_RDONLY)) != -1) {
	while (read(fd, &inchar, 1) == 1)
	    if (inchar)
		i++;
	close(fd);
    }
    return i;
}

static void
poll_report(const char *bname, const char *post_bname, const char *fname)
{
    int bid;
    fileheader_t header;

    memset(&header, 0, sizeof(header));
    STRLCPY(header.owner, "[馬路探子]");
    SNPRINTF(header.title, "[%s] 看板 選情報導", bname);

    // The report itself is the content; bof copies it into the board.
    if (PostAddRecord(post_bname, &header, fname) >= 0)
	if ((bid = getbnum(post_bname)) > 0)
	    touchbtotal(bid);
}

static void
b_result_one(const poll_buffer_t *vbuf, boardheader_t * fh, int *total)
{
    FILE           *cfp, *tfp, *xfp;
    int             lockfd;
    char           *bname;
    char            inbuf[ANSILINELEN];
    int            *counts;
    int             people_num;
    short	    item_num = 0, junk = 0;
    char            b_control   [PATHLEN];
    char            b_report    [PATHLEN];
    char            buf		[PATHLEN];
    time4_t         closetime;

    bname = fh->brdname;

    setbfile(buf, bname, vbuf->lock);
    if((lockfd = OpenCreate(buf, O_EXCL)) < 0)
	return;
    close(lockfd);

    // XXX TODO backup poll files?

    // Read in the control file
    setbfile(b_control, bname, vbuf->control);
    cfp = fopen(b_control, "r");
    if (!cfp) {
	// cancelled since the caller looked
	setbfile(buf, bname, vbuf->lock);
	unlink(buf);
	return;
    }
    unlink(b_control);
    if (!fgets(inbuf, sizeof(inbuf), cfp))
	inbuf[0] = '\0';
    sscanf(inbuf, "%hd,%hd", &item_num, &junk);
    if (!fgets(inbuf, sizeof(inbuf), cfp) ||
	sscanf(inbuf, "%d", &closetime) != 1)
	closetime = now;	// closed now

    // A poll without items, as an opening cut off at the items leaves:
    // nothing to report, so drop it with its files and the lock.
    if (item_num <= 0) {
	fclose(cfp);
	poll_unlink_files(vbuf, bname);
	setbfile(buf, bname, vbuf->lock);
	unlink(buf);
	return;
    }

    counts = (int *)malloc(item_num * sizeof(int));

    // Flags file is used to track who had voted
    setbfile(buf, bname, vbuf->flags);
    people_num = b_nonzeroNum(buf);
    unlink(buf);

    // Ballots file is used to collect all votes
    setbfile(buf, bname, vbuf->ballots);
    b_count(buf, counts, item_num, total);
    unlink(buf);

    // Start of the report
    // Create a temp file to hold the poll report
    if (poll_stampfile(b_report, bname) < 0 ||
	(tfp = fopen(b_report, "w")) == NULL) {
	free(counts);
	fclose(cfp);
	return;
    }

    // Report: title part
    setbfile(buf, bname, vbuf->title);
    if ((xfp = fopen(buf, "r"))) {
	fgets(inbuf, sizeof(inbuf), xfp);
	fprintf(tfp, "%s\n◆ 投票名稱: %s\n\n", MSG_SEPARATOR, inbuf);
	fclose(xfp);
    }
    fprintf(tfp, "%s\n◆ 投票中止於: %s\n\n\n◆ 票選題目描述:\n\n",
	    MSG_SEPARATOR, Cdate(&closetime));
    fh->poll_close_time = now;

    // Report: description part
    setbfile(buf, bname, vbuf->desc);
    b_suckinfile(tfp, buf);
    unlink(buf);

    // Report: result part
    fprintf(tfp, "\n◆投票結果:(共有 %d 人投票,每人最多可投 %hd 票)\n",
	    people_num, junk);
    fprintf(tfp, "    選    項                                   總票數  得票率  得票分布\n");
    for (junk = 0; junk < item_num; junk++) {
	if (!fgets(inbuf, sizeof(inbuf), cfp))
	    inbuf[0] = '\0';
	chomp(inbuf);
	fprintf(tfp, "    %-42s %3d 票 %6.2f%%  %6.2f%%\n",
		strlen(inbuf) > 3 ? inbuf + 3 : "", counts[junk],
		people_num ? counts[junk] * 100.0 / people_num : 0.0,
		*total ? counts[junk] * 100.0 / *total : 0.0);
    }
    fclose(cfp);

    free(counts);

    // Report: comments part
    fprintf(tfp, "%s\n◆ 使用者建議：\n\n", MSG_SEPARATOR);
    setbfile(buf, bname, vbuf->comments);
    b_suckinfile(tfp, buf);
    unlink(buf);

    fprintf(tfp, "%s\n◆ 總票數 = %d 票\n\n", MSG_SEPARATOR, *total);

    // Report: logs part
    setbfile(buf, bname, vbuf->logs);
    if (dashf(buf)) {
	fprintf(tfp, "%s\n◆ 投票紀錄 (僅供參考) ：\n\n", MSG_SEPARATOR);
	b_suckinfile(tfp, buf);
	unlink(buf);
    }

    setbfile(buf, bname, vbuf->logconf);
    unlink(buf);

    // End of the report
    fclose(tfp);

    // Post to boards
    // On the board only: it used to be copied to Record too (unless hidden
    // or not counted), the same post twice.
    poll_report(bname, bname, b_report);

    // Reuse the report file, and append old results after it.
    tfp = fopen(b_report, "a");
    setbfile(buf, bname, STR_bv_results);
    b_suckinfile(tfp, buf);
    fclose(tfp);
    Rename(b_report, buf);

    // and the files not taken in above: title, limited, limits
    poll_unlink_files(vbuf, bname);

    // Remove the lock file
    setbfile(buf, bname, vbuf->lock);
    unlink(buf);
}

static void
b_result(boardheader_t * fh)
{
    FILE           *cfp;
    time4_t         closetime;
    int             i, total;
    char            buf[STRLEN];
    char            temp[STRLEN];
    poll_buffer_t   vbuf;

    for (i = 0; i < MAX_POLL_NR; i++) {
	pollbuf_init(&vbuf, i);
	setbfile(buf, fh->brdname, vbuf.control);
	cfp = fopen(buf, "r");
	if (!cfp)
	    continue;
	// A control file without a close time closes a day after it was
	// last written: an opening by older mbbsd keeps its control file
	// empty until the items are in. closetime must not carry over from
	// the slot before.
	if (!fgets(temp, sizeof(temp), cfp) ||
	    fscanf(cfp, "%d\n", &closetime) != 1) {
	    if (time4_add_sec(dasht4(buf), DAY_SECONDS, &closetime) < 0)
		closetime = (time4_t)UINT32_MAX;
	}
	fclose(cfp);
	if (time4_lt(closetime, now))
	    b_result_one(&vbuf, fh, &total);
    }
    // Set npolls from the polls once all are closed. This also repairs a
    // npolls that has drifted too high, as older code could leave it.
    fh->npolls = poll_total(fh);
}

static int
b_close(boardheader_t * fh)
{
    b_result(fh);
    return 1;
}

static int
b_closepolls(void)
{
    boardheader_t  *fhp;
    int             pos;
    int             total;

#ifndef BARRIER_HAS_BEEN_IN_SHM
    char    *fn_polling = ".polling";
    unsigned long  last;
    FILE           *cfp;
    /* XXX necessary to lock ? */
    if ((cfp = fopen(fn_polling, "r"))) {
	char timebuf[100];
	fgets(timebuf, sizeof(timebuf), cfp);
	sscanf(timebuf, "%lu", &last);
	fclose(cfp);
	// written with %d: keep the low 32 bits as time4_t
	if (time4_diff(now, time_to_time4(last)) <= 3600)
	    return 0;
    }
    if ((cfp = fopen(fn_polling, "w")) == NULL)
	return 0;
    fprintf(cfp, "%d\n%s\n\n", now, Cdate(&now));
    fclose(cfp);
#endif

    for (fhp = bcache, pos = 1, total = num_boards(); pos <= total; fhp++, pos++) {
	if (fhp->npolls && b_close(fhp)) {
	    if (save_board_header(pos, fhp) == -1)
		outs(ERR_BOARD_UPDATE);
	}
    }

    return 0;
}

void
auto_close_polls(void)
{
    /* 最多一天開票一次 */
    if (time4_diff(now, SHM->close_poll_time) > DAY_SECONDS) {
	b_closepolls();
	SHM->close_poll_time = now;
    }
}

static int
poll_view(const poll_buffer_t *vbuf, const char *bname)
{
    boardheader_t  *fhp;
    FILE           *fp;
    char            buf[STRLEN], genbuf[STRLEN], inbuf[STRLEN];
    short	    item_num = 0, i;
    int             num = 0, pos, *counts, total;
    time4_t         closetime = 0;
    char            ptitle[STRLEN] = "";
    char            log_reason[MODLOG_REASON_LEN];

    setbfile(buf, bname, vbuf->ballots);
    if ((num = dashs(buf)) < 0) /* file size */
	num = 0;

    setbfile(buf, bname, vbuf->title);
    move(0, 0);
    clrtobot();

    if ((fp = fopen(buf, "r"))) {
	fgets(inbuf, sizeof(inbuf), fp);
	prints("\n投票名稱: %s", inbuf);
	STRLCPY(ptitle, inbuf);
	chomp(ptitle);
	fclose(fp);
    }
    setbfile(buf, bname, vbuf->control);
    fp = fopen(buf, "r");

    // closed or cancelled since the caller looked
    if (!fp) {
	vmsg("沒有這號投票。");
	return FULLUPDATE;
    }
    fscanf(fp, "%hd,%hd\n%d\n", &item_num, &i, &closetime);
    counts = (int *)malloc(item_num * sizeof(int));

    prints("\n◆ 預知投票紀事: 目前共有 %d 票,\n"
	   "本次投票將結束於 %s\n", (int)(num / sizeof(short)),
	   Cdate(&closetime));

    /* Thor: 開放 票數 預知 */
    setbfile(buf, bname, vbuf->flags);
    prints("共有 %d 人投票\n", b_nonzeroNum(buf));

    setbfile(buf, bname, vbuf->ballots);
    b_count(buf, counts, item_num, &total);

    total = 0;

    for (i = num = 0; i < item_num; i++, num++) {
	fgets(inbuf, sizeof(inbuf), fp);
	chomp(inbuf);
	inbuf[30] = '\0';	/* truncate */
#ifdef RESTRICT_PREVIEW_VOTE_RESULTS
        if (HasUserPerm(PERM_BOARDS | PERM_GROUP_LEAD))
#endif
        {
            move(num % 15 + 6, num / 15 * 40);
            prints("  %-32s%3d 票", inbuf, counts[i]);
        }
	total += counts[i];
	if (num == 29) {
	    num = -1;
	    pressanykey();
	    move(6, 0);
	    clrtobot();
	}
    }
    fclose(fp);
    free(counts);
    pos = getbnum(bname);
    assert(0<=pos-1 && pos-1<MAX_BOARD);
    fhp = bcache + pos - 1;
    move(t_lines - 3, 0);
    prints("◆ 目前總票數 = %d 票", total);
    getdata(b_lines - 1, 0, "(A)取消投票 (B)提早開票 (C)繼續？[C] ", genbuf,
	    4, LCECHO);
    if (genbuf[0] == 'a') {
	int y = modlog_form(bname, "取消投票");
	mvprints(y, 0, "投票名稱: %s (已有 %d 票)", ptitle, total);
	if ((y = modlog_ask_reason(bname, y + 2, log_reason,
				   sizeof(log_reason))) < 0)
	    return FULLUPDATE;
	bof_modlog_t log;
	bof_modlog_init(&log, "取消投票");
	bof_modlog_add(&log, "投票", "%s (%d 票)", ptitle, total);
	y = modlog_preview(y, bname, log_reason, &log) + 1;
	getdata(y, 0, "請再次確認取消投票 (Y/N) [N] ", genbuf, 4, LCECHO);
	if (genbuf[0] != 'y')
	    return FULLUPDATE;

	setbfile(buf, bname, vbuf->control);
	unlink(buf);
	poll_unlink_files(vbuf, bname);
	fhp->npolls = poll_total(fhp);

	if (save_board_header(pos, fhp) == -1)
	    outs(ERR_BOARD_UPDATE);
	modlog(bname, log_reason, &log);
    } else if (genbuf[0] == 'b') {
	getdata(b_lines - 1, 0, "確定要提早開票嗎？開票後無法恢復 (Y/N) [N] ",
		genbuf, 4, LCECHO);
	if (genbuf[0] != 'y')
	    return FULLUPDATE;

	bof_modlog_t log;
	bof_modlog_set_field(bof_modlog_init(&log, "提早開票"), "投票", "%s", ptitle);
	modlog(bname, NULL, &log);
	b_result_one(vbuf, fhp, &total);
	fhp->npolls = poll_total(fhp);
	if (save_board_header(pos, fhp) == -1)
	    outs(ERR_BOARD_UPDATE);

	vmsg("已提早開票");
    }
    return FULLUPDATE;
}

// What poll_view() shows and does, for a poll of poll.svc: its report is
// posted by util/pollreport once it is closed.
static int
poll_svc_view(int64_t id, const char *bname)
{
    pollsvc_poll_t  p;
    boardheader_t  *fhp;
    char            genbuf[STRLEN];
    char            log_reason[MODLOG_REASON_LEN];
    int             i, num, pos, total = 0;
    time4_t         closetime;

    memset(&p, 0, sizeof(p));
    if (pollsvc_results(id, &p) < 0 || p.closed_status) {
	pollsvc_poll_free(&p);
	vmsg("沒有這號投票。");
	return FULLUPDATE;
    }
    for (i = 0; i < p.noptions; i++)
	total += p.options[i].votes;
    closetime = (time4_t)p.b.close_at;

    move(0, 0);
    clrtobot();
    prints("\n投票名稱: %s\n", p.b.title);
    prints("\n◆ 預知投票紀事: 目前共有 %d 票,\n"
	   "本次投票將結束於 %s\n", total, Cdate(&closetime));
    prints("共有 %d 人投票\n", p.voters);
    for (i = num = 0; i < p.noptions; i++, num++) {
#ifdef RESTRICT_PREVIEW_VOTE_RESULTS
        if (HasUserPerm(PERM_BOARDS | PERM_GROUP_LEAD))
#endif
        {
            move(num % 15 + 6, num / 15 * 40);
            prints("  %-32.32s%3d 票", p.options[i].text, p.options[i].votes);
        }
	if (num == 29) {
	    num = -1;
	    pressanykey();
	    move(6, 0);
	    clrtobot();
	}
    }
    pos = getbnum(bname);
    assert(0<=pos-1 && pos-1<MAX_BOARD);
    fhp = bcache + pos - 1;
    move(t_lines - 3, 0);
    prints("◆ 目前總票數 = %d 票", total);
    getdata(b_lines - 1, 0, "(A)取消投票 (B)提早開票 (C)繼續？[C] ", genbuf,
	    4, LCECHO);
    if (genbuf[0] == 'a') {
	int y = modlog_form(bname, "取消投票");
	mvprints(y, 0, "投票名稱: %s (已有 %d 票)", p.b.title, total);
	if ((y = modlog_ask_reason(bname, y + 2, log_reason,
				   sizeof(log_reason))) < 0)
	    goto done;
	bof_modlog_t log;
	bof_modlog_init(&log, "取消投票");
	bof_modlog_add(&log, "投票", "%s (%d 票)", p.b.title, total);
	y = modlog_preview(y, bname, log_reason, &log) + 1;
	getdata(y, 0, "請再次確認取消投票 (Y/N) [N] ", genbuf, 4, LCECHO);
	if (genbuf[0] != 'y')
	    goto done;
	if (pollsvc_remove(id) < 0) {
	    vmsg("系統錯誤，無法取消投票。");
	    goto done;
	}
	fhp->npolls = poll_total(fhp);
	if (save_board_header(pos, fhp) == -1)
	    outs(ERR_BOARD_UPDATE);
	modlog(bname, log_reason, &log);
    } else if (genbuf[0] == 'b') {
	getdata(b_lines - 1, 0, "確定要提早開票嗎？開票後無法恢復 (Y/N) [N] ",
		genbuf, 4, LCECHO);
	if (genbuf[0] != 'y')
	    goto done;
	if (pollsvc_close(id) < 0) {
	    vmsg("系統錯誤，無法開票。");
	    goto done;
	}
	bof_modlog_t log;
	bof_modlog_set_field(bof_modlog_init(&log, "提早開票"), "投票", "%s", p.b.title);
	modlog(bname, NULL, &log);
	fhp->npolls = poll_total(fhp);
	if (save_board_header(pos, fhp) == -1)
	    outs(ERR_BOARD_UPDATE);
	vmsg("已提早開票，結果稍後公布。");
    }
done:
    pollsvc_poll_free(&p);
    return FULLUPDATE;
}

// The title of the poll in a slot of the files, into buf.
static void
poll_file_title(const char *bname, const poll_buffer_t *vbuf, char *buf,
		size_t sz)
{
    char path[PATHLEN];
    FILE *fp;

    setbfile(path, bname, vbuf->title);
    if ((fp = fopen(path, "r"))) {
	if (!fgets(buf, sz, fp))
	    buf[0] = '\0';
	fclose(fp);
	buf[strcspn(buf, "\r\n")] = '\0';
    } else {
	strlcpy(buf, "無標題", sz);
    }
}

static int
poll_view_all(const char *bname)
{
    int             i, n = 0, bid;
    char            buf[STRLEN], genbuf[STRLEN];
    char            inbuf[80];
    poll_buffer_t   vbuf;
    poll_ref_t      refs[MAX_POLL_REFS];

    vs_hdr2("觀察投票", bname);
    move(2, 0);
    for (i = 0; i < MAX_POLL_NR; i++) {
	pollbuf_init(&vbuf, i);
	setbfile(buf, bname, vbuf.control);
	if (!dashf(buf))
	    continue;
	refs[n++] = (poll_ref_t){ .slot = i };
	poll_file_title(bname, &vbuf, inbuf, sizeof(inbuf));
	prints("(%d) %s\n", n, inbuf);
    }
    if (IS_ENABLED(CONFIG_POLL_SVC) && (bid = getbnum(bname)) > 0) {
	pollsvc_brief_t list[MAX_POLL_NR];
	int k = pollsvc_list(bid, 0, list, MAX_POLL_NR);
	for (i = 0; i < k && n < MAX_POLL_REFS; i++) {
	    refs[n++] = (poll_ref_t){ .slot = -1, .id = list[i].id };
	    prints("(%d) %s\n", n, list[i].title);
	}
    }

    if (n == 0) {
	vmsg("目前沒有投票");
	return FULLUPDATE;
    }

    SNPRINTF(buf, "要看幾號投票 [%d] ", n);
    getdata(b_lines - 1, 0, buf, genbuf, 4, LCECHO);

    // Enter alone takes the last one listed; other text (e.g. q) leaves.
    // The next screen can cancel the poll, so never show another one.
    if (genbuf[0] && !isdigit((unsigned char)genbuf[0]))
	return FULLUPDATE;
    i = genbuf[0] ? atoi(genbuf) : n;
    if (i < 1 || i > n) {
	vmsg("沒有這號投票。");
	return FULLUPDATE;
    }
    if (refs[i - 1].slot < 0)
	return poll_svc_view(refs[i - 1].id, bname);
    pollbuf_init(&vbuf, refs[i - 1].slot);
    return poll_view(&vbuf, bname);
}

static void
poll_logconf_init(poll_logconf_t *logconf) {
    memset(logconf, 0, sizeof(*logconf));
}

static const vform_field_t poll_logconf_fields[] = {
    VFORM_FIELD_BOOL("記錄投票帳號", "是否於投票時記錄投票者 ID", poll_logconf_t, log_id),
    VFORM_FIELD_BOOL("記錄投票 IP", "是否於投票時記錄投票者來源 IP", poll_logconf_t, log_ip),
    VFORM_FIELD_BOOL("記錄投票時間", "是否於投票時記錄投票確切時間", poll_logconf_t, log_date),
    VFORM_FIELD_BOOL("記錄投票選項", "是否記錄投票者的具體選擇 (記名投票)", poll_logconf_t, log_choice),
};

static const char *
validate_poll_logconf(const vform_def_t *def GCC_UNUSED, const void *data, void *priv GCC_UNUSED)
{
    const poll_logconf_t *lc = (const poll_logconf_t *)data;
    if (lc->log_id && lc->log_choice) {
        if (vans("本次投票包含帳號與選項(記名投票)，確定嗎？[y/N]: ") != 'y')
            return "已取消記名設定，請重新確認";
    }
    return NULL;
}

static const vform_def_t poll_logconf_form = {
    .title        = "投票記錄選項設定",
    // Shown with the form, which clears the screen.
    .subtitle     = "以下設定之相關規範請參閱 BoardAnnouce 板置底公告：\n"
                    "《[公告] 看板投票功能更新、相關規範公告》\n"
                    "若板主欲於投票時記錄以下任何一項資訊，請事先與看板使用者溝通，\n"
                    "並於投票前至少七日，事先公告將記錄之項目，違者將受處分。",
    .mode         = VFORM_MODE_INPLACE,
    .fields       = poll_logconf_fields,
    .num_fields   = ARRAY_SIZE(poll_logconf_fields),
    .form_validator = validate_poll_logconf,
};

// Returns 0 if cancelled.
static int
poll_logconf_ask(poll_logconf_t *logconf) {
    poll_logconf_init(logconf);
    return vform_run(&poll_logconf_form, logconf, NULL);
}

static int
poll_logconf_save(const poll_logconf_t *logconf, const char *fpath) {
    FILE *fp = fopen(fpath, "w");

    if (!fp)
	return 0;

    fprintf(fp, "%d %d %d %d", logconf->log_id, logconf->log_ip,
	    logconf->log_date, logconf->log_choice);
    fclose(fp);
    return 1;
}

static int
poll_logconf_load(const char *fpath, poll_logconf_t *logconf) {
    poll_logconf_init(logconf);

    FILE *fp = fopen(fpath, "r");
    if (!fp)
	return 0;

    if (fscanf(fp, "%d%d%d%d", &logconf->log_id, &logconf->log_ip,
    		&logconf->log_date, &logconf->log_choice) != 4) {
	poll_logconf_init(logconf);
	fclose(fp);
	return 0;
    }
    fclose(fp);
    return 1;
}

static void
print_poll_logconf_feature(int enabled, const char *feature) {
    prints("     本次投票將 %s" ANSI_RESET "記錄並公開您的 %s%s" ANSI_RESET "\n",
	   enabled ? ANSI_COLOR(1;31) "會   " : ANSI_COLOR(1;37) "不會 ",
	   enabled ? ANSI_COLOR(1;31) : ANSI_COLOR(1;37), feature);
}

static void
poll_logconf_print(const poll_logconf_t *logconf) {
    if (logconf->log_id && logconf->log_choice) {
        move(15, 5);
        prints("請特別注意 " ANSI_COLOR(1;31) "本次投票為記名投票，"
		"您的帳號與投票選項將同時被記錄並公開" ANSI_RESET);
    }

    move(18, 0);
    print_poll_logconf_feature(logconf->log_id, "帳號 (ID)");
    print_poll_logconf_feature(logconf->log_ip, "IP 位址");
    print_poll_logconf_feature(logconf->log_date, "投票的時間");
    print_poll_logconf_feature(logconf->log_choice, "投下的選項");

    vmsg("詳閱完畢後請按任意鍵繼續");
}

// The content of a file, malloc'd and NUL terminated (NULL: none).
static char *
poll_read_file(const char *path, size_t *len)
{
    FILE *fp = fopen(path, "r");
    char *buf;
    off_t sz = dashs(path);

    *len = 0;
    if (!fp)
	return NULL;
    if (sz < 0 || sz > 1024 * 1024 || !(buf = malloc(sz + 1))) {
	fclose(fp);
	return NULL;
    }
    *len = fread(buf, 1, sz, fp);
    buf[*len] = '\0';
    fclose(fp);
    return buf;
}

// Posts the announcement of a poll of poll.svc on the board (as a lottery
// is announced), and records the post in poll.svc.
static void
poll_svc_announce(const char *bname, int64_t id, const char *title,
		  const char *descpath, char (*options)[40], int noptions,
		  int tickets, time4_t closetime)
{
    char fname[PATHLEN], ptitle[TTLEN + 1];
    fileheader_t fh;
    FILE *fp;
    int i, bid;

    SNPRINTF(ptitle, TN_ANNOUNCE " 投票：%s", title);
    post_draft_path(fname, sizeof(fname));
    if (!(fp = fopen(fname, "w")))
	return;
    fprintf(fp, "作者: %s 看板: %s\n標題: %s \n", cuser.userid, bname, ptitle);
    fprintf(fp, "時間: %s\n\n", ctime4(&now));
    fprintf(fp, "◆ 投票名稱: %s\n◆ 投票截止: %s\n◆ 每人最多可投 %d 票\n\n",
	    title, Cdate(&closetime), tickets);
    fprintf(fp, "◆ 票選題目描述:\n\n");
    b_suckinfile(fp, descpath);
    fprintf(fp, "\n◆ 選項:\n\n");
    for (i = 0; i < noptions; i++)
	fprintf(fp, "    %3d) %s\n", i + 1, options[i]);
    fprintf(fp, "\n請在本看板按 V 參與投票。\n");
    fclose(fp);

    memset(&fh, 0, sizeof(fh));
    STRLCPY(fh.title, ptitle);
    STRLCPY(fh.owner, cuser.userid);
    if (PostAddRecord(bname, &fh, fname) != -1) {
	AUTO_BFILE(dir, bname, FN_DIR);
	bof_post_ref_t ref = {
	    .community = bname, .bbs_dir = dir, .bbs_header = &fh,
	};
	bof_post_id_t pid;
	if ((bid = getbnum(bname)) > 0)
	    setbtotal(bid);
	if (bof_bbs_get_post_id(&ref, &pid) == BOF_OK)
	    pollsvc_set_post(id, pid);
    }
    unlink(fname);
}

// Opens a poll in poll.svc, asking what poll_maintain() asks for the files.
static int
poll_svc_open(const char *bname, boardheader_t *fhp, int pos, bool confirmed)
{
    char            title[50], inbuf[STRLEN], buf[STRLEN], descpath[PATHLEN];
    char            (*options)[40] = NULL;
    const char     *optp[MAX_POLL_PAGE * ITEM_PER_PAGE];
    int             noptions = 0, num, page, i, done;
    poll_logconf_t  logconf;
    pollsvc_new_t   np = {0};
    char           *body = NULL;
    int64_t         id;
    time4_t         closetime;

    if (poll_total(fhp) >= MAX_POLL_NR - 1) {
	vmsg("不得舉辦過多投票");
	return FULLUPDATE;
    }
    // Asked already when choosing (M).
    if (!confirmed) {
	getdata(b_lines - 1, 0, "確定要舉辦投票嗎？ [y/N]: ", inbuf, 4, LCECHO);
	if (inbuf[0] != 'y')
	    return FULLUPDATE;
    }

    vs_hdr2("舉辦投票", bname);
    getdata(4, 0, "請輸入投票名稱:", title, sizeof(title), DOECHO);
    if (title[0] == '\0')
	STRLCPY(title, "不知名的");

    vmsg("按任何鍵開始編輯此次 [投票宗旨]");
    scratch_path(descpath, sizeof(descpath), "poll.desc");
    unlink(descpath);
    if (veditfile(descpath) == EDIT_ABORTED) {
	unlink(descpath);
	vmsg("取消此次投票");
	return FULLUPDATE;
    }

    // Back from the editor.
    vs_hdr2("舉辦投票", bname);
    mvprints(2, 0, "投票: %s", title);
    getdata(4, 0,
	    "是否限定投票者名單：(y)編輯可投票人員名單[n]任何人皆可投票:[N]",
	    inbuf, 2, LCECHO);
    if (inbuf[0] == 'y') {
	static const user_list_cfg_t cfg = {
	    .title = "私人投票名單",
	    .desc_prompt = "投票者描述：",
	    .max_entries = MAX_FRIEND,
	    .allow_wmsg = 0,
	    .allow_clean = 1,
	    .import_fn = NULL,
	};
	np.is_private = 1;
	edit_user_list(TEMP_BFILE(bname, FN_POLL_VOTERS), &cfg);

	// Back from the list.
	vs_hdr2("舉辦投票", bname);
	mvprints(2, 0, "投票: %s", title);
	mvouts(4, 0, "已設定可投票人員名單");
    }
    getdata(5, 0, "是否限定投票資格：(y)限制投票資格[n]不設限:[N]",
	    inbuf, 2, LCECHO);
    if (inbuf[0] == 'y') {
	// Registered before the poll opened, as the files have it.
	np.registered_before = time4_to_time(now);
	do {
	    getdata(6, 0, STR_LOGINDAYS "下限", inbuf, 6, DOECHO);
	} while (atoi(inbuf) < 0);
	np.min_login_days = atoi(inbuf);
    }

    if (!poll_logconf_ask(&logconf)) {
	unlink(descpath);
	vmsg("取消此次投票");
	return FULLUPDATE;
    }

    clear();
    getdata(0, 0, "此次投票進行幾天 (1~30天)？", inbuf, 4, DOECHO);
    i = atoi(inbuf);
    i = (i <= 0) ? 1 : (i > 30) ? 30 : i;
    time4_add_sec(now, (uint64_t)i * DAY_SECONDS, &closetime);

    options = calloc(MAX_POLL_PAGE * ITEM_PER_PAGE, sizeof(*options));
    if (!options) {
	unlink(descpath);
	vmsg("系統錯誤，無法舉辦投票。");
	return FULLUPDATE;
    }
    outs("\n請依序輸入選項, 按 ENTER 完成設定");
    num = page = done = 0;
    while (!done && page < MAX_POLL_PAGE) {
	if (num == 0 && page > 0) {
	    // A new page of items.
	    move(1, 0); clrtobot();
	    prints("第 %d 頁選項 (已輸入 %d 項), 按 ENTER 完成設定",
		   page + 1, page * ITEM_PER_PAGE);
	}
	if (num % 15 == 0) {
	    for (i = num; i < num + 15; ++i) {
		move((i % 15) + 2, (i / 15) * 40);
		prints(ANSI_COLOR(1;30) "%c)" ANSI_RESET " ", i + 'A');
	    }
	}
	SNPRINTF(buf, "%c) ", num + 'A');
	getdata((num % 15) + 2, (num / 15) * 40, buf, inbuf, 37, DOECHO);
	if (*inbuf) {
	    strlcpy(options[noptions++], inbuf, sizeof(options[0]));
	    num++;
	} else if (noptions > 0) {
	    done = 1;
	}
	if (num == ITEM_PER_PAGE) {
	    page++;
	    num = 0;
	}
    }
    if (noptions == 0) {
	free(options);
	unlink(descpath);
	vmsg("取消此次投票");
	return FULLUPDATE;
    }
    SNPRINTF(buf, "請問每人最多可投幾票？([1]～%d): ", noptions);
    getdata(t_lines - 3, 0, buf, inbuf, 3, DOECHO);
    i = atoi(inbuf);
    if (i <= 0 || i > noptions)
	i = 1;

    for (num = 0; num < noptions; num++)
	optp[num] = options[num];
    body = poll_read_file(descpath, &np.body_len);
    np.board = bname;
    np.title = title;
    np.body = body ? body : "";
    np.close_at = time4_to_time(closetime);
    np.max_choices = i;
    np.log_voter = logconf.log_id;
    np.log_ip = logconf.log_ip;
    np.log_time = logconf.log_date;
    np.log_choice = logconf.log_choice;
    np.noptions = noptions;
    np.options = optp;
    if (pollsvc_create(pos, poll_person(), &np, &id) < 0) {
	vmsg("系統錯誤，無法舉辦投票。");
	goto done;
    }

    fhp->npolls = poll_total(fhp);
    if (save_board_header(pos, fhp) == -1)
	outs(ERR_BOARD_UPDATE);
    bof_modlog_t log;
    bof_modlog_set_field(bof_modlog_init(&log, "舉辦投票"), "投票", "%s", title);
    modlog(bname, NULL, &log);
    poll_svc_announce(bname, id, title, descpath, options, noptions, i,
		      closetime);
    vmsg("開始投票了！");

done:
    free(body);
    free(options);
    unlink(descpath);
    return FULLUPDATE;
}

static int
poll_maintain(const char *bname)
{
    FILE           *fp = NULL;
    char            inbuf[STRLEN], buf[STRLEN];
    int             num = 0, aborted, pos, x, i;
    time4_t         closetime;
    boardheader_t  *fhp;
    char            genbuf[4];
    poll_buffer_t   vbuf;
    bool            confirmed = false;
    char            ptitle[STRLEN];

    if (!CBRD_IS_BM())
	return 0;
    if ((pos = getbnum(bname)) <= 0)
	return 0;

    assert(0<=pos-1 && pos-1<MAX_BOARD);
    fhp = bcache + pos - 1;

    // before going by npolls
    poll_repair_count(fhp, pos);

    if (fhp->npolls != 0) {

	getdata(b_lines - 1, 0,
		"(V)觀察目前投票 (M)舉辦新投票 (A)取消所有投票 (Q)繼續 [Q]",
		genbuf, 4, LCECHO);
	if (genbuf[0] == 'v')
	    return poll_view_all(bname);
	else if (genbuf[0] == 'a') {
            char log_reason[MODLOG_REASON_LEN];
            int y = modlog_form(bname, "取消所有投票");
            mvprints(y, 0, "目前共有 %d 個投票。", (int)fhp->npolls);
            if ((y = modlog_ask_reason(bname, y + 2, log_reason,
                                       sizeof(log_reason))) < 0)
                return FULLUPDATE;
            bof_modlog_t log;
            bof_modlog_init(&log, "取消所有投票 (%d 個)", (int)fhp->npolls);
            y = modlog_preview(y, bname, log_reason, &log) + 1;
            getdata(y, 0, "請再次確認取消所有投票 (Y/N) [N] ", genbuf, 4,
                    LCECHO);
            if (genbuf[0] != 'y')
                return FULLUPDATE;
            // What was there when it was done.
            bof_modlog_init(&log, "取消所有投票 (%d 個)", (int)fhp->npolls);

	    for (i = 0; i < MAX_POLL_NR; i++) {
		pollbuf_init(&vbuf, i);
		setbfile(buf, bname, vbuf.control);
		unlink(buf);
		poll_unlink_files(&vbuf, bname);
	    }
	    if (IS_ENABLED(CONFIG_POLL_SVC)) {
		pollsvc_brief_t list[MAX_POLL_NR];
		int k = pollsvc_list(pos, 0, list, MAX_POLL_NR);
		for (i = 0; i < k; i++)
		    pollsvc_remove(list[i].id);
	    }
	    // 0, unless a poll was opened meanwhile
	    fhp->npolls = poll_total(fhp);
	    if (save_board_header(pos, fhp) == -1)
		outs(ERR_BOARD_UPDATE);
	    modlog(bname, log_reason, &log);

	    return FULLUPDATE;
	} else if (genbuf[0] != 'm') {
	    return FULLUPDATE;
	}
	confirmed = true;
    }
    if (IS_ENABLED(CONFIG_POLL_SVC))
	return poll_svc_open(bname, fhp, pos, confirmed);

    x = 1;
    do {
	pollbuf_init(&vbuf, x);
	setbfile(buf, bname, vbuf.control);
	x++;
    } while (dashf(buf) && x <= MAX_POLL_NR);

    --x;
    if (x >= MAX_POLL_NR) {
	vmsg("不得舉辦過多投票");
	return FULLUPDATE;
    }

    // Asked already when choosing (M).
    if (!confirmed) {
	getdata(b_lines - 1, 0,
		"確定要舉辦投票嗎？ [y/N]: ",
		inbuf, 4, LCECHO);
	if (inbuf[0] != 'y')
	    return FULLUPDATE;
    }

    pollbuf_init(&vbuf, x);
    // A slot without a control file may still hold files of an earlier
    // poll, as one closed without items left them: they are not this one's.
    poll_unlink_files(&vbuf, bname);
    setbfile(buf, bname, vbuf.lock);
    unlink(buf);

    vs_hdr2("舉辦投票", bname);
    mvprints(2, 0, "第 %d 號投票", x);
    setbfile(buf, bname, vbuf.title);
    getdata(4, 0, "請輸入投票名稱:", inbuf, 50, DOECHO);
    if (inbuf[0] == '\0')
	STRLCPY(inbuf, "不知名的");
    STRLCPY(ptitle, inbuf);
    fp = fopen(buf, "w");
    assert(fp);
    fputs(inbuf, fp);
    fclose(fp);

    vmsg("按任何鍵開始編輯此次 [投票宗旨]");
    setbfile(buf, bname, vbuf.desc);
    aborted = veditfile(buf);
    if (aborted == EDIT_ABORTED) {
	vmsg("取消此次投票");
	return FULLUPDATE;
    }
    aborted = 0;
    setbfile(buf, bname, vbuf.flags);
    unlink(buf);

    // Back from the editor.
    vs_hdr2("舉辦投票", bname);
    mvprints(2, 0, "第 %d 號投票: %s", x, ptitle);

    getdata(4, 0,
	    "是否限定投票者名單：(y)編輯可投票人員名單[n]任何人皆可投票:[N]",
	    inbuf, 2, LCECHO);
    setbfile(buf, bname, vbuf.limited);
    if (inbuf[0] == 'y') {
	fp = fopen(buf, "w");
	assert(fp);
	//fprintf(fp, "此次投票設限");
	fclose(fp);
	static const user_list_cfg_t cfg = {
	    .title = "私人投票名單",
	    .desc_prompt = "投票者描述：",
	    .max_entries = MAX_FRIEND,
	    .allow_wmsg = 0,
	    .allow_clean = 1,
	    .import_fn = NULL,
	};
	edit_user_list(TEMP_BFILE(bname, FN_POLL_VOTERS), &cfg);

	// Back from the list.
	vs_hdr2("舉辦投票", bname);
	mvprints(2, 0, "第 %d 號投票: %s", x, ptitle);
	mvouts(4, 0, "已設定可投票人員名單");
    } else {
	if (dashf(buf))
	    unlink(buf);
    }
    getdata(5, 0,
	    "是否限定投票資格：(y)限制投票資格[n]不設限:[N]",
	    inbuf, 2, LCECHO);
    setbfile(buf, bname, vbuf.limits);
    if (inbuf[0] == 'y') {
	fp = fopen(buf, "w");
        // TODO regtime 跟 LOGINDAYS 其實可以合併
	assert(fp);
        // 註冊時間 (以月為單位，deprecated)
	fprintf(fp, "%d\n", now - (MONTH_SECONDS * 0));
	closetime = 0;
	do {
	    getdata(6, 0, STR_LOGINDAYS "下限", inbuf, 6, DOECHO);
	    closetime = atoi(inbuf);	// borrow variable
	} while (closetime < 0);
	fprintf(fp, "%d\n", closetime);
	fprintf(fp, "%d\n", 0); // legacy record: numpost limit.
	fclose(fp);
    } else {
	if (dashf(buf))
	    unlink(buf);
    }

    setbfile(buf, bname, vbuf.logconf);

    {
	poll_logconf_t logconf;
	if (!poll_logconf_ask(&logconf)) {
	    // Nothing is counted before the control file.
	    poll_unlink_files(&vbuf, bname);
	    vmsg("取消此次投票");
	    return FULLUPDATE;
	}
	poll_logconf_save(&logconf, buf);
    }

    clear();
    getdata(0, 0, "此次投票進行幾天 (1~30天)？", inbuf, 4, DOECHO);

    closetime = atoi(inbuf);
    if (closetime <= 0)
	closetime = 1;
    else if (closetime > 30)
	closetime = 30;

    time4_add_sec(now, (uint64_t)closetime * DAY_SECONDS, &closetime);
    // Write the control file's head to a temp file and link it in place,
    // so that the control file is never seen without its close time; the
    // items then go on in the same file. A link, unlike a rename, does not
    // replace a poll another opening has put in this slot meanwhile.
    char tmpctl[PATHLEN];
    setbfile(buf, bname, vbuf.control);
    snprintf(tmpctl, sizeof(tmpctl), "%s.new%d", buf, (int)currpid);
    fp = fopen(tmpctl, "w");
    assert(fp);
    fprintf(fp, "000,000\n%d\n", closetime);
    if (fflush(fp) != 0 || link(tmpctl, buf) != 0) {
	int taken = (errno == EEXIST);
	fclose(fp);
	unlink(tmpctl);
	vmsg(taken ? "此投票已被其他板主先建立，請重新舉辦。" :
	     "系統錯誤，無法舉辦投票。");
	return FULLUPDATE;
    }
    unlink(tmpctl);
    // Count the poll now: one whose opening is cut off at the items then
    // stays counted, so that b_closepolls(), which skips boards whose npolls
    // is 0, gets to close it.
    fhp->npolls = poll_total(fhp);
    if (save_board_header(pos, fhp) == -1)
	outs(ERR_BOARD_UPDATE);

    outs("\n請依序輸入選項, 按 ENTER 完成設定");
    num = 0;
    x = 0;	/* x is the page number */
    while (!aborted) {
	if (num == 0 && x > 0) {
	    // A new page of items.
	    move(1, 0); clrtobot();
	    prints("第 %d 頁選項 (已輸入 %d 項), 按 ENTER 完成設定",
		   x + 1, x * ITEM_PER_PAGE);
	}
	if( num % 15 == 0 ){
	    for( i = num ; i < num + 15 ; ++i ){
		move((i % 15) + 2, (i / 15) * 40);
		prints(ANSI_COLOR(1;30) "%c)" ANSI_RESET " ", i + 'A');
	    }
	}
	SNPRINTF(buf, "%c) ", num + 'A');
	getdata((num % 15) + 2, (num / 15) * 40, buf,
		inbuf, 37, DOECHO);
	if (*inbuf) {
	    fprintf(fp, "%1c) %s\n", (num + 'A'), inbuf);
	    num++;
	}
	// Also done at the start of a new page.
	if ((*inbuf == '\0' && (num >= 1 || x > 0)) || x == MAX_POLL_PAGE)
	    aborted = 1;
	if (num == ITEM_PER_PAGE) {
	    x++;
	    num = 0;
	}
    }
    SNPRINTF(buf, "請問每人最多可投幾票？([1]～%d): ", x * ITEM_PER_PAGE + num);

    getdata(t_lines - 3, 0, buf, inbuf, 3, DOECHO);

    if (atoi(inbuf) <= 0 || atoi(inbuf) > (x * ITEM_PER_PAGE + num)) {
	inbuf[0] = '1';
	inbuf[1] = 0;
    }

    rewind(fp);
    fprintf(fp, "%3d,%3d\n", x * ITEM_PER_PAGE + num, MAX(1, atoi(inbuf)));
    fclose(fp);

    fhp->npolls = poll_total(fhp);

    if (save_board_header(pos, fhp) == -1)
	outs(ERR_BOARD_UPDATE);
    bof_modlog_t log;
    bof_modlog_set_field(bof_modlog_init(&log, "舉辦投票"), "投票", "%s", ptitle);
    modlog(bname, NULL, &log);
    vmsg("開始投票了！");

    return FULLUPDATE;
}

static int
poll_flag(const poll_buffer_t *vbuf, const char *bname, char val)
{
    char            buf[256], flag;
    int             fd, num, size;

    num = usernum - 1;
    setbfile(buf, bname, vbuf->flags);
    if ((fd = OpenCreate(buf, O_RDWR)) == -1)
	return -1;
    size = lseek(fd, 0, SEEK_END);
    memset(buf, 0, sizeof(buf));
    while (size <= num) {
	write(fd, buf, sizeof(buf));
	size += sizeof(buf);
    }
    lseek(fd, num, SEEK_SET);
    read(fd, &flag, 1);
    if (flag == 0 && val != 0) {
	lseek(fd, num, SEEK_SET);
	write(fd, &val, 1);
    }
    close(fd);
    return flag;
}

static int
maybe_log_poll_vote(const poll_logconf_t *logconf, const char *chosen, int nitems,
	       const char *logfile)
{
    if (!logconf->log_id && !logconf->log_ip && !logconf->log_date &&
    	!logconf->log_choice)
    	return 0;

    int i;
    char genbuf[300], tmpbuf[64];

    genbuf[0] = 0;

    if (logconf->log_id) {
	SNPRINTF(tmpbuf, "投票人 %-12s ", cuser.userid);
	STRLCAT(genbuf, tmpbuf);
    }
    if (logconf->log_ip) {
	SNPRINTF(tmpbuf, "投票來源 %-15s ", cuser.lasthost);
	STRLCAT(genbuf, tmpbuf);
    }
    if (logconf->log_date) {
	SNPRINTF(tmpbuf, "投票時間 %-23s ", Cdate(&now));
	STRLCAT(genbuf, tmpbuf);
    }
    if (genbuf[0])
	STRLCAT(genbuf, "\n");

    if (logconf->log_choice) {
	STRLCAT(genbuf, "投票選項 ");
	for (i = 0; i < nitems; i++)
	    if (chosen[i]) {
		SNPRINTF(tmpbuf, "%d ", i + 1);
		STRLCAT(genbuf, tmpbuf);
	    }
	STRLCAT(genbuf, "\n");
    }

    file_append(logfile, genbuf);
    return 0;
}

static int
poll_vote_one(const poll_buffer_t *vbuf, const char *bname)
{
    FILE           *cfp;
    char            buf[STRLEN], redo;
    short	    count, tickets;
    short	    curr_page, item_num, max_page;
    char            inbuf[80], choices[ITEM_PER_PAGE+1], vote[4], *chosen;
    time4_t         closetime;
    poll_logconf_t  logconf;

    poll_logconf_init(&logconf);

    // bid = boaord id, must be at least one int.
    // fd should be int.
    int		    bid = 0, i = 0;
    int		    fd = 0;

    // initialize board info
    if ((bid = getbnum(bname)) <= 0)
	return 0;
    assert(0<=bid-1 && bid-1<MAX_BOARD);

    setbfile(buf, bname, vbuf->limited);	/* Ptt */
    if (dashf(buf)) {
	setbfile(buf, bname, FN_POLL_VOTERS);
	if (!userlist_has(buf, cuser.userid)) {
	    vmsg("對不起! 這是私人投票..你並沒有受邀唷!");
	    return FULLUPDATE;
	} else {
	    vmsg("恭喜你受邀此次私人投票.   <檢視此次受邀名單>");
	    user_list_show(buf);
	}
    }
    setbfile(buf, bname, vbuf->limits);
    if (dashf(buf)) {
	int limits_logins, limits_posts;
	FILE * lfp = fopen(buf, "r");
        const char *reason = NULL;
	assert(lfp);
	fscanf(lfp, "%d%d%d", &closetime, &limits_logins, &limits_posts);
	fclose(lfp);
	// XXX if this is a private poll (limited), I think we don't need to check limits?
	if (time4_gt(cuser.firstlogin, closetime))
            reason = "註冊時間";
        else if (cuser.numlogindays < (uint32_t)limits_logins)
            reason = STR_LOGINDAYS;

        if (reason)
        {
	    vmsgf("%s未達投票資格限制", reason);
	    return FULLUPDATE;
	}
    }
    if (poll_flag(vbuf, bname, '\0')) {
	vmsg("此次投票，你已投過了！");
	return FULLUPDATE;
    }

    setbfile(buf, bname, vbuf->logconf);
    if (dashf(buf) && !poll_logconf_load(buf, &logconf)) {
	vmsg("投票設定損毀, 請至 " BN_SYSOP " 回報!");
	return FULLUPDATE;
    }

    clear();
    move(10, 0);
    prints(" " ANSI_COLOR(1;31)
	   "請詳細閱讀本次投票將記錄並公開之資訊，若不同意請取消投票。 "
	   ANSI_RESET "\n");
    prints(" " ANSI_COLOR(1;31)
	   "若您完成投票即代表您同意將您本次投票的以下資訊公開。 "
	   ANSI_RESET "\n");
    poll_logconf_print(&logconf);

    setutmpmode(VOTING);
    setbfile(buf, bname, vbuf->desc);
    more(buf, YEA);

#ifdef USE_VOTE_CAPTCHA
    const char *captcha_msg = remote_captcha();
    if (captcha_msg != NULL) {
	vmsg(captcha_msg);
	return FULLUPDATE;
    }
#endif

    vs_hdr("投票箱");

    setbfile(buf, bname, vbuf->control);
    cfp = fopen(buf, "r");
    if (!cfp)
    {
	vmsg("抱歉，此投票已取消或無效。");
	return FULLUPDATE;
    }

    assert(cfp);
    // Read again: the poll may have been cancelled and its slot taken by
    // an opening not done, while the user read the description.
    if (fscanf(cfp, "%hd,%hd\n%d\n", &item_num, &tickets, &closetime) != 3 ||
	item_num <= 0) {
	fclose(cfp);
	vmsg("抱歉，此投票已取消或無效。");
	return FULLUPDATE;
    }
    chosen = (char *)malloc(item_num+100); // XXX dirty fix 板主增加選項的問題
    memset(chosen, 0, item_num+100);
    memset(choices, 0, sizeof(choices));
    max_page = (item_num - 1)/ ITEM_PER_PAGE + 1;

    outs("投票方式：確定好您的選擇後，輸入其代碼(A, B, C...)即可。\n");
    prints("此次投票你可以投 %1hd 票。按 0 取消投票, 1 完成投票, "
	    "> 下一頁, < 上一頁\n此次投票將結束於：%s \n\n",
	   tickets, Cdate(&closetime));

#define REDO_DRAW	1
#define REDO_SCAN	2
    redo = REDO_DRAW;
    curr_page = 0;
    while (1) {

	if (redo) {
	    int i, j;
	    move(5, 0);
	    clrtobot();

	    /* 想不到好方法 因為不想整個讀進 memory
	     * 而且大部分的投票不會超過一頁 所以再從檔案 scan */
	    /* XXX 投到一半板主增加選項則 chosen 太小 */
	    if (redo & REDO_SCAN) {
		for (i = 0; i < curr_page; i++)
		    for (j = 0; j < ITEM_PER_PAGE; j++)
			fgets(inbuf, sizeof(inbuf), cfp);
	    }

	    count = 0;
	    for (i = 0; i < ITEM_PER_PAGE && fgets(inbuf, sizeof(inbuf), cfp); i++) {
		chomp(inbuf);
		move((count % 15) + 5, (count / 15) * 40);
		prints("%c%s", chosen[curr_page * ITEM_PER_PAGE + i] ? '*' : ' ',
			inbuf);
		choices[count % ITEM_PER_PAGE] = inbuf[0];
		count++;
	    }
	    redo = 0;
	}

	vote[0] = vote[1] = '\0';
	move(t_lines - 2, 0);
	prints("你還可以投 %2d 票   [ 目前所在頁數 %2d / 共 %2d 頁 (可輸入 '<' '>' 換頁) ]", tickets - i, curr_page + 1, max_page);
	getdata(t_lines - 4, 0, "輸入您的選擇: ", vote, sizeof(vote), DOECHO);
	*vote = toupper(*vote);

#define CURRENT_CHOICE \
    chosen[curr_page * ITEM_PER_PAGE + vote[0] - 'A']
	if (vote[0] == '0' || (!vote[0] && !i)) {
	    outs("記得再來投喔!!");
	    break;
	} else if (vote[0] == '1' && i);
	else if (!vote[0])
	    continue;
	else if (vote[0] == '<' && max_page > 1) {
	    curr_page = (curr_page + max_page - 1) % max_page;
    	    rewind(cfp);
	    fgets(inbuf, sizeof(inbuf), cfp);
    	    fgets(inbuf, sizeof(inbuf), cfp);
	    redo = REDO_DRAW | REDO_SCAN;
	    continue;
	}
	else if (vote[0] == '>' && max_page > 1) {
	    curr_page = (curr_page + 1) % max_page;
	    if (curr_page == 0) {
		rewind(cfp);
		fgets(inbuf, sizeof(inbuf), cfp);
		fgets(inbuf, sizeof(inbuf), cfp);
	    }
	    redo = REDO_DRAW;
	    continue;
	}
	else if (index(choices, vote[0]) == NULL)	/* 無效 */
	    continue;
	else if ( CURRENT_CHOICE ) { /* 已選 */
	    move(((vote[0] - 'A') % 15) + 5, (((vote[0] - 'A')) / 15) * 40);
	    outc(' ');
	    CURRENT_CHOICE = 0;
	    i--;
	    continue;
	} else {
	    if (i == tickets)
		continue;
	    move(((vote[0] - 'A') % 15) + 5, (((vote[0] - 'A')) / 15) * 40);
	    outc('*');
	    CURRENT_CHOICE = 1;
	    i++;
	    continue;
	}

	if (poll_flag(vbuf, bname, vote[0]) != 0)
	    outs("重複投票! 不予計票。");
	else {
	    setbfile(buf, bname, vbuf->ballots);
	    if ((fd = OpenCreate(buf, O_WRONLY | O_APPEND)) < 0)
		outs("無法投入票匭\n");
	    else {
		struct stat     statb;
		char            b_comments[STRLEN];

		flock(fd, LOCK_EX);
		for (count = 0; count < item_num; count++) {
		    if (chosen[count])
			write(fd, &count, sizeof(short));
		}
		flock(fd, LOCK_UN);
		fstat(fd, &statb);
		close(fd);

		/* log this vote, before asking anything: dropping the
		 * connection at the prompts below must not keep a vote out
		 * of the log. */
		char b_logs[STRLEN];
		setbfile(b_logs, bname, vbuf->logs);
		maybe_log_poll_vote(&logconf, chosen, item_num, b_logs);

		if (vans("您對這次投票有什麼寶貴的意見嗎？(y/N)[N]: ") == 'y') {
		    char comments[VTEXTAREA_BUFSZ(3)] = "";
		    vtextarea_opts_t opts = {
			.prompt = ANSI_COLOR(1;36) "請問您對這次投票有什麼寶貴的意見？"
			    "(最多三行)" ANSI_RESET " (Enter換行, ^Y刪行, ^X送出)",
			.caption = " 投票意見 ",
			.max_rows = 3,
		    };
		    if (vtextarea(comments, sizeof(comments), &opts) > 0) {
			setbfile(b_comments, bname, vbuf->comments);
			file_appendf(b_comments,
				ANSI_COLOR(36) "○使用者" ANSI_COLOR(1;36) " %s "
				ANSI_COLOR(;36) "的建議：" ANSI_RESET "\n",
				cuser.userid);
			file_append_multiline(b_comments, "  ", comments);
			file_append(b_comments, "\n");
		    }
		}
		move(b_lines - 1, 0);
		outs("已完成投票！\n");
	    }
	}
	break;
    }
    free(chosen);
    fclose(cfp);
    pressanykey();
    return FULLUPDATE;
}

// The ballot screen of a poll of poll.svc, as poll_vote_one() has it:
// options by letters, a page of ITEM_PER_PAGE at a time. Returns how many
// were chosen (marked in chosen), 0 if cancelled.
static int
poll_select(const pollsvc_poll_t *p, char *chosen)
{
    int tickets = p->b.max_choices, n = p->noptions, i = 0, page = 0;
    int max_page = (n - 1) / ITEM_PER_PAGE + 1, redraw = 1;
    time4_t closetime = (time4_t)p->b.close_at;
    char vote[4];

    outs("投票方式：確定好您的選擇後，輸入其代碼(A, B, C...)即可。\n");
    prints("此次投票你可以投 %1d 票。按 0 取消投票, 1 完成投票, "
	   "> 下一頁, < 上一頁\n此次投票將結束於：%s \n\n",
	   tickets, Cdate(&closetime));
    for (;;) {
	int base = page * ITEM_PER_PAGE, count = MIN(ITEM_PER_PAGE, n - base);
	int c, k;

	if (redraw) {
	    move(5, 0);
	    clrtobot();
	    for (k = 0; k < count; k++) {
		move((k % 15) + 5, (k / 15) * 40);
		prints("%c%c) %s", chosen[base + k] ? '*' : ' ', 'A' + k,
		       p->options[base + k].text);
	    }
	    redraw = 0;
	}
	vote[0] = vote[1] = '\0';
	move(t_lines - 2, 0);
	prints("你還可以投 %2d 票   [ 目前所在頁數 %2d / 共 %2d 頁 (可輸入 '<' '>' 換頁) ]",
	       tickets - i, page + 1, max_page);
	getdata(t_lines - 4, 0, "輸入您的選擇: ", vote, sizeof(vote), DOECHO);
	c = toupper((unsigned char)vote[0]);
	if (c == '0' || (!c && !i)) {
	    outs("記得再來投喔!!");
	    return 0;
	}
	if (c == '1' && i)
	    return i;
	if (c == '<' && max_page > 1) {
	    page = (page + max_page - 1) % max_page;
	    redraw = 1;
	    continue;
	}
	if (c == '>' && max_page > 1) {
	    page = (page + 1) % max_page;
	    redraw = 1;
	    continue;
	}
	if (c < 'A' || c >= 'A' + count)
	    continue;
	k = c - 'A';
	move((k % 15) + 5, (k / 15) * 40);
	if (chosen[base + k]) {
	    outc(' ');
	    chosen[base + k] = 0;
	    i--;
	} else if (i < tickets) {
	    outc('*');
	    chosen[base + k] = 1;
	    i++;
	}
    }
}

// poll_vote_one() for a poll of poll.svc: the same checks and screens; the
// ballot is cast once, with the comment, in one call.
static int
poll_svc_vote_one(int64_t id, const char *bname)
{
    pollsvc_poll_t  p;
    poll_logconf_t  logconf;
    char            buf[PATHLEN];
    char           *chosen = NULL;
    int64_t        *ids = NULL;
    const char     *reason = NULL;
    char            comments[VTEXTAREA_BUFSZ(3)] = "";
    int             i, n;
    FILE           *fp;

    if (pollsvc_get(id, poll_person(), &p) < 0) {
	vmsg(pollsvc_last_error_is(POLLSVC_ERR_UNAVAILABLE) ?
	     "投票系統暫時無法使用，請稍後再試。" : "抱歉，此投票已取消或無效。");
	return FULLUPDATE;
    }
    if (p.closed_status || p.noptions <= 0) {
	vmsg("抱歉，此投票已取消或無效。");
	goto done;
    }
    if (p.b.is_private) {
	setbfile(buf, bname, FN_POLL_VOTERS);
	if (!userlist_has(buf, cuser.userid)) {
	    vmsg("對不起! 這是私人投票..你並沒有受邀唷!");
	    goto done;
	}
	vmsg("恭喜你受邀此次私人投票.   <檢視此次受邀名單>");
	user_list_show(buf);
    }
    if (p.registered_before &&
	time4_gt(cuser.firstlogin, (time4_t)p.registered_before))
	reason = "註冊時間";
    else if (cuser.numlogindays < (uint32_t)p.min_login_days)
	reason = STR_LOGINDAYS;
    if (reason) {
	vmsgf("%s未達投票資格限制", reason);
	goto done;
    }
    if (p.b.voted) {
	vmsg("此次投票，你已投過了！");
	goto done;
    }

    logconf = (poll_logconf_t){ .log_id = p.log_voter, .log_ip = p.log_ip,
				.log_date = p.log_time, .log_choice = p.log_choice };
    clear();
    move(10, 0);
    prints(" " ANSI_COLOR(1;31)
	   "請詳細閱讀本次投票將記錄並公開之資訊，若不同意請取消投票。 "
	   ANSI_RESET "\n");
    prints(" " ANSI_COLOR(1;31)
	   "若您完成投票即代表您同意將您本次投票的以下資訊公開。 "
	   ANSI_RESET "\n");
    poll_logconf_print(&logconf);

    setutmpmode(VOTING);
    scratch_path(buf, sizeof(buf), "poll.view");
    if ((fp = fopen(buf, "w"))) {
	fputs(p.body, fp);
	fclose(fp);
	more(buf, YEA);
	unlink(buf);
    }

#ifdef USE_VOTE_CAPTCHA
    const char *captcha_msg = remote_captcha();
    if (captcha_msg != NULL) {
	vmsg(captcha_msg);
	goto done;
    }
#endif

    vs_hdr("投票箱");
    chosen = calloc(p.noptions, 1);
    ids = calloc(p.noptions, sizeof(*ids));
    if (!chosen || !ids || (n = poll_select(&p, chosen)) <= 0)
	goto out;
    for (i = n = 0; i < p.noptions; i++)
	if (chosen[i])
	    ids[n++] = p.options[i].id;

    // Asked before the ballot is cast: one dropped here has not voted.
    if (vans("您對這次投票有什麼寶貴的意見嗎？(y/N)[N]: ") == 'y') {
	vtextarea_opts_t opts = {
	    .prompt = ANSI_COLOR(1;36) "請問您對這次投票有什麼寶貴的意見？"
		"(最多三行)" ANSI_RESET " (Enter換行, ^Y刪行, ^X送出)",
	    .caption = " 投票意見 ",
	    .max_rows = 3,
	};
	if (vtextarea(comments, sizeof(comments), &opts) <= 0)
	    comments[0] = '\0';
    }
    move(b_lines - 1, 0);
    if (pollsvc_vote(id, poll_person(), ids, n, p.log_ip ? fromhost : NULL,
		     comments) == 0)
	outs("已完成投票！\n");
    else if (pollsvc_last_error_is(POLLSVC_ERR_ALREADY_VOTED))
	outs("重複投票! 不予計票。");
    else if (pollsvc_last_error_is(POLLSVC_ERR_CLOSED))
	outs("抱歉，此投票已結束。");
    else
	outs("系統錯誤，投票未完成，請稍後再試。");
    poll_svc_forget();

out:
    free(chosen);
    free(ids);
    pressanykey();
done:
    pollsvc_poll_free(&p);
    return FULLUPDATE;
}

static const char *
poll_perm_msg(const char *bname)
{
    const char *msg;

    if (!HasBasicUserPerm(PERM_LOGINOK))
	return "對不起! 您未完成註冊程序, 還沒有投票權喔!";

    if (HasUserPerm(PERM_VIOLATELAW))
        return "罰單未繳清，無法投票。";

    if ((msg = muted_msg(bname)) != NULL)
        return msg;

    return NULL;
}

// Lists the open polls of a board numbered from 1, those of the files
// first, into refs.
static int
poll_list(const char *bname, poll_ref_t *refs)
{
    poll_buffer_t vbuf;
    char inbuf[80];
    int i, n = 0, bid;

    clear();
    outs("本看板正在進行以下投票：\n\n");
    // Polls are opened in slots [1..MAX_POLL_NR).
    for (i = 1; i < MAX_POLL_NR; i++) {
	pollbuf_init(&vbuf, i);
	// one without items cannot be voted in
	if (poll_item_count(&vbuf, bname) <= 0)
	    continue;
	refs[n] = (poll_ref_t){ .slot = i, .voted = poll_voted(&vbuf, bname) };
	poll_file_title(bname, &vbuf, inbuf, sizeof(inbuf));
	prints("(%d) %s%s\n", n + 1, inbuf,
	       refs[n].voted ? " [已投票]" :
	       poll_skipped(&vbuf, bname) ? " [不再詢問]" : "");
	n++;
    }
    if (IS_ENABLED(CONFIG_POLL_SVC) && (bid = getbnum(bname)) > 0) {
	pollsvc_brief_t list[MAX_POLL_NR];
	int k = pollsvc_list(bid, poll_person(), list, MAX_POLL_NR);
	for (i = 0; i < k && n < MAX_POLL_REFS; i++) {
	    refs[n] = (poll_ref_t){ .slot = -1, .id = list[i].id,
				    .voted = list[i].voted };
	    prints("(%d) %s%s\n", n + 1, list[i].title,
		   list[i].voted ? " [已投票]" :
		   list[i].skipped ? " [不再詢問]" : "");
	    n++;
	}
    }
    return n;
}

// Asks which of the n listed polls to vote in: its number, -1 for (s) when
// may_skip, or 0 to leave.
static int
poll_choose(int n, int may_skip)
{
    char ans[4];
    int k;

    getdata(b_lines - 1, 0, may_skip ?
	    "請輸入要投的項目，(s)不要再問，或是 [N]離開。 " :
	    "請輸入要投的項目，或是 [N]離開。 ",
	    ans, sizeof(ans), LCECHO);
    if (may_skip && ans[0] == 's')
	return -1;
    k = atoi(ans);
    return (k >= 1 && k <= n) ? k : 0;
}

static int
poll_vote_ref(const poll_ref_t *ref, const char *bname)
{
    poll_buffer_t vbuf;

    if (ref->slot < 0)
	return poll_svc_vote_one(ref->id, bname);
    pollbuf_init(&vbuf, ref->slot);
    return poll_vote_one(&vbuf, bname);
}

static void
poll_skip_ref(const poll_ref_t *ref, const char *bname)
{
    poll_buffer_t vbuf;

    if (ref->slot < 0) {
	pollsvc_skip(ref->id, poll_person());
	poll_svc_forget();
	return;
    }
    pollbuf_init(&vbuf, ref->slot);
    poll_skip(&vbuf, bname);
}

static int
poll_vote(const char *bname)
{
    int             bid, n, k;
    boardheader_t  *bh;
    poll_ref_t      refs[MAX_POLL_REFS];
    const char *msg;

    if ((bid = getbnum(bname)) <= 0)
	return 0;

    assert(0<=bid-1 && bid-1<MAX_BOARD);
    bh = getbcache(bid);

    clear();

    // A board whose npolls has drifted to 0 hides its polls: repair it.
    if (bh->npolls == 0)
	poll_repair_count(bh, bid);
    if (bh->npolls == 0) {
	vmsg("目前並沒有任何投票舉行。");
	return FULLUPDATE;
    }
    if ((msg = poll_perm_msg(bname)) != NULL) {
        vmsg(msg);
        return FULLUPDATE;
    }

    if ((n = poll_list(bname, refs)) == 0) {
	vmsg("目前並沒有任何投票舉行。");
	return FULLUPDATE;
    }
    k = (n == 1) ? 1 : poll_choose(n, 0);
    if (k <= 0)
	return FULLUPDATE;
    return poll_vote_ref(&refs[k - 1], bname);
}

// After the board's notes, offers the polls the user has neither all voted
// in nor skipped. (s) skips all the listed ones. Returns 0 when it shows
// nothing.
int
b_notes_poll(void)
{
    int i, n, k = 0;
    char ans[4];
    poll_ref_t refs[MAX_POLL_REFS];

    if (!getbcache(currbid)->npolls || !poll_has_unvoted(currboard))
	return 0;
    if ((n = poll_list(currboard, refs)) == 0)
	return 0;
    if (n == 1) {
	getdata(b_lines - 1, 0,
		"現在可以投票嗎？ (y)投票 (s)不要再問 [N]晚點再說 : ",
		ans, sizeof(ans), LCECHO);
	if (ans[0] == 'y' || atoi(ans) == 1)
	    k = 1;
	else if (ans[0] == 's')
	    k = -1;
    } else {
	k = poll_choose(n, 1);
    }
    if (k < 0) {
	for (i = 0; i < n; i++)
	    if (!refs[i].voted)
		poll_skip_ref(&refs[i], currboard);
    } else if (k) {
	poll_vote_ref(&refs[k - 1], currboard);
    }
    return 1;
}

static int
poll_results(const char *bname)
{
    char            buf[STRLEN];

    setbfile(buf, bname, STR_bv_results);
    if (more(buf, YEA) == -1)
	vmsg("目前沒有任何投票的結果。");
    return FULLUPDATE;
}

// Cancels the open polls of poll.svc on board bid, which is being deleted.
void
poll_remove_board(int bid)
{
    if (IS_ENABLED(CONFIG_POLL_SVC))
	pollsvc_remove_community(bid);
}

int
b_poll_maintain(void)
{
    return poll_maintain(currboard);
}

int
b_poll(void)
{
    return poll_vote(currboard);
}

int
b_poll_results(void)
{
    return poll_results(currboard);
}
