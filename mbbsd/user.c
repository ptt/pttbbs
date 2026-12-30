#define PWCU_IMPL
#include "bbs.h"
#include "psb.h"
#include "comments.h"

// Deletes an account; tag tells how, in usies and the log of accounts
// posted to Security (FN_ACCOUNT_EVENTS), and reason why, kept with it.
int
kill_user_as(int id, const char *userid, const char *tag, const char *reason)
{
    if (!userid || id <= 0) return -1;
    char *reason_utf8 = bbs_text_to_bof_dup(reason);
    int ret = purge_user_account(id, userid, tag, (uint32_t)usernum,
                                 reason_utf8 ? reason_utf8 : reason);
    free(reason_utf8);
    // Kept (e.g. person.svc did not answer): so are its mails and marks.
    if (ret)
	return ret;
    // Its mails, read marks and moderator seats go with it.
    bof_actor_t me = mbbsd_user_actor();
    bof_purge_person_t req = { .name = userid, .bbs_person = (uint32_t)id };
    bof_purge_person(&me, &req);
    return ret;
}

int
kill_user(int id, const char *userid, const char *reason)
{
    return kill_user_as(id, userid, "KILL", reason);
}

int
remove_user(int id, const char *userid, const char *reason)
{
    if (!userid || id <= 0) return -1;
    char *reason_utf8 = bbs_text_to_bof_dup(reason);
    int ret = remove_user_account(id, userid, "REMOVE", (uint32_t)usernum,
                                  reason_utf8 ? reason_utf8 : reason);
    free(reason_utf8);
    return ret;
}

// New accounts get fewer free mails and stricter content checks.
bool
is_new_account(const userec_t *u)
{
    return u->numlogindays < NEW_ACCOUNT_LOGINDAYS;
}

int
u_loginview(void)
{
    int             i, in;
    unsigned int    pbits = cuser.loginview;

    do {
        vs_hdr("設定進站畫面");
        move(4, 0);
        for (i = 0; i < NUMVIEWFILE && loginview_file[i][0]; i++) {
            // ignore those without file name
            if (!*loginview_file[i][0])
                continue;
            prints("    %c. %-20s %-15s \n", 'A' + i,
                   loginview_file[i][1], ((pbits >> i) & 1 ? "ˇ" : "Ｘ"));
        }

        in = i; // max i
        i = vmsgf("請按 [A-%c] 切換設定，按 [Return] 結束：", 'A'+in-1);
        if (i == '\r')
            break;

        // process i
        i = tolower(i) - 'a';
        if (i >= in || i < 0 || !*loginview_file[i][0]) {
            bell();
            continue;
        }
        pbits ^= (1 << i);
    } while (1);

    if (pbits != cuser.loginview) {
	pwcuSetLoginView(pbits);
    }
    return 0;
}

/* TODO(piaip) 把這自動化？ */
int u_cancelbadpost(void)
{
   int day, prev = cuser.badpost;
   char ans[3];
   int pass_verify = 1;

   // early check.
   if(cuser.badpost == 0) {
       vmsg("你並沒有退文.");
       return 0;
   }

   // early check for race condition
   // XXX 由於帳號API已同步化 (pwcuAPI*) 所以這個 check 可有可無
   if(utmp_person(currutmp->person_id, 2)) {
       vmsg("請登出其他視窗, 否則不受理.");
       return 0;
   }

   // XXX reload account here? (also simply optional)
   pwcuReload();
   prev = cuser.badpost; // since we reloaded, update cache again.
   if (prev <= 0) return 0;

   // early check for time (must do again later)
   day = time4_days_elapsed(now, cuser.timeremovebadpost);
   if (day < BADPOST_CLEAR_DURATION) {
       vmsgf("離下次可以申請解除尚有 %d 天。", BADPOST_CLEAR_DURATION - day);
       return 0;
   }

   // 某些 user 會一直失敗，原因不明；由 vmsg 改為 getdata.
   clear();
   // 無聊的 disclaimer...
   mvprints(1, 0, "預計退文將由 %d 篇變為 %d 篇，確定嗎[y/N]? ", prev, prev-1);
   do {
       if (vgets(ans, sizeof(ans), VGET_LOWERCASE | VGET_ASCII_ONLY) < 1 ||
           ans[0] != 'y') { pass_verify = 0; break; }
       mvprints(3, 0, "我願意遵守站方規定,組規,以及板規[y/N]? ");
       if (vgets(ans, sizeof(ans), VGET_LOWERCASE | VGET_ASCII_ONLY) < 1 ||
           ans[0] != 'y') { pass_verify = 0; break; }
       mvprints(5, 0, "我願意尊重與不歧視族群,不鬧板,尊重各板主權力[y/N]?");
       if (vgets(ans, sizeof(ans), VGET_LOWERCASE | VGET_ASCII_ONLY) < 1 ||
           ans[0] != 'y') { pass_verify = 0; break; }
       mvprints(7, 0, "我願意謹慎發表有意義言論,不謾罵攻擊,不跨板廣告[y/N]?");
       if (vgets(ans, sizeof(ans), VGET_LOWERCASE | VGET_ASCII_ONLY) < 1 ||
           ans[0] != 'y') { pass_verify = 0; break; }
   } while (0);

   if(!pass_verify)
   {
       vmsg("回答有誤，刪除失敗。請仔細看清站規與系統訊息後再來申請刪除.");
       return 0;
   }

   if (pwcuCancelBadpost() != 0) {
       vmsg("刪除失敗，請洽站務人員。");
       return 0;
   }

   log_filef("log/cancelbadpost.log",
	   "%s 刪除一篇退文 (%d -> %d 篇)\n",
	   cuser.userid, prev, cuser.badpost);

   vmsgf("恭喜您已成功刪除一篇退文 (由 %d 變為 %d 篇)",
	   prev, cuser.badpost);
   return 0;
}

static int
is_user_board_moderator(const boardheader_t *bhdr, const userec_t *u GCC_UNUSED, int id)
{
    if (!bhdr || !bhdr->brdname[0] || id <= 0)
        return 0;
    for (int m = 0; m < MAX_BMs; m++)
        if (user_person(&bhdr->moderators[m]) == (uint32_t)id)
            return 1;
    return 0;
}

/* Asks for the current password, and the 2FA code when 2FA is enabled, as
 * before changing a password-reset channel: brief access to a logged-in
 * session must not turn into a lasting account takeover. Returns 0 when
 * both are right; otherwise says so, adding nochange, and returns -1. */
int
reauth_password_and_2fa(const char *nochange)
{
    userec_t u;
    char pw[PW_PLAIN_SIZE];

    clear();
    outs("請先確認您的身分。\n");
    if (!getdata(2, 0, "請輸入您的登入密碼: ", pw, sizeof(pw), NOECHO)) {
	vmsgf("密碼錯誤，%s。", nochange);
	return -1;
    }
    // Check against the record on disk, read once the password is typed,
    // not cuser: another session may have changed the password or 2FA
    // since this one loaded cuser, or while the prompt waited.
    if (passwd_sync_query(usernum, &u) != 0 ||
	strcmp(u.userid, cuser.userid) != 0 ||
	u.firstlogin != cuser.firstlogin) {
	explicit_bzero(pw, sizeof(pw));
	vmsgf("系統錯誤，%s。", nochange);
	return -1;
    }
    if (!checkuser_passwd(&u, pw)) {
	vmsgf("密碼錯誤，%s。", nochange);
	return -1;
    }
    if (u.u_2fa) {
	char code_in[TFA_INPUT_LEN + 1];
	bof_person_ref_t me = {
	    .bbs_local_user = bof_bbs_local_person(usernum, u.firstlogin) };
	if (!getdata(4, 0, "請輸入當前 6 位數 2FA 驗證碼: ", code_in,
		     sizeof(code_in), DOECHO) ||
	    bof_bbs_verify_2fa(NULL, &me, code_in) != BOF_OK) {
	    vmsgf("驗證碼錯誤，%s。", nochange);
	    return -1;
	}
    }
    return 0;
}

static const char *
reg_display_trim(const char *src, char *buf, size_t bufsz, size_t max_cols)
{
    size_t i = 0, cols = 0;
    if (!src) return "";
    if (strlen(src) <= max_cols) return src;
    size_t limit = max_cols > 2 ? max_cols - 2 : max_cols;
    while (src[i] && cols < limit && i + 2 < bufsz) {
        if ((unsigned char)src[i] >= 0x80 && src[i + 1]) {
            if (cols + 2 > limit) break;
            buf[i] = src[i];
            buf[i + 1] = src[i + 1];
            i += 2;
            cols += 2;
        } else {
            buf[i] = src[i];
            i++;
            cols++;
        }
    }
    if (src[i] && i + 2 < bufsz) {
        buf[i++] = '.';
        buf[i++] = '.';
    }
    buf[i] = '\0';
    return buf;
}

void
user_display(const userec_t * u, int adminmode)
{
    int             diff = 0;
    char            genbuf[200];

    // Many fields are available (and have sync issue) in user->query,
    // so let's minimize fields here.

    clrtobot();
    prints(
	   "        " ANSI_COLOR(30;41) "┴┬┴┬┴┬" ANSI_RESET
           "  " ANSI_COLOR(1;30;45) "    使 用 者" " 資 料        "
	   "     " ANSI_RESET "  " ANSI_COLOR(30;41) "┴┬┴┬┴┬" ANSI_RESET
           "\n");
    prints("\t代號暱稱: %s (%s)\n", u->userid, u->nickname);

    // This funciton is called with adminmode == 0 only to display the user's
    // own information. Limit displaying register info of other users to
    // PERM_ACCOUNT and PERM_ACCTREG.
    // For PERM_ACCTREG, this is used when reviewing register forms.
    if (!adminmode || user_may(BOF_CAN_APPROVE_REGISTRATION_APPLICATION)) {
	person_regform_t rf;
	char tbuf[180];
	int has_rf = person_svc_regform_get_any(u->person_id, &rf) > 0;
	prints("\t真實姓名: %s", reg_display_trim((has_rf && rf.realname[0]) ? rf.realname : u->realname, tbuf, sizeof(tbuf), 58));
	prints(" %s", u->uflag & UF_FOREIGN ? "(外籍)" : "");
	outs("\n"); // end of realname
	prints("\t職業學歷: %s\n", reg_display_trim((has_rf && rf.career[0]) ? rf.career : u->career, tbuf, sizeof(tbuf), 58));
	prints("\t居住地址: %s\n", reg_display_trim((has_rf && rf.address[0]) ? rf.address : u->address, tbuf, sizeof(tbuf), 58));

	prints("\t聯絡信箱: %s\n", u->email);
    }
    prints("\t%6s幣: %d " MONEYNAME "\n", BBSMNAME, u->money);
    prints("\t是否成年: %s滿18歲\n", u->over_18 ? "已" : "未");

    prints("\t註冊日期: %s (已滿 %d 天)\n",
	    Cdate4(&u->firstlogin), time4_days_elapsed(now, u->firstlogin));

    // See comment above
    if (adminmode && user_may(BOF_CAN_APPROVE_REGISTRATION_APPLICATION)) {
	userlevel_str(u->userlevel, genbuf);
	prints("\t帳號權限: %s\n", genbuf);
	prints("\t認證紀錄: %s\n", u->justify);
    }

    {
	char mail_quota_buf[32];
	int nmails = 0;
	int today_mails = StatGetUserDailyMail(u->userid);
	if (today_mails < 0)
	    today_mails = 0;
	bof_bbs_get_mailbox_counts(u->userid, &nmails, NULL, NULL);
	if (user_is_mail_quota_exempt(u)) {
	    snprintf(mail_quota_buf, sizeof(mail_quota_buf), "%d 封", today_mails);
	} else {
	    snprintf(mail_quota_buf, sizeof(mail_quota_buf), "%d/%d 封",
		     today_mails, user_get_daily_free_mail_limit(u));
	}
	prints("\t私人信箱: %d 封  (購買信箱: %d 封, 今日寄信: %s)\n",
	       nmails,
	       u->exmailbox, mail_quota_buf);
    }
    prints("\t使用記錄: " STR_LOGINDAYS " %d " STR_LOGINDAYS_QTY
           ,u->numlogindays);
    prints(" / 文章 %d 篇\n", u->numposts);

    if (adminmode) {
        prints("\t最後上線: %s (掛站時每日增加) / %s\n",
               Cdate4(&u->lastlogin), u->lasthost);
    } else {
	diff = (int)(time4_diff(now, login_start_time) / 60);
	prints("\t停留期間: %d 小時 %2d 分\n",
	       diff / 60, diff % 60);
    }

    /* Thor: 想看看這個 user 是那些板的板主 */
    if (u->userlevel & PERM_BM) {
	int             i;
	boardheader_t  *bhdr;
	int             total = 0;

	int unum = searchuser(u->userid, NULL);
	for (i = num_boards(), bhdr = bcache; i > 0; i--, bhdr++) {
	    if (is_user_board_moderator(bhdr, u, unum))
		total++;
	}

	if (total == 0) {
	    prints("\t擔任板主: (無)\n");
	} else {
	    const int max_col = 78;
	    int col = 18; // 	 (8) + "..." (10) = 18
	    int printed = 0;

	    outs("	擔任板主: ");

	    for (i = num_boards(), bhdr = bcache; i > 0; i--, bhdr++) {
		if (!is_user_board_moderator(bhdr, u, unum))
		    continue;

		int blen = strlen(bhdr->brdname);
		int needed = blen + 1;
		int remaining = total - printed;

		if (remaining > 1) {
		    char trunc_buf[32];
		    snprintf(trunc_buf, sizeof(trunc_buf), "... (共 %d 個板)", total);
		    int trunc_len = stream_width(trunc_buf);
		    if (col + needed + trunc_len > max_col) {
			outs(trunc_buf);
			break;
		    }
		}

		if (col + needed > max_col) {
		    prints("... (共 %d 個板)", total);
		    break;
		}

		outs(bhdr->brdname);
		outc(' ');
		col += needed;
		printed++;
	    }
	    outc('\n');
	}
    }

    // conditional fields
    if (IS_ENABLED(CONFIG_ASSESS))
	prints("\t退文數目: %u\n", (unsigned int)u->badpost);

    if (IS_ENABLED(CONFIG_ANGEL) && adminmode)
	prints("\t小 天 使: %s\n",
		u->myangel[0] ? u->myangel : "無");

    outs("        " ANSI_COLOR(30;41) "┴┬┴┬┴┬┴┬┴┬┴┬┴┬┴┬┴┬┴┬┴┬┴"
	 "┬┴┬┴┬┴┬" ANSI_RESET);
    if (!adminmode)
    {
	outs((u->userlevel & PERM_ACCEPTED) ?
		"\n您的帳號已通過認證，歡迎加入本站" :
		"\n您的帳號尚未通過認證，請至 (U) -> (R) 進行帳號認證");
    } else {
	user_flags_str(u, genbuf, sizeof(genbuf));
	prints("\n其它資訊: %s\n", genbuf);
    }
}

// Kicks every session of user, and waits for each to save and leave the
// utmp, as callers then change or delete the account. Mine, if one, is last.
void
kick_all(const char *user)
{
    uint32_t person = person_find(user, NULL);
    bool mine = false;
    userinfo_t *ui = NULL;
    if (!person)
	return;

    // Kicked ones are gone by then (or sleep after a crash, which the search
    // skips), so the next is the first that isn't mine.
    for (;;) {
	pid_t pid;
	int n = 1;

	while (person && (ui = utmp_person(person, n)) && ui == currutmp) {
	    mine = true;
	    n++;
	}
	if (!ui)
	    break;
	pid = ui->pid;
	// Gone since the search, maybe for someone else's login: look again.
	if (pid <= 0 || ui->person_id != person)
	    continue;
	log_usies("KICK ALL", user);
	if (kill(pid, SIGHUP) == 0) {
	    while (ui->pid == pid && ui->mode != DEBUGSLEEPING &&
		   kill(pid, 0) == 0)
		usleep(10000);
	}
	// Gone without leaving the utmp: clear its entry.
	if (ui->pid == pid && ui->mode != DEBUGSLEEPING)
	    purge_utmp(ui);
    }
    if (mine)
	raise(SIGHUP);
}

void
violate_law(userec_t * u, int unum)
{
    // The reasons of tickets, whether to delete the posts of the user in
    // BN_ALLPOST (and so on the boards they were posted to), and whether to
    // ask who reported it.
    static const struct {
        const char *reason;
        bool allpost, ask;
    } tickets[] = {
        { "Cross-post", true, false },
        { "亂發廣告信", true, false },
        { "亂發連鎖信", false, false },
        { "騷擾站上使用者", false, true },
    };
    char            ans[4], ans2[4];
    char            reason[128];
    bool            allpost = false;
    int             i;

    move(1, 0);
    clrtobot();
    move(2, 0);
    for (i = 0; i < (int)ARRAY_SIZE(tickets); i++)
        prints("(%d)%s ", i + 1, tickets[i].reason);
    outs("\n(8)其他以罰單處置行為 (9)砍 id 行為\n");
    getdata(5, 0, "(0)結束", ans, 3, DOECHO);
    i = ans[0] - '1';
    if (i >= 0 && i < (int)ARRAY_SIZE(tickets)) {
        if (tickets[i].ask) {
            while (!getdata(7, 0, "請輸入被檢舉理由以示負責：", reason, 50,
                            DOECHO));
            strlcat(reason, "[", sizeof(reason));
            strlcat(reason, tickets[i].reason, sizeof(reason));
            strlcat(reason, "]", sizeof(reason));
        } else {
            strlcpy(reason, tickets[i].reason, sizeof(reason));
        }
        allpost = tickets[i].allpost;
    } else if (ans[0] == '8' || ans[0] == '9') {
        while (!getdata(7, 0, "請輸入理由以示負責：", reason, 50, DOECHO));
    } else {
        return;
    }
    getdata(8, 0, MSG_SURE_NY, ans2, 3, LCECHO);
    if (*ans2 != 'y')
	return;
    if (ans[0] == '9') {
	if (HasUserPerm(PERM_POLICE) && u->numlogindays > 60)
	{
	    vmsg("使用者" STR_LOGINDAYS "超過 60，無法砍除。");
	    return;
	}

        kick_all(u->userid);
	delete_allpost(u->userid);
        remove_user(unum, u->userid, reason);
	violatelaw_post(u->userid, NULL, reason, "砍除 ID", NULL);
    } else {
	violatelaw_ticket(u->userid, NULL, reason, NULL);
        if (allpost)
            delete_allpost(u->userid);
    }
    pressanykey();
}

typedef struct {
    const char *desc;
    const int flag, perm;
    const char *(*getter)(int flag);
    int (*setter)(int flag);
} CustomItem;

static const char *uflag_getter(int flag)
{
    return HasUserFlag(flag) ? ANSI_COLOR(1;36) "Y 是" ANSI_RESET : "N 否";
}

static int uflag_setter(int flag)
{
    return pwcuToggleUserFlag(flag);
}

static const char * GCC_UNUSED angel_getter(int flag GCC_UNUSED)
{
    static const char *msgs[ANGELPAUSE_MODES] = {
        "開放 (接受所有小主人發問)",
        "停收 (只接受已回應過的小主人的問題)",
        "關閉 (停止接受所有小主人的問題)",
    };
    return msgs[currutmp->angelpause % ARRAY_SIZE(msgs)];
}
static int GCC_UNUSED angel_setter(int flag GCC_UNUSED)
{
    angel_toggle_pause();
    return 0;
}

static const char *comment_theme_getter(int flag GCC_UNUSED)
{
    return comment_theme_name(comment_pref_theme());
}

static int comment_theme_setter(int flag GCC_UNUSED)
{
    comment_next_pref_theme();
    return 0;
}

static const char *Getter(const CustomItem *item)
{
    assert(item->flag || item->getter);
    const char *(*getter)(int flag) = item->getter;
    if (!getter)
        getter = uflag_getter;

    return getter(item->flag);
}

static int Setter(const CustomItem *item)
{
    assert(item->flag || item->setter);
    int (*setter)(int flag) = item->setter;
    if (!setter)
        setter = uflag_setter;

    return setter(item->flag);
}

static const CustomItem items[] = { {
        .desc = "ADBANNER   顯示動態看板",
        .flag = UF_ADBANNER,
    }, {
        .desc = "ADBANNER   顯示使用者心情點播(需開啟動態看板)",
        .flag = UF_ADBANNER_USONG,
    }, {
        .desc = "MAIL       拒收站外信",
        .flag = UF_REJ_OUTTAMAIL,
    }, {
        .desc = "BACKUP     預設備份信件與其它記錄",
        .flag = UF_DEFBACKUP,
    }, {
        .desc = "MYFAV      新看板自動進我的最愛",
        .flag = UF_FAV_ADDNEW,
    }, {
        .desc = "MYFAV      單色顯示我的最愛",
        .flag = UF_FAV_NOHILIGHT,
    }, {
        .desc = "DBCS       禁止在雙位元中使用色碼(去除一字雙色)",
        .flag = UF_DBCS_NOINTRESC,
    }, {
#ifdef USE_PFTERM
        .desc = "CURSOR     使用光棒式游標",
        .flag =  UF_CURSOR_STANDOUT,
    }, {
#endif
        .desc = "CURSOR     使用舊式實心圓游標●",
        .flag =  UF_CURSOR_LEGACY,
#ifdef USE_MOUSE
    }, {
        .desc = "MOUSE      啟用滑鼠支援",
        .flag =  UF_MOUSE,
#endif
    }, {
        .desc = "PAGER      OFO訊息: ^R 先選對象再按 Enter 輸入",
        .flag =  UF_CHAT_OFO,
    }, {
        .desc = "COMMENT    留言色彩主題",
        .getter = comment_theme_getter,
        .setter = comment_theme_setter,
#if IS_ENABLED(CONFIG_RATING)
    }, {
        .desc = "COMMENT    傳統推文模式",
        .flag = UF_LEGACY_RECOMMEND,
#endif
    }, {
        .desc = "ANGEL      小天使神諭呼叫器: ",
        .perm = PERM_ANGEL,
        .getter = angel_getter,
        .setter = angel_setter,
    },
};

typedef struct {
    int valid_indices[ARRAY_SIZE(items)];
    int valid_count;
} customize_ctx_t;

// Kept const to stay in .rodata / .data.rel.ro and avoid dirtying .data RSS.
static const VCOL customize_coldefs[] = {
    {"", 1, 1, 100},
    {"  項", 6, 6, 20},
    {"項目", 30, 54, 80},
    {"設定值", 10, 30, 100},
    {0},
};
#define CUSTOMIZE_COLS (ARRAY_SIZE(customize_coldefs) - 1)

static int customize_header(PSB_CTX *ctx) {
    vs_draw_hdr2("偏好設定列表", "調整介面顯示與操作偏好");
    move(2, 0);
    psb_render_header_columns(ctx, NULL);
    return 0;
}

static int customize_footer(PSB_CTX *ctx GCC_UNUSED) {
    vs_footer("偏好設定",
              " (↑/↓/PgUp/PgDn)移動 (Enter/Space/→)切換/修改 (q/←)結束");
    move(b_lines - 1, 0);
    return 0;
}

static int customize_renderer(int i, PSB_CTX *ctx) {
    customize_ctx_t *cx = (customize_ctx_t *)ctx->cmd.priv;
    int item_idx = cx->valid_indices[i];
    const CustomItem *item = &items[item_idx];
    const char *val = Getter(item);

    char num[32];
    SNPRINTF(num, "  " ANSI_COLOR(1;36) "%c" ANSI_RESET ".", 'a' + i);

    render_columns(ctx, "", num, item->desc, val);
    return 0;
}

static int customize_cmd_toggle(cmd_ctx_t *ctx) {
    customize_ctx_t *cx = (customize_ctx_t *)ctx->priv;
    assert(ctx->curr >= 0 && ctx->curr < (int)ARRAY_SIZE(items));
    Setter(&items[cx->valid_indices[ctx->curr]]);
    ctx->redraw = true;
    return 0;
}

static int customize_on_key(PSB_CTX *ctx) {
    customize_ctx_t *cx = (customize_ctx_t *)ctx->cmd.priv;
    int sel = ctx->cmd.key - 'a';
    if (sel >= 0 && sel < cx->valid_count) {
        ctx->cmd.curr = sel;
        Setter(&items[cx->valid_indices[sel]]);
        ctx->cmd.redraw = true;
        return 0;
    }
    return PSB_NA;
}

static const cmd_t customize_cmds[] = {
    { KEY_ENTER, "切換/修改", "切換或修改選取的個人化設定項目", customize_cmd_toggle, 0, CMD_PRIO_MAX, true },
    { KEY_RIGHT, NULL, NULL, customize_cmd_toggle, 0, CMD_PRIO_NONE, true },
    { ' ', NULL, NULL, customize_cmd_toggle, 0, CMD_PRIO_NONE, true },
    { 0, NULL, NULL, NULL, 0, CMD_PRIO_NONE }
};

void Customize(void)
{
    customize_ctx_t cx;
    cx.valid_count = 0;
    for (size_t i = 0; i < ARRAY_SIZE(items); i++) {
        if (!IS_ENABLED(CONFIG_ANGEL) && items[i].perm == PERM_ANGEL)
            continue;
        if (items[i].perm && !HasUserPerm(items[i].perm))
            continue;
        cx.valid_indices[cx.valid_count++] = i;
    }

    PSB_CTX ctx = {
        .cmd = {
            .curr = 0,
            .total = cx.valid_count,
            .priv = &cx,
            .caption = "個人化設定",
        },
        .header_lines = 3,
        .footer_lines = 2,
        .allow_pbs_version_message = 0,
        .cols = CUSTOMIZE_COLS,
        .vcols = customize_coldefs,
        .col_paddings = 2,
        .header = customize_header,
        .footer = customize_footer,
        .renderer = customize_renderer,
        .on_key = customize_on_key,
        .cmds = customize_cmds,
    };

    psb_main(&ctx);

    grayout(1, b_lines - 2, GRAYOUT_DARK);
    move(b_lines - 1, 0);
    clrtoeol();

    term_enable_mouse(term_get_mouse_mode());
    redrawwin(); // in case we changed output pref (like DBCS)
    vmsg("設定完成");
}

static void set_chess(const char *name, int y,
                      uint16_t *p_win, uint16_t *p_lose, uint16_t *p_tie) {
    char buf[STRLEN];
    char *p;
    char *strtok_pos;
    if (!getdata_str(y, 0,
                TEMPFORMAT(STRLEN, "%s 戰績 勝/敗/和:", name),
                buf, 5 * 3 + 3, DOECHO,
                TEMPFORMAT(STRLEN, "%d/%d/%d", *p_win, *p_lose, *p_tie)))
        return;
    p = strtok_r(buf, "/\r\n", &strtok_pos);
    if (!p) return;
    *p_win = atoi(p);
    p = strtok_r(NULL, "/\r\n", &strtok_pos);
    if (!p) return;
    *p_lose = atoi(p);
    p = strtok_r(NULL, "/\r\n", &strtok_pos);
    if (!p) return;
    *p_tie = atoi(p);
}

static bool
uinfo_is_admin_field(const vform_field_t *field, const void *data, void *priv)
{
    (void)field;
    (void)data;
    return priv != NULL && *(const int *)priv != 0;
}

static const vform_field_t user_profile_fields[] = {
    VFORM_FIELD_TEXT("暱稱", "使用者暱稱", NULL, userec_t, nickname, 0, NULL),
    {
        .label = "真實姓名",
        .hint = "使用者真實姓名 (管理員限定)",
        .type = VFORM_TEXT,
        .offset = offsetof(userec_t, realname),
        .size = MEMBER_SIZE(userec_t, realname),
        .is_visible = uinfo_is_admin_field,
    },
    {
        .label = "居住地址",
        .hint = "使用者居住地址 (管理員限定)",
        .type = VFORM_TEXT,
        .offset = offsetof(userec_t, address),
        .size = MEMBER_SIZE(userec_t, address),
        .is_visible = uinfo_is_admin_field,
    },
    {
        .label = "學歷職業",
        .hint = "使用者學歷職業 (管理員限定)",
        .type = VFORM_TEXT,
        .offset = offsetof(userec_t, career),
        .size = MEMBER_SIZE(userec_t, career),
        .is_visible = uinfo_is_admin_field,
    },
    VFORM_FIELD_BOOL("年滿 18 歲", "本站部份看板可能有限制級內容只適合成年人士閱讀", userec_t, over_18),
};

static const vform_def_t user_profile_form = {
    .title        = "修改個人資料",
    .subtitle     = "請修改個人資料，完成後按 Ctrl-X 儲存",
    .mode         = VFORM_MODE_INPLACE,
    .fields       = user_profile_fields,
    .num_fields   = ARRAY_SIZE(user_profile_fields),
};

static void
user_browse_bm(const char *userid)
{
    int nboards = num_boards();
    if (nboards <= 0) {
	vmsg("系統目前無看板資料。");
	return;
    }

    const boardheader_t **bm_list = calloc(nboards, sizeof(const boardheader_t *));
    if (!bm_list)
	return;

    int unum = searchuser(userid, NULL);
    userec_t u = {0};
    if (unum > 0 && passwd_query(unum, &u) != 0)
        memset(&u, 0, sizeof(u));

    int count = 0;
    for (int i = 0; i < nboards; i++) {
	if (is_user_board_moderator(&bcache[i], &u, unum))
	    bm_list[count++] = &bcache[i];
    }

    if (count == 0) {
	free(bm_list);
	vmsg("未擔任任何看板板主。");
	return;
    }

    int page = 0;
    int page_size = b_lines - 2;
    if (page_size < 5)
	page_size = 5;
    int total_pages = (count + page_size - 1) / page_size;

    while (1) {
	vs_hdr(TEMPFORMAT(80, "擔任板主清單: %s (共 %d 個看板)", userid, count));

	move(1, 0);
	prints(ANSI_COLOR(1;37;44) " 編號 看板名稱       類別  看板標題                       共同板主            " ANSI_RESET "\n");

	int start = page * page_size;
	int end = start + page_size;
	if (end > count)
	    end = count;

	for (int i = start; i < end; i++) {
	    const boardheader_t *bp = bm_list[i];
	    move(2 + (i - start), 0);
	    clrtoeol();
	    prints(" %3d. %-13s [%-4.4s] ", i + 1, bp->brdname, bp->bclass);
	    vfill(30, VFILL_NO_BORDER, bp->desc);
	    outc(' ');
	    char bm_buf[BOARD_MODERATORS_FORMAT_SIZE];
	    board_format_moderators(bp, bm_buf, sizeof(bm_buf));
	    char full_bm[BOARD_MODERATORS_FORMAT_SIZE + sizeof(bp->moderator_notes) + 1];
	    if (bm_buf[0] && bp->moderator_notes[0])
		snprintf(full_bm, sizeof(full_bm), "%s/%s", bm_buf, bp->moderator_notes);
	    else if (bm_buf[0])
		strlcpy(full_bm, bm_buf, sizeof(full_bm));
	    else
		strlcpy(full_bm, bp->moderator_notes, sizeof(full_bm));
	    vfill(20, VFILL_NO_BORDER, full_bm);
	    outc('\n');
	}
	clrtobot();

	move(b_lines, 0);
	clrtoeol();
	if (total_pages > 1) {
	    prints(ANSI_COLOR(34;46) "  第 %d/%d 頁 (共 %d 個看板)  " ANSI_COLOR(31;47)
		   "  [Space/PgDn]下一頁  [PgUp]上一頁  [Q]離開  " ANSI_RESET,
		   page + 1, total_pages, count);
	} else {
	    prints(ANSI_COLOR(34;46) "  共 %d 個看板  " ANSI_COLOR(31;47)
		   "  (請按任意鍵離開)  " ANSI_RESET, count);
	}

	int ch = vkey();
	if (total_pages <= 1)
	    break;

	if (ch == 'q' || ch == 'Q' || ch == KEY_LEFT || ch == ESC_CHR || ch == '0')
	    break;
	if (ch == ' ' || ch == 'n' || ch == 'N' || ch == KEY_PGDN || ch == KEY_DOWN || ch == KEY_RIGHT || ch == KEY_ENTER) {
	    if (page + 1 < total_pages)
		page++;
	    else
		page = 0;
	} else if (ch == 'p' || ch == 'P' || ch == KEY_PGUP || ch == KEY_UP) {
	    if (page > 0)
		page--;
	    else
		page = total_pages - 1;
	}
    }

    free(bm_list);
}

void
uinfo_query(const char *orig_uid, int adminmode, int unum)
{
    userec_t        x;
    int    i = 0, fail;
    unsigned rename_flags = 0;  // a sysop's decisions, BOF_BBS_RENAME_*
    int             ans;
    const char     *prompt;
    char            buf[STRLEN];
    char            genbuf[200];
    char	    pre_confirmed = 0;
    int y = 0;
    int perm_changed;
    char perm_reason[30] = "";
    int money_changed;
    int mail_exempt_changed = 0;
    int pw_changed = 0;
    int new_mail_exempt = 0;
    int tokill = 0;
    char kill_reason[STRLEN] = "";
    int changefrom = 0;
    int xuid;

    fail = 0;
    money_changed = perm_changed = 0;

    // verify unum
    xuid = getuser(orig_uid, &x);
    if (xuid == 0)
    {
	vmsgf("找不到使用者 %s。", orig_uid);
	return;
    }
    if (xuid != unum)
    {
	move(b_lines-1, 0); clrtobot();
	prints(ANSI_COLOR(1;31) "錯誤資訊: unum=%d (lookup xuid=%d)"
		ANSI_RESET "\n", unum, xuid);
	vmsg("系統錯誤: 使用者資料號碼 (unum) 不合。請至 " BN_BUGREPORT "報告。");
	return;
    }
    if (strcmp(orig_uid, x.userid) != 0)
    {
	move(b_lines-1, 0); clrtobot();
	prints(ANSI_COLOR(1;31) "錯誤資訊: userid=%s (lookup userid=%s)"
		ANSI_RESET "\n", orig_uid, x.userid);
	vmsg("系統錯誤: 使用者 ID 記錄不不合。請至 " BN_BUGREPORT "報告。");
	return;
    }

    // The record as loaded, to tell what this call changed.
    const userec_t x_orig = x;

prompt_again:
    if (adminmode)
	prompt = "(1)資料(2)密碼(3)權限(4)砍帳(5)改ID(7)審判(8)退文(M)信箱(B)板主(V)驗證(P)清除[0]";
    else
	prompt = "請選擇 (1)修改資料 (2)設定密碼 (M)聯絡信箱 (B)擔任板主 (V)驗證資料 [0]結束 ";
    ans = vans(prompt);

    if (ans != '1' && ans != '2' && ans != 'v' && ans != 'b' && ans != 'm'
	    && !adminmode)
	ans = '0';

    if (ans == '1' || ans == '3') {
	clear();
	y = 1;
	move(y++, 0);
	outs(MSG_UID);
	outs(x.userid);
    }

    if (adminmode &&
	((ans >= '1' && ans <= '5') || ans == '7' || ans == '8') &&
	utmp_person(unum, 1))
    {
	if (vans("使用者目前正在線上，修改資料會先踢下線。確定要繼續嗎？ (y/N): ")
		!= 'y')
		return;
	if (unum == usernum &&
	    vans("您正試圖修改自己的帳號；這可能會造成帳號損毀，確定要繼續嗎？ (y/N): ")
	    != 'y')
		return;
    }
    switch (ans) {
    case 'b':
	user_browse_bm(x.userid);
	clear();
	if (adminmode)
	    vs_hdr("使用者設定");
	else
	    redraw_title("個人設定區", BBSNAME);
	move(1, 0);
	user_display(&x, adminmode);
	goto prompt_again;

    case 'm':
	if (!adminmode) {
	    // The contact email is a password-reset channel (/recover), so
	    // changing it is re-authenticated like a password change.
	    if (reauth_password_and_2fa("未變更聯絡信箱") != 0)
		return;
	    if (confirm_current_email() != 0)
		return;
	    change_contact_email(0);
	    return;
	} else {
	    char email[EMAILSZ];

	    move(y+1, 0);
	    outs("請注意在此修改聯絡信箱將跳過黑白名單檢查。");

	    if (!getdata_str(y++, 0, "請修改聯絡信箱： ", email, sizeof(email),
			     DOECHO, x.email))
		return;

	    // Nothing changed.
	    if (!strcmp(email, x.email)) {
		vmsg("E-Mail 與原本相同。");
		fail++;
		break;
	    }
	    // Still one account's for good, as verified ones are.
	    if (person_svc_email_available(email, (uint32_t)unum) != 0) {
		vmsg("此信箱已被其他帳號使用過或已被禁止。");
		fail++;
		break;
	    }

	    char reason[30];
	    while (!getdata(y++, 0, "請輸入理由以示負責：",
			    reason, sizeof(reason), DOECHO));

	    if (vans(MSG_SURE_NY) != 'y') {
		fail++;
		break;
	    }

	    pre_confirmed = 1;

	    // Log change for security reasons.
	    AUTO_STR(title, "%s 的聯絡信箱變更通知 (by %s)",
		     orig_uid, cuser.userid);
	    AUTO_STR(buf, "站長 %s 修改 %s 的聯絡信箱 %s -> %s\n理由：%s\n",
		     cuser.userid, orig_uid, x.email, email, reason);
	    post_msg(BN_SECURITY, title, buf, OWNER_SECURITY);

	    // Notify user
	    AUTO_STR(user_buf, "您的聯絡信箱已變更為 %s\n", email);
	    mail_send_text(orig_uid,  "聯絡信箱變更通知",  user_buf,  cuser.userid);
            log_user_security(x.userid, "%s (ContactEmail) %s -> %s\n",
                              "[Admin]", x.email, email);
	    STRLCPY(x.email, email);
	}

	break;

    case '1':
        if (!vform_run(&user_profile_form, &x, &adminmode))
            return;

        if (adminmode) {
            clear();
            y = 1;
            move(y++, 0);
            outs(MSG_UID);
            outs(x.userid);
        }

	if (IS_ENABLED(CONFIG_ANGEL) && adminmode) {
	    const char* prompt;
	    userec_t the_angel;
	    if (x.myangel[0] == 0 || x.myangel[0] == '-' ||
		    (getuser(x.myangel, &the_angel) &&
		     the_angel.userlevel & PERM_ANGEL))
		prompt = "小 天 使：";
	    else
		prompt = "小天使（此帳號已無小天使資格）：";
	    while (1) {
	        userec_t xuser;
		getdata_str(y, 0, prompt, buf, IDLEN + 1, DOECHO,
			x.myangel);

		if (buf[0] == 0 || strcmp(buf, "-") == 0) {
		    strlcpy(x.myangel, buf, IDLEN + 1);
                    break;
                }

                if (strcmp(x.myangel, buf) == 0)
                    break;

                if (getuser(buf, &xuser) && (xuser.userlevel & PERM_ANGEL)) {
		    strlcpy(x.myangel, xuser.userid, IDLEN + 1);
                    x.timesetangel = now;
                    log_filef(BBSHOME "/log/changeangel.log",
                              "站長 %s 修改 %s 的小天使為 %s\n",
                              cuser.userid, x.userid, x.myangel);
		    break;
		}

		prompt = "小 天 使：";
	    }
            ++y;
	}

	if (adminmode) {
	    int tmp;
	    if (HasUserPerm(PERM_BBSADM)) {
		SNPRINTF(genbuf, "%d", x.money);
		if (getdata_str(y++, 0, BBSMNAME "幣：", buf, 10, DOECHO, genbuf))
		    if ((tmp = atol(buf)) != 0) {
			if (tmp != x.money) {
			    money_changed = 1;
			    changefrom = x.money;
			    x.money = tmp;
			}
		    }
	    }
	    SNPRINTF(genbuf, "%d", x.exmailbox);
	    if (getdata_str(y++, 0, "購買信箱：", buf, 6,
			    DOECHO, genbuf))
		if ((tmp = atoi(buf)) != 0)
		    x.exmailbox = (int)tmp;

	    {
		int old_exempt = dashf(TEMP_HOMEFILE(x.userid, FN_MAIL_QUOTA_EXEMPT)) ? 1 : 0;
		if (getdata_str(y++, 0, "免費寄信不計額度(y/n)：", buf, 3,
				LCECHO, old_exempt ? "y" : "n")) {
		    int want_exempt = (buf[0] == 'y') ? 1 : 0;
		    if (want_exempt != old_exempt) {
			mail_exempt_changed = 1;
			new_mail_exempt = want_exempt;
		    }
		}
	    }

	    getdata_buf(y++, 0, "認證紀錄：", x.justify,
			sizeof(x.justify), DOECHO);
	    getdata_buf(y++, 0, "最近光臨機器：",
			x.lasthost, sizeof(x.lasthost), DOECHO);

	    while (1) {
		struct tm t = {0};
		time4_t clk = x.lastlogin;
		localtime4_r(&clk, &t);
		if (getdata_str(y, 0, "最近上線時間：", buf, 20, DOECHO,
				TEMPFORMAT(32, "%04i/%02i/%02i %02i:%02i:%02i",
					t.tm_year + 1900, t.tm_mon+1, t.tm_mday,
					t.tm_hour, t.tm_min, t.tm_sec)) != 0) {
		    int y, m, d, hh, mm, ss;
		    if (ParseDateTime(buf, &y, &m, &d, &hh, &mm, &ss))
			continue;
		    t.tm_year = y-1900;
		    t.tm_mon  = m-1;
		    t.tm_mday = d;
		    t.tm_hour = hh;
		    t.tm_min  = mm;
		    t.tm_sec  = ss;
		    clk = mktime(&t);
		    if (!clk)
			continue;
		    x.lastlogin= clk;
		}
		y++;
		break;
	    }

	    do {
		int max_days = time4_days_elapsed(x.lastlogin, x.firstlogin);
		if (getdata_str(y++, 0, STR_LOGINDAYS "：", buf, 10, DOECHO,
				TEMPFORMAT(16, "%d", x.numlogindays)))
		    if ((tmp = atoi(buf)) >= 0)
			x.numlogindays = tmp;
		if ((int)x.numlogindays > max_days)
		{
		    x.numlogindays = max_days;
		    vmsgf("根據此使用者最後上線時間，最大值為 %d.", max_days);
		    move(--y, 0); clrtobot();
		    continue;
		}
		break;
	    } while (1);

	    SNPRINTF(genbuf, "%d", x.numposts);
	    if (getdata_str(y++, 0, "文章數目：", buf, 10, DOECHO, genbuf))
		if ((tmp = atoi(buf)) >= 0)
		    x.numposts = tmp;
	    move(y-1, 0); clrtobot();
	    prints("文章數目： %d (退: %d, 修改退文數請選項8)\n",
		    x.numposts, x.badpost);

	    SNPRINTF(genbuf, "%d", x.vl_count);
	    if (getdata_str(y++, 0, "違法記錄：", buf, 10, DOECHO, genbuf))
		if ((tmp = atoi(buf)) >= 0)
		    x.vl_count = tmp;

            set_chess("五子棋", y++, &x.five_win, &x.five_lose, &x.five_tie);
            set_chess("象棋", y++, &x.chc_win, &x.chc_lose, &x.chc_tie);
	    y -= 2; // rollback games set to get more space
	    move(y++, 0); clrtobot();
	    prints("棋類: 五子:%d/%d/%d 象:%d/%d/%d",
		    x.five_win, x.five_lose, x.five_tie,
		    x.chc_win, x.chc_lose, x.chc_tie);
	    if (getdata_str(y++, 0, "住在 1)台灣 2)其他：", buf, 2, DOECHO, x.uflag & UF_FOREIGN ? "2" : "1"))
		if ((tmp = atoi(buf)) > 0){
		    if (tmp == 2){
			x.uflag |= UF_FOREIGN;
		    }
		    else
			x.uflag &= ~UF_FOREIGN;
		}
	}

        if (!adminmode) {
            mvouts(b_lines-1, 0,
                   "其它資料若需修改請洽 " BN_ID_PROBLEM " 看板\n");
        }
	break;

    case '2':
	y = 19;
	if (!adminmode) {
	    if (IS_ENABLED(CONFIG_REQUIRE_CONTACT_EMAIL_TO_CHANGE_PASSWORD) &&
		!is_valid_email(cuser.email)) {
		move(y, 0);
		outs("設定聯絡信箱後才能修改密碼唷!");
		fail++;
		break;
	    }
            if (!getdata(y++, 0, "原密碼:", buf, PW_PLAIN_SIZE,
                         PASSECHO) ||
		!checkuser_passwd(&x, buf)) {
		outs("\n\n您輸入的密碼不正確\n");
		fail++;
		break;
	    }
	}
        if (!set_user_new_passwd(y, &x)) {
	    fail++;
	    break;
	}
	pw_changed = 1;

	// for admin mode, do verify after.
	if (adminmode)
	{
            FILE *fp;
	    char  witness[3][IDLEN+1];
	    int uid;
	    for (i = 0; i < 3; i++) {
		if (!getdata(y + i, 0, "請輸入協助證明之使用者：",
			     witness[i], sizeof(witness[i]), DOECHO)) {
		    outs("\n不輸入則無法更改\n");
		    fail++;
		    break;
		} else if (!(uid = searchuser(witness[i], NULL))) {
		    outs("\n查無此使用者\n");
		    fail++;
		    break;
		} else {
		    userec_t        atuser;
		    passwd_sync_query(uid, &atuser);
                    if (!(atuser.userlevel & PERM_ACCEPTED)) {
                        outs("\n使用者未通過認證，請重新輸入。\n");
                        i--;
                        continue;
                    } else if (atuser.numlogindays < 6*30) {
			outs("\n" STR_LOGINDAYS "未超過 180，請重新輸入\n");
			i--;
			continue;
		    }
		    // Adjust upper or lower case
                    STRLCPY(witness[i], atuser.userid);
		}
	    }
	    y += 3;

	    if (i < 3 || fail > 0 || vans(MSG_SURE_NY) != 'y')
	    {
		fail++;
		break;
	    }
	    pre_confirmed = 1;

	    AUTO_STR(title, "%s 的密碼重設通知 (by %s)", x.userid, cuser.userid);
            unlink("etc/updatepwd.log");
	    if(! (fp = fopen("etc/updatepwd.log", "w")))
	    {
		move(b_lines-1, 0); clrtobot();
		outs("系統錯誤: 無法建立通知檔，請至 " BN_BUGREPORT " 報告。");
		fail++; pre_confirmed = 0;
		break;
	    }

	    fprintf(fp, "%s 要求密碼重設:\n"
		    "見證人為 %s, %s, %s",
		    x.userid, witness[0], witness[1], witness[2] );
	    fclose(fp);

	    post_file(BN_SECURITY, title, "etc/updatepwd.log", OWNER_SECURITY);
	    mail_send_file(x.userid, title, "etc/updatepwd.log", cuser.userid);
	    for(i=0; i<3; i++)
	    {
		mail_send_file(witness[i], title, "etc/updatepwd.log", cuser.userid);
	    }
	}

	// Log to user log.
        log_user_security(x.userid, "%s (Passwd)\n",
                          adminmode ? "[Admin]" : fromhost);

        // Send notification email if user has email set.
	// Only do so if not Admin to avoid confusing user.
	if (is_valid_email(cuser.email) && !adminmode)
	    notify_password_change(cuser.userid, cuser.email);

	break;

    case '3':
	{
	    unsigned int tmp = setperms(x.userlevel, str_permid);
	    if (tmp == x.userlevel)
		fail++;
	    else {
		perm_changed = 1;
		changefrom = x.userlevel;
		x.userlevel = tmp;
	    }
	}
	break;

    case '4':
    case 'p':
	{
	    tokill = (ans == 'p') ? 2 : 1;
	    char *reason = kill_reason;
	    while (!getdata(b_lines-3, 0, "請輸入理由以示負責：", reason, 50, DOECHO));
	    if (tokill == 2) {
		char confirm[IDLEN + 1];
		getdata(b_lines-2, 0, "永久清除無法復原！請再輸入一次帳號 ID 確認：", confirm, sizeof(confirm), DOECHO);
		if (strcasecmp(confirm, x.userid) != 0) {
		    fail++;
		    break;
		}
	    } else if (vans(MSG_SURE_NY) != 'y') {
		fail++;
		break;
	    }
	    pre_confirmed = 1;
	    AUTO_STR(msg, "帳號 %s 由站長 %s 執行%s，理由:\n %s\n\n"
			  "真實姓名:%s\n住址:%s\n認證紀錄:%s\nEmail:%s\n",
			  x.userid, cuser.userid, tokill == 2 ? "永久清除" : "移除(可復原)", reason,
			  x.realname, x.address, x.justify, x.email);
	    post_msg(BN_SECURITY,
		     TEMPFORMAT(STRLEN, "%sID: %s (站長: %s)", tokill == 2 ? "清除" : "移除", x.userid, cuser.userid),
		     msg,
		     OWNER_SECURITY);
	}
	break;

    case '5':
        mvouts(b_lines - 8, 0, "\n"
           "已知很多使用者搞不清狀況改完 ID 大小寫會哭哭無法修改以前文章，\n"
           "且有不少管理/維護的問題，"
           ANSI_COLOR(1;31)
           "所以請停止讓使用者自行申請改大小寫的服務。\n" ANSI_RESET
           "除非是站務需求(如解決近似ID) 不然請勿使用此功能改大小寫\n");
        clrtobot();

	if (getdata_str(b_lines - 3, 0, "新的使用者代號：", genbuf, IDLEN + 1,
			DOECHO, x.userid)) {
	    if (!is_validuserid(genbuf)) {
		outs("錯誤! 輸入的 ID 不合規定\n");
		fail++;
	    } else if (searchuser(genbuf, NULL)) {
		outs("錯誤! 已經有同樣 ID 的使用者\n");
		fail++;
	    } else if (person_svc_name_available(genbuf, (uint32_t)unum) == 2 &&
		       vans("此代號過於近似它人帳號，確定使用者沒有要幹壞事嗎? [y/N] ") != 'y') {
		fail++;
	    } else {
		rename_flags = BOF_BBS_RENAME_LOOKALIKE;
		// Kept for good unless a sysop gives it up (old posts show it).
		if (strcasecmp(genbuf, x.userid) != 0 &&
		    vans("是否釋出舊 ID 給他人使用? (舊文章仍顯示舊 ID) [y/N] ") == 'y')
		    rename_flags |= BOF_BBS_RENAME_RELEASE;
		STRLCPY(x.userid, genbuf);
	    }
	}
	break;


    case '7':
	violate_law(&x, unum);
	return;

    case '8':
        if (IS_ENABLED(CONFIG_ASSESS))
            reassign_badpost(x.userid);
        else
            vmsg("本站目前不支援退文設定。");
        return;

    case 'v':
	verify_info(&x, adminmode);
	return;

    default:
	return;
    }

    if (fail) {
	pressanykey();
	return;
    }

    if (!pre_confirmed)
    {
	if (vans(MSG_SURE_NY) != 'y')
	    return;
    }

    if (adminmode && !user_can_now(tokill ? BOF_CAN_PURGE_PERSON :
				   BOF_CAN_ADMINISTER_PERSON, 0, NULL))
	return;

    // now confirmed. do everything directly.

    const bof_person_ref_t xref = {
	.bbs_local_user = bof_bbs_local_person(unum, x_orig.firstlogin) };
    bof_error_t berr;
    // person.svc renames the account.
    if (strcmp(orig_uid, x.userid) &&
	(berr = bof_bbs_rename_account(NULL, &xref, x.userid, rename_flags)) != BOF_OK) {
	vmsgf("無法變更 ID: %s", bof_error_name(berr));
	return;
    }

    // perm_changed is by sysop only.
    if (perm_changed) {
	// Kept also in the registration history.
	clrtobot();
	clear();
	while (!getdata(5, 0, "請輸入理由以示負責：",
			perm_reason, sizeof(perm_reason), DOECHO));
	sendalert(x.userid,  ALERT_PWD_PERM); // force to reload perm
	post_change_perm(changefrom, x.userlevel, cuser.userid, x.userid,
			 perm_reason);
        // TODO notify Angelbeats
	if (IS_ENABLED(CONFIG_ANGEL) && (x.userlevel & ~changefrom & PERM_ANGEL)) {
            angel_register_new(x.userid);
            mail_send_file(x.userid, "翅膀長出來了！", "etc/angel_notify",
                    "[天使公會]");
        }
    }

    if (strcmp(orig_uid, x.userid)) {
	char            src[STRLEN], dst[STRLEN];
	kick_all(orig_uid);
	sethomepath(src, orig_uid);
	sethomepath(dst, x.userid);
	Rename(src, dst);
	{
	    bof_actor_t me = mbbsd_user_actor();
	    bof_bbs_rename_person_t req = { .name = orig_uid,
					    .new_name = x.userid };
	    bof_error_t err = bof_bbs_rename_person(&me, &req);
	    if (err != BOF_OK)
		vmsgf("rename: %s (see usies)", bof_error_name(err));
	}
	// log change for security reasons.
	AUTO_STR(title, "變更ID: %s -> %s (站長: %s)",
		 orig_uid, x.userid, cuser.userid);
	post_msg(BN_SECURITY, title, title, OWNER_SECURITY);
    }

    if (tokill) {
        int ret;
	kick_all(x.userid);
	delete_allpost(x.userid);
	if (tokill == 2)
	    ret = kill_user(unum, x.userid, kill_reason);
	else
	    ret = remove_user(unum, x.userid, kill_reason);
	if (ret)
            vmsgf("刪除失敗，錯誤碼: %d", ret);
	return;
    } else
	log_usies("SetUser", x.userid);

    if (mail_exempt_changed) {
	AUTO_HOMEFILE(exempt_fpath, x.userid, FN_MAIL_QUOTA_EXEMPT);
	if (new_mail_exempt) {
	    int fd = OpenCreate(exempt_fpath, O_WRONLY);
	    if (fd >= 0)
		close(fd);
	} else {
	    unlink(exempt_fpath);
	}
	log_user_security(x.userid, "%s (MailQuotaExempt) -> %s\n",
			  "[Admin]", new_mail_exempt ? "ON" : "OFF");
	post_msg(BN_SECURITY,
		 TEMPFORMAT(TTLEN, "%s 的免費寄信豁免變更通知 (by %s)", x.userid, cuser.userid),
		 TEMPFORMAT(STRLEN, "站長 %s 修改 %s 的免費寄信不計額度 -> %s\n", cuser.userid, x.userid,
			    new_mail_exempt ? "開啟 (ON)" : "關閉 (OFF)"),
		 OWNER_SECURITY);
    }

    if (money_changed) {
	char reason[50];
	clrtobot();
	clear();
	while (!getdata(5, 0, "請輸入理由以示負責：",
		    reason, sizeof(reason), DOECHO));

	post_msg(BN_SECURITY,
		 TEMPFORMAT(TTLEN + 1, "[安全報告] 站長%s修改%s金錢", cuser.userid, x.userid),
		 TEMPFORMAT(512, "   站長" ANSI_COLOR(1;32) "%s" ANSI_RESET "把" ANSI_COLOR(1;32) "%s" ANSI_RESET "的錢"
			    "從" ANSI_COLOR(1;35) "%d" ANSI_RESET "改成" ANSI_COLOR(1;35) "%d" ANSI_RESET "\n"
			    "   " ANSI_COLOR(1;37) "站長%s修改錢理由是：%s" ANSI_RESET,
			    cuser.userid, x.userid, changefrom, x.money,
			    cuser.userid, reason),
		 OWNER_SECURITY);
	setumoney(unum, x.money);
    }

    // The permissions and the counters admins may set here, through bof.
    if (adminmode &&
	x.userlevel != x_orig.userlevel) {
	char perm_why[STRLEN];
	snprintf(perm_why, sizeof(perm_why), "%s%s%s", cuser.userid,
		 *perm_reason ? ": " : "", perm_reason);
	bof_bbs_set_perms_t req = { .person = xref,
	    .set = x.userlevel & ~x_orig.userlevel,
	    .clear = x_orig.userlevel & ~x.userlevel, .reason = perm_why };
	if ((berr = bbs_set_perms(NULL, &req, NULL)) != BOF_OK) {
	    vmsgf("無法修改權限: %s", bof_error_name(berr));
	    return;
	}
    }
    if (adminmode) {
	bof_bbs_adjust_t a = { 0 };
	if (x.numlogindays != x_orig.numlogindays)
	    a.set |= BOF_BBS_SET_NUMLOGINDAYS, a.numlogindays_v = x.numlogindays;
	if (x.numposts != x_orig.numposts)
	    a.set |= BOF_BBS_SET_NUMPOSTS, a.numposts_v = x.numposts;
	if (x.vl_count != x_orig.vl_count)
	    a.set |= BOF_BBS_SET_VL_COUNT, a.vl_count_v = x.vl_count;
	if (x.lastlogin != x_orig.lastlogin)
	    a.set |= BOF_BBS_SET_LASTLOGIN, a.lastlogin = time4_to_time(x.lastlogin);
	if (strcmp(x.lasthost, x_orig.lasthost) != 0)
	    a.set |= BOF_BBS_SET_LASTHOST, a.lasthost = x.lasthost;
	a.person = xref;
	if (a.set && (berr = bbs_adjust(NULL, &a, NULL)) != BOF_OK) {
	    vmsgf("無法修改: %s", bof_error_name(berr));
	    return;
	}
    }

    {
	bof_bbs_set_registration_t r = { .person = xref,
	    .reason = adminmode ? cuser.userid : NULL,
	    .email = x.email, .justify = x.justify,
	    .realname = x.realname, .address = x.address, .career = x.career };
#define REG(bit, f) if (strcmp(x.f, x_orig.f) != 0) r.set |= bit
	REG(BOF_BBS_REG_EMAIL, email);
	REG(BOF_BBS_REG_JUSTIFY, justify);
	REG(BOF_BBS_REG_REALNAME, realname);
	REG(BOF_BBS_REG_ADDRESS, address);
	REG(BOF_BBS_REG_CAREER, career);
#undef REG
	// Set by an admin (case 'm'): as good as verified.
	if (adminmode && (r.set & BOF_BBS_REG_EMAIL))
	    r.set |= BOF_BBS_REG_EMAIL_VERIFIED;
	if (r.set && (berr = bbs_set_registration(NULL, &r, NULL)) != BOF_OK) {
	    vmsgf("無法修改: %s", bof_error_name(berr));
	    return;
	}
    }

    {
	bof_bbs_save_settings_t s = { .person = xref,
	    .display_name = x.nickname, .myangel = x.myangel,
	    .uflag_set = x.uflag & ~x_orig.uflag,
	    .uflag_clear = x_orig.uflag & ~x.uflag, .loginview = x.loginview,
	    .signature = x.signature, .comment_theme = x.comment_theme,
	    .pager = x.chatmsg, .invisible = x.invisible, .show_nsfw = x.over_18,
	    .timesetangel = time4_to_time(x.timesetangel),
	    .chess_elo_rating = x.chess_elo_rating,
	    .exmailbox = (int)x.exmailbox - (int)x_orig.exmailbox,
	    .five = { x.five_win - x_orig.five_win, x.five_lose - x_orig.five_lose,
		      x.five_tie - x_orig.five_tie },
	    .chc = { x.chc_win - x_orig.chc_win, x.chc_lose - x_orig.chc_lose,
		     x.chc_tie - x_orig.chc_tie } };
#define ST(bit, cond) if (cond) s.set |= bit
	ST(BOF_BBS_ST_DISPLAY_NAME, strcmp(x.nickname, x_orig.nickname) != 0);
	ST(BOF_BBS_ST_MYANGEL, strcmp(x.myangel, x_orig.myangel) != 0);
	ST(BOF_BBS_ST_LOGINVIEW, x.loginview != x_orig.loginview);
	ST(BOF_BBS_ST_SIGNATURE, x.signature != x_orig.signature);
	ST(BOF_BBS_ST_COMMENT_THEME, x.comment_theme != x_orig.comment_theme);
	ST(BOF_BBS_ST_PAGER, x.chatmsg != x_orig.chatmsg);
	ST(BOF_BBS_ST_INVISIBLE, x.invisible != x_orig.invisible);
	ST(BOF_BBS_ST_TIMESETANGEL, x.timesetangel != x_orig.timesetangel);
	ST(BOF_BBS_ST_ELO, x.chess_elo_rating != x_orig.chess_elo_rating);
	ST(BOF_BBS_ST_SHOW_NSFW, x.over_18 != x_orig.over_18);
#undef ST
	int changed = s.set || s.uflag_set || s.uflag_clear || s.exmailbox;
	for (int i = 0; i < 3; i++)
	    changed |= s.five[i] || s.chc[i];
	if (changed && (berr = bbs_save_settings(NULL, &s)) != BOF_OK) {
	    vmsgf("無法修改: %s", bof_error_name(berr));
	    return;
	}
    }

    // person.svc writes the password (and ends the logins of the web).
    if (pw_changed) {
	bof_bbs_set_password_t pw = { .person = xref, .bbs_fhash = x.pw_fhash,
				      .bbs_bhash = x.pw_bhash };
	if ((berr = bof_bbs_set_password(NULL, &pw)) != BOF_OK) {
	    vmsgf("無法修改密碼: %s", bof_error_name(berr));
	    return;
	}
    }

    if (adminmode)
	kick_all(x.userid);
}

int
u_info(void)
{
    move(1, 0);
    reload_money();
    user_display(cuser_ref, 0);
    uinfo_query (cuser.userid, 0, usernum);
    pwcuReload();
    STRLCPY(currutmp->nickname, cuser.nickname);
    return 0;
}

void
showplans_userec(userec_t *user)
{
    if(user->userlevel & PERM_VIOLATELAW)
    {
        int can_save = ((user->userlevel & PERM_ACCEPTED) &&
                        (user->userlevel & PERM_BASIC)) ? 1 : 0;

        prints(" " ANSI_COLOR(1;31) "此人違規 %s" ANSI_RESET,
               can_save ? "尚未繳交罰單" : "");

        if (user->vl_count)
            prints(" (已累計 %d 次)", user->vl_count);
	return;
    }

    if (!show_file(TEMP_HOMEFILE(user->userid, fn_plans), 7, MAX_QUERYLINES, SHOWFILE_ALLOW_COLOR))
        prints("《個人名片》%s 目前沒有名片\n", user->userid);
}

void
showplans(const char *uid)
{
    userec_t user;
    if(getuser(uid, &user))
       showplans_userec(&user);
}
/*
 * return value: how many items displayed */
int
showsignature(char *fname, int *j, SigInfo *si)
{
    FILE           *fp;
    char            buf[ANSILINELEN];
    int             i, lines = t_lines;
    char            ch;

    clear();
    move(2, 0);
    lines -= 3;

    setuserfile(fname, "sig.0");
    *j = strlen(fname) - 1;
    si->total = 0;
    si->max = 0;

    for (ch = '1'; ch <= '9'; ch++) {
	fname[*j] = ch;
	if ((fp = fopen(fname, "r"))) {
	    si->total ++;
	    si->max = ch - '1';
	    if(lines > 0 && si->max >= si->show_start)
	    {
		int y = vgety() + 1;
		prints(ANSI_COLOR(36) "【 簽名檔.%c 】" ANSI_RESET "\n", ch);
		lines--;
		if(lines > MAX_SIGLINES/2)
		    si->show_max = si->max;
		for (i = 0; lines > 0 && i < MAX_SIGLINES &&
			fgets(buf, sizeof(buf), fp) != NULL; i++)
		{
		    chomp(buf);
		    mvouts(y++, 0, buf);
		    lines--;
		}
		move(y, 0);
	    }
	    fclose(fp);
	}
    }
    if(lines > 0)
	si->show_max = si->max;
    return si->max;
}

int
u_editsig(void)
{
    int             aborted;
    char            ans[4];
    int             j, browsing = 0;
    char            genbuf[PATHLEN];
    SigInfo	    si;

    memset(&si, 0, sizeof(si));

browse_sigs:

    showsignature(genbuf, &j, &si);
    getdata(0, 0, (browsing || (si.max > si.show_max)) ?
	    "簽名檔 (E)編輯 (D)刪除 (N)翻頁 (Q)取消？[Q] ":
	    "簽名檔 (E)編輯 (D)刪除 (Q)取消？[Q] ",
	    ans, sizeof(ans), LCECHO);

    if(ans[0] == 'n')
    {
	si.show_start = si.show_max + 1;
	if(si.show_start > si.max)
	    si.show_start = 0;
	browsing = 1;
	goto browse_sigs;
    }

    aborted = 0;
    if (ans[0] == 'd')
	aborted = 1;
    else if (ans[0] == 'e')
	aborted = 2;

    if (aborted) {
	if (!getdata(1, 0, "請選擇簽名檔(1-9)？[1] ", ans, sizeof(ans), DOECHO))
	    ans[0] = '1';
	if (ans[0] >= '1' && ans[0] <= '9') {
	    genbuf[j] = ans[0];
	    if (aborted == 1) {
		unlink(genbuf);
		outs(MSG_DEL_OK);
	    } else {
		setutmpmode(EDITSIG);
		aborted = veditfile(genbuf);
		if (aborted != EDIT_ABORTED)
		    outs("簽名檔更新完畢");
	    }
	}
	pressanykey();
    }
    return 0;
}

int
u_editplan(void)
{
    char            genbuf[200];

    getdata(b_lines - 1, 0, "名片 (D)刪除 (E)編輯 [Q]取消？[Q] ",
	    genbuf, 3, LCECHO);

    AUTO_USERFILE(plan_path, fn_plans);
    if (genbuf[0] == 'e') {
	int             aborted;

	setutmpmode(EDITPLAN);
	aborted = veditfile(plan_path);
	if (aborted != EDIT_ABORTED)
	    outs("名片更新完畢");
	pressanykey();
	return 0;
    } else if (genbuf[0] == 'd') {
	unlink(plan_path);
	outmsg("名片刪除完畢");
    }
    return 0;
}

/* 列出所有註冊使用者 */
struct ListAllUsetCtx {
    int usercounter;
    int totalusers;
    unsigned short u_list_special;
    int y;
};

static int
u_list_CB(void *data, int num GCC_UNUSED, userec_t * uentp)
{
    char            permstr[8], *ptr;
    register int    level;
    struct ListAllUsetCtx *ctx = (struct ListAllUsetCtx*) data;

    if (uentp == NULL) {
	move(2, 0);
	clrtoeol();
	prints(ANSI_REVERSE "  使用者代號   %-25s   上站  文章  %s  "
	       "最近光臨日期     " ANSI_RESET "\n",
	       "綽號暱稱",
	       HasUserPerm(PERM_SEEULEVELS) ? "等級" : "");
	ctx->y = 3;
	return 0;
    }
    if (bad_user_id(uentp->userid))
	return 0;

    if ((uentp->userlevel & ~(ctx->u_list_special)) == 0)
	return 0;

    if (ctx->y == b_lines) {
	int ch;
	prints(ANSI_COLOR(34;46) "  已顯示 %d/%d 人(%d%%)  " ANSI_COLOR(31;47) "  "
	       "(Space)" ANSI_COLOR(30) " 看下一頁  " ANSI_COLOR(31) "(Q)" ANSI_COLOR(30) " 離開  " ANSI_RESET,
	       ctx->usercounter, ctx->totalusers, ctx->usercounter * 100 / ctx->totalusers);
	ch = vkey();
	if (ch == 'q' || ch == 'Q')
	    return -1;
	ctx->y = 3;
    }
    if (ctx->y == 3) {
	move(3, 0);
	clrtobot();
    }
    level = uentp->userlevel;
    strlcpy(permstr, "----", 8);
    if (level & PERM_SYSOP)
	permstr[0] = 'S';
    else if (level & PERM_ACCOUNTS)
	permstr[0] = 'A';
    else if (level & PERM_SYSOPHIDE)
	permstr[0] = 'p';

    if (level & (PERM_BOARDS))
	permstr[1] = 'B';
    else if (level & (PERM_BM))
	permstr[1] = 'b';

    if (level & (PERM_XEMPT))
	permstr[2] = 'X';
    else if (level & (PERM_ACCEPTED))
	permstr[2] = 'R';

    if (level & (PERM_CLOAK | PERM_SEECLOAK))
	permstr[3] = 'C';

    ptr = (char *)Cdate4(&uentp->lastlogin);
    ptr[18] = '\0';
    prints("%-14s %-27.27s%5d %5d  %s  %s\n",
	   uentp->userid,
	   uentp->nickname,
	   uentp->numlogindays, uentp->numposts,
	   HasUserPerm(PERM_SEEULEVELS) ? permstr : "", ptr);
    ctx->usercounter++;
    ctx->y++;
    return 0;
}

int
u_list(void)
{
    char            genbuf[3];
    struct ListAllUsetCtx data, *ctx = &data;

    setutmpmode(LAUSERS);
    ctx->u_list_special = ctx->usercounter = 0;
    ctx->totalusers = person_shm_count();
    if (HasUserPerm(PERM_SEEULEVELS)) {
	getdata(b_lines - 1, 0, "觀看 [1]特殊等級 (2)全部？",
		genbuf, 3, DOECHO);
	if (genbuf[0] != '2')
	    ctx->u_list_special = PERM_BASIC | PERM_CHAT | PERM_PAGE | PERM_POST | PERM_ACCEPTED | PERM_BM;
    }
    u_list_CB(ctx, 0, NULL);
    passwd_apply(ctx, u_list_CB);
    move(b_lines, 0);
    clrtoeol();
    prints(ANSI_COLOR(34;46) "  已顯示 %d/%d 的使用者(系統容量無上限)  "
	   ANSI_COLOR(31;47) "  (請按任意鍵繼續)  " ANSI_RESET, ctx->usercounter, ctx->totalusers);
    vkey();
    return 0;
}

int u_setup_2fa(void)
{
    clear();
    move(0, 0);
    outs(ANSI_COLOR(1;33) "==== 設定兩步驟驗證 (2-Step Verification / TOTP) ====" ANSI_RESET "\n\n");

    // TODO(hungte) Check if otpauth can be loaded successfully.

    if (cuser.u_2fa) {
        const char *mode = "每次登入皆驗證";
        if (cuser.u_2fa == U_2FA_NEWIP)
            mode = "同 IP 免驗證";
        prints("目前 2FA 狀態：" ANSI_COLOR(1;32) "已啟用 (%s)" ANSI_RESET "\n\n", mode);

        char ans[4];
        int y = 5;
        getdata(y, 0, "您確定要停用兩步驟驗證 (2FA) 嗎？(y/N): ", ans, sizeof(ans), DOECHO);
        if (ans[0] == 'y' || ans[0] == 'Y') {
            char pw[PW_PLAIN_SIZE], code_in[TFA_INPUT_LEN + 1];
            y += 2;
            getdata(y, 0, "請輸入您的登入密碼: ", pw, sizeof(pw), NOECHO);
            if (!checkuser_passwd(cuser_ref, pw)) {
                outs("\n" ANSI_COLOR(1;31) "密碼錯誤！無法停用 2FA。" ANSI_RESET "\n");
                pressanykey();
                return 0;
            }
            y += 2;
            getdata(y, 0, "請輸入當前 6 位數 2FA 驗證碼: ", code_in, sizeof(code_in), DOECHO);
            bof_person_ref_t me = {
                .bbs_local_user = bof_bbs_local_person(usernum, cuser.firstlogin) };
            if (bof_bbs_verify_2fa(NULL, &me, code_in) != BOF_OK) {
                outs("\n" ANSI_COLOR(1;31) "驗證碼錯誤！無法停用 2FA。" ANSI_RESET "\n");
                pressanykey();
                return 0;
            }
            pwcuSet2FA(0);      // drops the secret too
            outs("\n" ANSI_COLOR(1;32) "已成功停用兩步驟驗證 (2FA)！" ANSI_RESET "\n");
            log_user_security(cuser.userid, "%s 2FA Disabled.\n", fromhost);
            pressanykey();
            return 0;
        }
        return 0;
    }

    outs("目前 2FA 狀態：" ANSI_COLOR(1;31) "未啟用" ANSI_RESET "\n\n");
    char ans[4];
    getdata(5, 0, "您是否要開始設定兩步驟驗證 (2FA)？(Y/n): ", ans, sizeof(ans), DOECHO);
    if (ans[0] == 'n' || ans[0] == 'N') {
        return 0;
    }

    // Ask for the mode before the code, so that nothing is asked between
    // turning 2FA on and the end: a dropped connection must not leave the
    // secret saved with 2FA off, or 2FA on in a mode the user did not pick.
    // It comes before the secret is shown, so that a code typed too early
    // cannot land here, and nothing below covers the instructions.
    char mode_ans[4];
    do {
        getdata(6, 0, "請選擇模式 (1)每次登入皆驗證 (2)同IP免驗證 (Q)取消 [2]: ",
                mode_ans, sizeof(mode_ans), LCECHO);
        if (strcmp(mode_ans, "q") == 0)
            return 0;
    } while (mode_ans[0] && strcmp(mode_ans, "1") && strcmp(mode_ans, "2"));
    uint8_t init_mode = (mode_ans[0] == '1') ? U_2FA_ALWAYS : U_2FA_NEWIP;

    // GenerateTotpSecret: kept but not on until a code checks (UpdateTotp).
    bof_actor_t me = { .name = cuser.userid, .from = fromhost,
        .bbs_local_user = bof_bbs_local_person(usernum, cuser.firstlogin) };
    bof_totp_secret_t tfa;
    bof_error_t err = bof_generate_totp_secret(&me, &tfa);
    if (err != BOF_OK) {
        vmsgf("系統錯誤，無法設定 2FA: %s", bof_error_name(err));
        return 0;
    }
    char lc_secret[sizeof(tfa.bbs_secret)];
    memcpy(lc_secret, tfa.bbs_secret, sizeof(lc_secret));
    str_lower(lc_secret, tfa.bbs_secret);

    vs_hdr("設定兩步驟驗證 (2FA)");
    outs("本系統使用標準 otpauth:// 驗證方法，您可使用任何相容的驗證器來登入。\n\n");
#ifdef TFA_URL
    outs("請開啟下列網址，並在驗證器選擇掃描QR圖碼:\n");
    prints(ANSI_COLOR(1;33) TFA_URL "#secret=%s&account=%s" ANSI_RESET "\n",
           tfa.bbs_secret, cuser.userid);
#else
    outs("金鑰的超鏈結形式提供如下 (部份系統可直接點選或複製貼上):\n");
    prints(ANSI_COLOR(1;33)"otpauth://totp/%s?secret=%s&issuer=%s" ANSI_RESET "\n",
           cuser.userid, tfa.bbs_secret, BBSMNAME);
#endif
    prints("\n如果需要手動輸入，以 Google Authenticator 為例，請按App右下角的 +，選擇\n"
           "「輸入設定金鑰」，帳戶名稱「%s@" BBSMNAME "」(可自行修改)，\n"
           "在「您的金鑰」(Secret Key)輸入: " ANSI_COLOR(1;36) "%s" ANSI_RESET
           " (小寫: " ANSI_COLOR(36) "%s" ANSI_RESET ")\n"
           "金鑰類形是「根據時間」，然後按下新增。\n\n",
           cuser.userid, tfa.bbs_secret, lc_secret);
    explicit_bzero(lc_secret, sizeof(lc_secret));

    outs(ANSI_COLOR(1;35) "[緊急備用救援碼]: (8位數，各可使用一次)" ANSI_RESET "\n");

    const int lines = 5;
    for (int i = 0; i < lines; i++) {
        for (int idx = i; idx < BOF_BBS_BACKUP_CODES; idx += lines) {
            prints("  救援碼 %02d: " ANSI_COLOR(1;33) "%s" ANSI_RESET,
                   idx + 1, tfa.bbs_backup_codes[idx]);
            if (idx + lines < BOF_BBS_BACKUP_CODES)
                prints("%10s", "");
        }
        outs("\n");
    }
    outs("\n" ANSI_COLOR(1;31) "請妥善保存以上救援碼！若手機遺失可用於登入。" ANSI_RESET "\n\n");

    // Yes some users don't figure out this is authenticator based.
    outs("注意這不是簡訊驗證!!!\n");
    outs(ANSI_COLOR(1;33) "之後上站是要用驗證器，不會有簡訊通知也不會有email!!!" ANSI_RESET "\n");

    char input_code[7];
    for (int err = 0; err < 5; err++) {
        getdata(b_lines - 1, 0, "請輸入驗證器產生的六位數字驗證碼以啟用: ",
                input_code, sizeof(input_code), DOECHO);

        if (!*input_code)
            break;

        bof_update_totp_t up = { .totp_token = input_code, .enabled = 1,
                                 .bbs_mode = init_mode };
        if ((err = bof_update_totp(&me, &up)) != BOF_ERR_INCORRECT_TOTP_TOKEN) {
            if (err != BOF_OK) {
                mvouts(b_lines - 2, 0, ANSI_COLOR(1;31) "[失敗] 系統錯誤，無法儲存設定。" ANSI_RESET "\n");
                break;
            }
            pwcuReload2FA();
            // say the mode: it was asked on an earlier screen. Clear the
            // line above too, which may hold a wrong-code message.
            move(b_lines - 2, 0); clrtoeol();
            move(b_lines - 1, 0); clrtoeol();
            prints(ANSI_COLOR(1;32) "[成功] 兩步驟驗證 (2FA) 已正式啟用！(%s)" ANSI_RESET "\n",
                   init_mode == U_2FA_ALWAYS ? "每次登入皆驗證" : "同 IP 免驗證");
            log_user_security(cuser.userid, "%s 2FA Enabled (%s mode).\n", fromhost,
                              init_mode == U_2FA_ALWAYS ? "ALWAYS" : "NEWIP");
            break;
        } else {
            mvouts(b_lines - 2, 0, ANSI_COLOR(1;31) "[失敗] 驗證碼錯誤，請重新輸入。" ANSI_RESET "\n");
        }
    }
    explicit_bzero(&tfa, sizeof(tfa));
    if (cuser.u_2fa)
        pressanykey();
    else
        vmsg("兩步驟驗證未啟用。");
    return 0;
}

int u_admin_disable_2fa(void) {
    if (!user_can_now(BOF_CAN_ADMINISTER_PERSON, 0, NULL)) {
        vmsg("權限不足！此功能僅限站長或帳號站長使用。");
        return -1;
    }

    char target_id[IDLEN + 1];
    if (!getdata(b_lines - 1, 0, "請輸入欲強制關閉 2FA 的使用者 ID: ", target_id, sizeof(target_id), DOECHO))
        return -1;

    userec_t target_user;
    int uid = getuser(target_id, &target_user);
    if (uid <= 0) {
        vmsgf("找不到使用者 %s！", target_id);
        return -1;
    }

    if (!target_user.u_2fa) {
        vmsgf("使用者 %s 並未開啟兩步驟驗證 (2FA)。", target_id);
        return -1;
    }
    char reason[STRLEN];
    while (!getdata(b_lines-3, 0, "請輸入理由以示負責：", reason, 50, DOECHO));

    if (vans(TEMPFORMAT(STRLEN, "確定要強制關閉使用者 %s 的兩步驟驗證 (2FA) 嗎？(y/N): ", target_id)) != 'y')
        return -1;

    bof_person_ref_t tref = {
        .bbs_local_user = bof_bbs_local_person(uid, target_user.firstlogin) };
    bof_error_t berr = bof_bbs_set_2fa(NULL, &tref, 0);
    if (berr != BOF_OK) {
        vmsgf("無法關閉 2FA: %s", bof_error_name(berr));
        return -1;
    }

    log_usies("Remove2FA", target_id);
    log_user_security(target_id, "2FA Disabled by Admin.\n");

    post_msg(BN_SECURITY,
             TEMPFORMAT(STRLEN, "解除2FA: %s (站長: %s)", target_id, cuser.userid),
             TEMPFORMAT(512, "帳號 %s 的 2FA 由站長 %s 解除，理由:\n %s\n\n",
                        target_id, cuser.userid, reason),
             OWNER_SECURITY);

    vmsgf("已成功強制關閉使用者 %s 的兩步驟驗證 (2FA)！", target_id);
    return 0;
}


// vim:sw=4
