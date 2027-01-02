#include "bbs.h"
#include "notice.h"

// Posts msg (and attach_file after it, if not NULL) in bname. Returns 0,
// or -1.
int post_msg2(const char* bname, const char* title, const char *msg,
              const char* author, const char *attach_file)
{
    char fname[PATHLEN];
    FILE           *fp;
    int             bid, ret = -1;
    fileheader_t    fhdr;

    /* 在 bname 板發表新文章 */
    // Written aside, and created through bof.
    post_draft_path(fname, sizeof(fname));
    if (!(fp = fopen(fname, "w")))
	return -1;

    fprintf(fp, "作者: %s 看板: %s\n標題: %s \n", author, bname, title);
    fprintf(fp, "時間: %s\n", ctime4(&now));

    fputs(msg, fp);
    fclose(fp);
    if (attach_file)
        AppendTail(attach_file, fname, 0);

    /* 將檔案加入列表 */
    memset(&fhdr, 0, sizeof(fhdr));
    STRLCPY(fhdr.title, title);
    STRLCPY(fhdr.owner, author);
    if (PostAddRecord(bname, &fhdr, fname) != -1) {
	if ((bid = getbnum(bname)) > 0)
	    setbtotal(bid);
        ret = 0;
    }
    unlink(fname);
    return ret;
}

int post_msg(const char* bname, const char* title, const char *msg,
             const char* author) {
    return post_msg2(bname, title, msg, author, NULL);
}

int
post_file(const char *bname, const char *title, const char *filename, const char *author)
{
    int             size = dashs(filename);
    char           *msg;
    FILE           *fp;

    if (size <= 0)
	return -1;
    if (!(fp = fopen(filename, "r")))
	return -1;
    msg = (char *)malloc(size + 1);
    size = fread(msg, 1, size, fp);
    msg[size] = 0;
    size = post_msg(bname, title, msg, author);
    fclose(fp);
    free(msg);
    return size;
}

void
post_change_perm(int oldperm, int newperm, const char *sysopid, const char *userid,
		 const char *reason)
{
    char genbuf[(NUMPERMS+1) * STRLEN*2] = "", buf[30] = "";
    char *s = genbuf;
    int  i, flag = 0;

    // generate log (warning: each line should <= STRLEN*2)
    for (i = 0; i < NUMPERMS; i++) {
	if (((oldperm >> i) & 1) != ((newperm >> i) & 1)) {
	    sprintf(s, "   站長" ANSI_COLOR(1;32) "%s%s%s%s" ANSI_RESET "的權限\n",
		    sysopid,
	       (((oldperm >> i) & 1) ? ANSI_COLOR(1;33) "關閉" : ANSI_COLOR(1;33) "開啟"),
		    userid, str_permid[i]);
	    s += strlen(s);
	    flag++;
	}
    }

    if (!flag) // nothing changed
	return;

    if (!reason || !*reason) {
	clrtobot();
	clear();
	while (!getdata(5, 0, "請輸入理由以示負責：",
		    buf, sizeof(buf), DOECHO));
	reason = buf;
    }
    sprintf(s, "\n   " ANSI_COLOR(1;37) "站長%s修改權限理由是：%s\n" ANSI_RESET,
	    cuser.userid, reason);

    post_msg(BN_SECURITY,
	     TEMPFORMAT(TTLEN + 1, "[安全報告] 站長%s修改%s權限報告", cuser.userid, userid),
	     genbuf, OWNER_SECURITY);
}

void
post_auto_enable_perm(const char *userid, int perm_bit, const char *brdname)
{
    if (!userid || !*userid)
	return;

    const char *perm_name = "管理";
    for (int i = 0; i < NUMPERMS; i++) {
	if ((1 << i) == perm_bit) {
	    perm_name = str_permid[i];
	    break;
	}
    }

    AUTO_STR(title, "[安全報告] 系統自動修改%s權限報告", userid);
    AUTO_STR(msg,
	     "   系統自動為 " ANSI_COLOR(1;32) "%s" ANSI_RESET " 開啟 " ANSI_COLOR(1;33) "%s" ANSI_RESET " 的權限\n\n"
	     "   " ANSI_COLOR(1;37) "修改權限理由是：使用者名列看板 %s 管理名單，由系統自動判定補上靜態權限" ANSI_RESET "\n",
	     userid, perm_name, brdname ? brdname : "");

    post_msg(BN_SECURITY, title, msg, OWNER_SECURITY);
    // usies names the user doing it; name the one given the permission too
    if (strcmp(userid, cuser.userid) == 0)
	log_usies("AutoPerm", TEMPFORMAT(STRLEN, "%s (%s)", brdname ? brdname : "", perm_name));
    else
	log_usies("AutoPerm", TEMPFORMAT(STRLEN, "%s (%s) for %s", brdname ? brdname : "", perm_name, userid));
    log_user_security(userid, "[AutoPerm] Enabled %s on board %s\n", perm_name, brdname ? brdname : "");
}

// Penalties (違規處分) are announced and mailed, from the templates of
// notice.h. Those of police and SYSOPs say so as NAME_POLICE, and who it was
// in BN_POLICELOG.

// For notice.h, which is in UTF-8; to free().
static char *
utf8_of(const char *s)
{
    const size_t sz = strlen(s) * 4 + 1;
    char *out = malloc(sz);
    return out ? MB_TO_UTF8(s, out, sz) : NULL;
}

// Tells what userid got by the template in path: in a mail to userid, or in a
// post on board (NULL: what the template says). police (NULL: the system) and
// details (NULL: none) are as of ticket_t. Returns -1 if it cannot.
static int
tell_penalty(const char *path, bool mail, const char *board,
	     const char *userid, const char *police, const char *reason,
	     const char *result, const char *details)
{
    char title[TTLEN + 1], owner[IDLEN + 2], where[IDLEN + 1];
    char *by = utf8_of(police ? police : ""), *why = utf8_of(reason);
    char *what = utf8_of(result), *found = utf8_of(details ? details : "");
    char *msg = NULL;
    notice_t n = { .text = NULL };
    const ticket_t t = { .userid = userid, .police = police ? by : NULL,
			 .reason = why, .result = what, .details = found,
			 .time = now };
    int ret = -1;

    if (by && why && what && found && notice_or_log(&n, path, mail, &t) == 0) {
	// A mail with its header; post_msg() makes that of a post.
	const char *text = mail ? n.text : n.body;
	const size_t sz = strlen(text) + 1;

	UTF8_TO_MB(n.title, title, sizeof(title));
	UTF8_TO_MB(n.owner, owner, sizeof(owner));
	UTF8_TO_MB(n.board, where, sizeof(where));
	if ((msg = malloc(sz))) {
	    UTF8_TO_MB(text, msg, sz);
	    ret = 0;
	    if (mail)
		save_mailbox(owner, userid, title, msg, NULL, 0,
			     MAILSEND_FLAG_NONE, NULL);
	    else
		ret = post_msg(board ? board : where, title, msg, owner);
	}
	notice_free(&n);
    }
    free(msg);
    free(by);
    free(why);
    free(what);
    free(found);
    return ret;
}

// Posts that userid gets the penalty result for reason, by the current user.
void
violatelaw_post(const char *userid, const char *reason, const char *result)
{
    if (tell_penalty(FN_POLICE_TICKET_POST, false, BN_POLICELOG, userid,
		     cuser.userid, reason, result, NULL) < 0 ||
	tell_penalty(FN_POLICE_TICKET_POST, false, NULL, userid, NAME_POLICE,
		     reason, result, NULL) < 0)
	vmsg("已處分，但無法公告，請檢查 " FN_POLICE_TICKET_POST);
}

// Mails userid the penalty result, with how to pay the ticket.
static void
violatelaw_mail(const char *userid, const char *reason, const char *result)
{
    // The permissions changed.
    sendalert(userid,  ALERT_PWD_PERM);
    if (tell_penalty(FN_POLICE_TICKET_MAIL, true, NULL, userid, NAME_POLICE,
		     reason, result, NULL) < 0)
	vmsg("已處分，但無法寄信通知，請檢查 " FN_POLICE_TICKET_MAIL);
}

// Gives userid a ticket (罰單) for reason, by the current user:
// PERM_VIOLATELAW until it is paid (see save_violatelaw()), posted, mailed,
// and all sessions kicked. Returns 0, or -1 if there is no such user.
int
violatelaw_ticket(const char *userid, const char *reason)
{
    const char *result = "罰單處分";
    int uid = searchuser(userid, NULL);

    if (uid <= 0)
	return -1;
    if (uid == usernum) {
	pwcuViolateLaw();
	violatelaw_post(userid, reason, result);
	violatelaw_mail(userid, reason, result);
	kick_all(userid);
	return 0;
    }

    // Kicked first, as their sessions could save the record over it.
    userec_t u;
    kick_all(userid);
    if (passwd_sync_query(uid, &u) != 0)
	return -1;
    // The counters first, as pwcuViolateLaw().
    bof_bbs_set_perms_t req = {
	.person.bbs_local_user = bof_bbs_local_person(uid, u.firstlogin),
	.set = PERM_VIOLATELAW, .reason = NAME_POLICE };
    bof_bbs_adjust_t a = { .person = req.person, .vl_count = 1,
			   .set = BOF_BBS_SET_TIMEVIOLATELAW,
			   .timeviolatelaw = time4_to_time(now) };
    if (bbs_adjust(NULL, &a, NULL) != BOF_OK ||
	bbs_set_perms(NULL, &req, NULL) != BOF_OK)
	return -1;
    violatelaw_post(userid, reason, result);
    violatelaw_mail(userid, reason, result);
    return 0;
}

// Gives the current user a ticket by the system for reason, with details
// (NULL: none) of what was found, and ends all sessions, this one as well.
void
system_ticket(const char *reason, const char *details)
{
    const char *result = "罰單一張";

    pwcuViolateLaw();
    sendalert(cuser.userid, ALERT_PWD_PERM);
    tell_penalty(FN_SYSTEM_TICKET_POST, false, NULL, cuser.userid, NULL,
		 reason, result, details);
    tell_penalty(FN_SYSTEM_TICKET_MAIL, true, NULL, cuser.userid, NULL,
		 reason, result, details);
    kick_all(cuser.userid);
}

// Pays the ticket (罰單) given by violatelaw_ticket(), after waiting 3 days
// for each ticket ever given, with 1000 for each. (Heat CharlieL)
int
save_violatelaw(void)
{
    char            ok[3];
    int             day;

    setutmpmode(VIOLATELAW);
    clear();
    vs_hdr("繳罰單中心");

    // XXX reload lots of stuff here?
    pwcuReload();
    if (!(cuser.userlevel & PERM_VIOLATELAW)) {
	vmsg("你沒有被開罰單。");
	return 0;
    }

    day =  cuser.vl_count*3 - time4_days_elapsed(now, cuser.timeviolatelaw);
    if (day > 0) {
        vmsgf("依照違規次數(%d), 你還需要 %d 天才能繳罰單",
              cuser.vl_count, day);
	return 0;
    }
    reload_money();
    if (cuser.money < (int)cuser.vl_count * 1000) {
	mvouts(22, 0, TEMPFORMAT(128, ANSI_COLOR(1;31) "這是你第 %d 次違反本站法規"
                 "必須繳出 %d " MONEYNAME "；但你目前只有 %d ，數量不足!!"
                 ANSI_RESET, (int)cuser.vl_count, (int)cuser.vl_count * 1000,
                 cuser.money));
	pressanykey();
	return 0;
    }
    move(5, 0);
    prints("這是你第 %d 次違法 必須繳出 %d " MONEYNAME "\n\n",
	    cuser.vl_count, cuser.vl_count * 1000);
    outs(ANSI_COLOR(1;37) "你是否確定以後不會再犯了？" ANSI_RESET "\n");

    if (!getdata(10, 0, "確定嗎？[y/N]:", ok, sizeof(ok), LCECHO) ||
	ok[0] != 'y')
    {
	move(15, 0);
	outs(ANSI_COLOR(1;31) "不想付嗎？ 還是不知道要按 y ？\n"
	     "請養成看清楚系統訊息的好習慣。\n" ANSI_RESET);
	pressanykey();
	return 0;
    }

    // Ptt: check one more time -- atomically, so another login can't spend
    // the money between the check and the debit.
    if (pay_if_enough(1000 * (int)cuser.vl_count, "繳付罰單 (#%d)", cuser.vl_count) < 0) {
	log_filef("log/violation",
		"%s pay-violation error: race-conditionn hack?\n",
		cuser.userid);
	vmsg(MONEYNAME "怎麼忽然不夠了？ 試圖欺騙系統被查到將砍帳號！");
	return 0;
    }
    pwcuSaveViolateLaw();
    log_filef("log/violation",
	    "%s pay-violation: $%d complete.\n",
	    cuser.userid, (int)cuser.vl_count*1000);

    vmsg("罰單已付，請重新登入。");
    u_exit("save_violate");
    exit(0);
    return 0;
}

void
post_newboard(const char *bgroup, const char *bname, const char *bms)
{
    post_msg("Record",
	     TEMPFORMAT(TTLEN + 1, "[新板成立] %s", bname),
	     TEMPFORMAT(ANSILINELEN, "%s 開了一個新板 %s : %s\n\n新任板主為 %s\n\n恭喜*^_^*\n",
			cuser.userid, bname, bgroup, bms),
	     OWNER_SYSTEM);
}

// reporter: who detected it, NULL for the system.
void post_policelog_spam(const char *bname, const char *attach_file,
			 const char *reporter)
{
    assert(attach_file && *attach_file);
    post_msg2(BN_POLICELOG,
		  TEMPFORMAT(STRLEN, "[報告] %s:偵測到不當發言", cuser.userid),
		  TEMPFORMAT(ANSILINELEN, "%s 偵測到 %s 試圖於 %s %s 發表不當言論，\n"
			     "原文如下 (不予發出，但有備份至使用者信箱):\n%s\n\n",
			     reporter ? reporter : "系統",
			     cuser.userid, bname ? "看板" : "郵件", bname ? bname : "",
			     MSG_SEPARATOR),
		  OWNER_SYSTEM, attach_file);
}

void
post_policelog2(const char *bname, const char *atitle, const char *action,
                const char *reason, const int toggle, const char *attach_file)
{
    char title[TTLEN + 1], body[ANSILINELEN];
    bbs_format_policelog(title, sizeof(title), body, sizeof(body),
                         cuser.userid, fromhost, bname, atitle, action,
                         reason, toggle);
    post_msg2(BN_POLICELOG, title, body, OWNER_SYSTEM, attach_file);
}

void
post_policelog(const char *bname, const char *atitle, const char *action,
               const char *reason, const int toggle) {
    return post_policelog2(bname, atitle, action, reason, toggle, NULL);
}
