#include "bbs.h"
#include "pollsvc.h"

#define MAX_POLL_NR	(20)
#define MAX_POLL_PAGE	(5)
#define ITEM_PER_PAGE	(30)

static const char * const STR_bv_results = "results";

typedef struct {
    int log_id;
    int log_ip;
    int log_date;
    int log_choice;
} poll_logconf_t;

// The person poll.svc knows the user as.
static uint64_t
poll_person(void)
{
    return usernum > 0 ? (uint64_t)usernum : 0;
}

// The open polls of a board in poll.svc, -1 if it cannot tell.
static int
poll_svc_count(const char *bname)
{
    pollsvc_brief_t list[MAX_POLL_NR];
    int bid;

    if ((bid = getbnum(bname)) <= 0)
	return 0;
    return pollsvc_list(bid, 0, list, MAX_POLL_NR);
}

// npolls of a board: its polls in poll.svc, or the old npolls when poll.svc
// cannot tell.
static int
poll_total(const boardheader_t *fhp)
{
    int svc = poll_svc_count(fhp->brdname);

    if (svc < 0)
	return fhp->npolls;
    return MIN(svc, UINT8_MAX);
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

// Whether the user may vote and has neither voted in nor skipped some poll
// on the board.
int
poll_has_unvoted(const char *bname)
{
    if (!HasBasicUserPerm(PERM_ACCEPTED) || usernum < 1)
        return 0;
    return poll_svc_has_unvoted(bname);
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

// Shows a poll to a moderator, who may cancel it or close it early;
// util/pollreport posts the report once it is closed.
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
	   "本次投票將結束於 %s\n", total, Cdate4(&closetime));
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

static int
poll_view_all(const char *bname)
{
    int             i, n = 0, bid;
    char            buf[STRLEN], genbuf[STRLEN];
    pollsvc_brief_t list[MAX_POLL_NR];

    vs_hdr2("觀察投票", bname);
    move(2, 0);
    if ((bid = getbnum(bname)) > 0)
	n = MAX(0, pollsvc_list(bid, 0, list, MAX_POLL_NR));
    for (i = 0; i < n; i++)
	prints("(%d) %s\n", i + 1, list[i].title);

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
    return poll_svc_view(list[i - 1].id, bname);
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
	    title, Cdate4(&closetime), tickets);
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

// Opens a poll in poll.svc.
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
	    .allow_chatmsg = 0,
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
	// Registered before the poll opened.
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
    int             pos, i;
    boardheader_t  *fhp;
    char            genbuf[4];
    bool            confirmed = false;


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

	    {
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
    return poll_svc_open(bname, fhp, pos, confirmed);
}

// The ballot screen of a poll: options by letters, a page of ITEM_PER_PAGE
// at a time. Returns how many were chosen (marked in chosen), 0 if
// cancelled.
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
	   tickets, Cdate4(&closetime));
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

// Votes in a poll of poll.svc; the ballot is cast once, with the comment,
// in one call.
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

    if (!HasBasicUserPerm(PERM_ACCEPTED))
	return "對不起! 您的帳號尚未通過認證, 還沒有投票權喔!";

    if (HasUserPerm(PERM_VIOLATELAW))
        return "罰單未繳清，無法投票。";

    if ((msg = muted_msg(bname)) != NULL)
        return msg;

    return NULL;
}

// Lists the open polls of a board numbered from 1, into list.
static int
poll_list(const char *bname, pollsvc_brief_t *list)
{
    int i, n = 0, bid;

    clear();
    outs("本看板正在進行以下投票：\n\n");
    if ((bid = getbnum(bname)) > 0)
	n = MAX(0, pollsvc_list(bid, poll_person(), list, MAX_POLL_NR));
    for (i = 0; i < n; i++)
	prints("(%d) %s%s\n", i + 1, list[i].title,
	       list[i].voted ? " [已投票]" :
	       list[i].skipped ? " [不再詢問]" : "");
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
poll_vote(const char *bname)
{
    int             bid, n, k;
    boardheader_t  *bh;
    pollsvc_brief_t refs[MAX_POLL_NR];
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
    return poll_svc_vote_one(refs[k - 1].id, bname);
}

// After the board's notes, offers the polls the user has neither all voted
// in nor skipped. (s) skips all the listed ones. Returns 0 when it shows
// nothing.
int
b_notes_poll(void)
{
    int i, n, k = 0;
    char ans[4];
    pollsvc_brief_t refs[MAX_POLL_NR];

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
		pollsvc_skip(refs[i].id, poll_person());
	poll_svc_forget();
    } else if (k) {
	poll_svc_vote_one(refs[k - 1].id, currboard);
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