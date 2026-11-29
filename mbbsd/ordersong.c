#include "bbs.h"
#include "gem.h"

#define lockreturn(unmode, state)  if(lockutmpmode(unmode, state)) return
#define lockreturn0(unmode, state) if(lockutmpmode(unmode, state)) return 0
#define lockbreak(unmode, state)   if(lockutmpmode(unmode, state)) break
// The gem area of BN_NOTE has the songbook (templates, ORDERSONG_BOOK) and
// the ordered songs (ORDERSONG_DIR) shown on the moving board.
#ifndef ORDERSONG_BOOK
#define ORDERSONG_BOOK "SONGBOOK"
#endif
#ifndef ORDERSONG_DIR
#define ORDERSONG_DIR  "SONGO"
#endif
#define NOTE_GEM_ROOT  "board:" BN_NOTE

// A directory of the gem area of BN_NOTE as a path of man/ (what a_menu()
// takes, and gem_path_parse() maps with CONFIG_GEM), in a static buffer.
static const char *
note_path(const char *dir)
{
    static char path[PATHLEN];
    char apath[PATHLEN];
    setapath(apath, BN_NOTE);
    snprintf(path, sizeof(path), "%s/%s", apath, dir);
    return path;
}

static int
order_song_append(const char *fpath, const fileheader_t *fh)
{
#if IS_ENABLED(CONFIG_GEM)
    return gem_add_file(NOTE_GEM_ROOT, ORDERSONG_DIR, -1, fh, fpath, NULL) < 0 ? -1 : 0;
#else
    char dir[PATHLEN];
    (void)fpath;
    snprintf(dir, sizeof(dir), "%s/" FN_DIR, note_path(ORDERSONG_DIR));
    return append_fileheader(dir, fh);
#endif
}

static int
order_song_count(void)
{
#if IS_ENABLED(CONFIG_GEM)
    int count = 0;
    if (gem_list(NOTE_GEM_ROOT, ORDERSONG_DIR, 0, 0, NULL, &count, NULL) < 0)
        return 0;
    return count;
#else
    char dir[PATHLEN];
    snprintf(dir, sizeof(dir), "%s/" FN_DIR, note_path(ORDERSONG_DIR));
    return get_num_records(dir, sizeof(fileheader_t));
#endif
}

// Removes the n oldest songs.
static void
order_song_trim(int n)
{
#if IS_ENABLED(CONFIG_GEM)
    gem_entry_t *ents;
    int got;
    if (n <= 0 || !(ents = calloc(n, sizeof(gem_entry_t))))
        return;
    got = gem_list(NOTE_GEM_ROOT, ORDERSONG_DIR, 0, n, ents, NULL, NULL);
    for (int i = 0; i < got; i++)
        gem_remove(NOTE_GEM_ROOT, ORDERSONG_DIR, -1, ents[i].header.filename);
    free(ents);
#else
    char dir[PATHLEN];
    snprintf(dir, sizeof(dir), "%s/" FN_DIR, note_path(ORDERSONG_DIR));
    delete_range(dir, 1, n);
#endif
}

// Whether fpath, picked in the songbook, may be read as a template: a copy
// in tmp/ with CONFIG_GEM, else a file really in the songbook (no links).
static bool
order_song_template_ok(const char *fpath)
{
    if (IS_ENABLED(CONFIG_GEM))
        return true;
    char book[PATH_MAX], real[PATH_MAX];
    if (!realpath(note_path(ORDERSONG_BOOK), book) || !realpath(fpath, real))
        return false;
    size_t n = strlen(book);
    return strncmp(real, book, n) == 0 && real[n] == '/';
}

#ifndef ORDERSONG_MIN_NUMPOST
#define ORDERSONG_MIN_NUMPOST   (3)
#endif
#ifndef ORDERSONG_MAX_BADPOST
#define ORDERSONG_MAX_BADPOST   (1)
#endif
#ifndef ORDERSONG_MIN_NUMLOGINDAYS
#define ORDERSONG_MIN_NUMLOGINDAYS   (30)
#endif

#define MAX_SONGS (MAX_ADBANNER-100) // (400) XXX MAX_SONGS should be fewer than MAX_ADBANNER.

static void sortsong(void);

typedef struct {
    char sender[IDLEN + 1];
    char receiver[IDLEN + 1];
    char say[51];
    char address[IDLEN + 1];
    bool has_override;
} order_song_form_data_t;

static bool
song_is_not_override(const vform_field_t *f GCC_UNUSED, const void *data, void *priv GCC_UNUSED)
{
    const order_song_form_data_t *d = (const order_song_form_data_t *)data;
    return !d->has_override;
}

static const char *
validate_song_say(const vform_field_t *f GCC_UNUSED, const void *val, void *priv GCC_UNUSED)
{
    const char *s = (const char *)val;
    while (*s == ' ' || *s == '\t') s++;
    if (!*s)
        return "請輸入想說的內容";
    return NULL;
}

static const char *
validate_song_address(const vform_field_t *f GCC_UNUSED, const void *val, void *priv GCC_UNUSED)
{
    const char *addr = (const char *)val;
    if (!*addr)
        return NULL;
    char resolved[IDLEN + 1];
    if (!searchuser((char *)addr, resolved))
        return "找不到此使用者，請輸入站內有效 ID 或直接留空";
    if (is_rejected(resolved))
        return "對方拒收您的信件";
    switch (mail_check_recipient(resolved)) {
    case MAILSEND_OK:
        return NULL;
    case MAILSEND_ERR_QUOTA:
        return "對方" MSG_MAILBOX_FULL "，無法收信";
    default:
        return "對方無法收信";
    }
}

static const vform_field_t order_song_fields[] = {
    VFORM_FIELD_TEXT("留言者", "可填暱稱或匿名", NULL,
                     order_song_form_data_t, sender, 0, NULL),
    {
        .label = "留言給",
        .hint = "可填暱稱或匿名",
        .type = VFORM_TEXT,
        .offset = offsetof(order_song_form_data_t, receiver),
        .size = MEMBER_SIZE(order_song_form_data_t, receiver),
        .is_visible = song_is_not_override,
    },
    VFORM_FIELD_TEXT("想說的話", "想對他/她說的內容 (必填)", NULL,
                     order_song_form_data_t, say, 0, validate_song_say),
    {
        .label = "轉寄信箱",
        .hint = "寄到信箱的站內真實ID (選填)",
        .type = VFORM_TEXT,
        .offset = offsetof(order_song_form_data_t, address),
        .size = MEMBER_SIZE(order_song_form_data_t, address),
        .vget_flags = VGET_LOWERCASE | VGET_ASCII_ONLY,
        .validator = validate_song_address,
        .is_visible = song_is_not_override,
    },
};

static const vform_def_t order_song_form = {
    .title        = "心情點播留言",
    .mode         = VFORM_MODE_INPLACE,
    .fields       = order_song_fields,
    .num_fields   = ARRAY_SIZE(order_song_fields),
};

static int
do_order_song(void)
{
    char            sender[IDLEN + 1], receiver[IDLEN + 1] = "", buf[200],
		    genbuf[200], filename[256], say[51];
    char            trans_buffer[PATHLEN];
    char            address[IDLEN+1];
    FILE           *fp, *fp1;
    fileheader_t    mail;
    int             nsongs;
    char save_title[STRLEN];
    const char *override_receiver = NULL;

    // 由於變免費了，改成要看退文跟登入天數
#ifdef ORDERSONG_MAX_BADPOST
    if (IS_ENABLED(CONFIG_ASSESS) && cuser.badpost > ORDERSONG_MAX_BADPOST) {
        vmsgf("為避免濫用，留言前請先消除退文記錄至 %d 篇以下",
                ORDERSONG_MAX_BADPOST);
        return 0;
    }
#endif
#ifdef ORDERSONG_MIN_NUMLOGINDAYS
    if (cuser.numlogindays < ORDERSONG_MIN_NUMLOGINDAYS) {
        vmsgf("為避免濫用，留言前要先有%s %d %s",
                STR_LOGINDAYS, ORDERSONG_MIN_NUMLOGINDAYS, STR_LOGINDAYS_QTY);
        return 0;
    }
#endif

    STRLCPY(buf, Cdatedate(&now));
    lockreturn0(OSONG, LOCK_MULTI);
    pwcuReload();

    /* Jaky 一人一天點一首 */
    if (StatGetDailySong() > 0 && !HasUserPerm(PERM_SYSOP)) {
	move(22, 0);
	vmsg("你今天已經留過言囉，明天再來吧....");
	unlockutmpmode();
	return 0;
    }

    while (1) {
	char ans[4];
	move(12, 0);
	clrtobot();
	prints("親愛的 %s 歡迎來到心情點播留言系統\n\n", cuser.userid);
	outs(ANSI_COLOR(1) "注意心情點播內容請勿涉及謾罵 人身攻擊 猥褻"
	     "公然侮辱 誹謗\n"
	     "若有上述違規情形，站方將保留決定是否公開內容的權利\n"
             "且違規者將不受匿名保護(其 ID 可被公佈於公開看板)\n"
	     "如不同意請按 (3) 離開。" ANSI_RESET "\n");
	getdata(18, 0,
		"請選擇 " ANSI_COLOR(1) "1)" ANSI_RESET " 開始留言、"
		ANSI_COLOR(1) "2)" ANSI_RESET " 看範本、"
		"或是 " ANSI_COLOR(1) "3)" ANSI_RESET " 離開: ",
		ans, sizeof(ans), DOECHO);

	if (ans[0] == '1')
	    break;
	else if (ans[0] == '2') {
	    a_menu("留言範本", note_path(ORDERSONG_BOOK), 0, 0, NULL, NULL);
	    clear();
	}
	else if (ans[0] == '3') {
	    vmsg("謝謝光臨 :)");
	    unlockutmpmode();
	    return 0;
        }
    }

    order_song_form_data_t sdata;
    memset(&sdata, 0, sizeof(sdata));
    STRLCPY(sdata.sender, cuser.userid);

    if (IS_ENABLED(CONFIG_ANGEL)) {
	override_receiver = angel_order_song(sdata.receiver,
					     sizeof(sdata.receiver));
	if (override_receiver)
	    sdata.has_override = true;
    }

    if (!vform_run(&order_song_form, &sdata, NULL)) {
        unlockutmpmode();
        return 0;
    }

    reduce_blank(sdata.say, sdata.say);
    STRLCPY(sender, sdata.sender);
    STRLCPY(receiver, sdata.receiver);
    STRLCPY(say, sdata.say);
    STRLCPY(address, sdata.address);
    SNPRINTF(save_title, "%s:%s", sender, say);

    vmsg("接著要選範本囉...");
    a_menu("留言範本", note_path(ORDERSONG_BOOK), 0, 0, trans_buffer, NULL);
    if (!trans_buffer[0] || !order_song_template_ok(trans_buffer) ||
	!(fp = fopen(trans_buffer, "r"))) {
	unlockutmpmode();
	return 0;
    }
    if (IS_ENABLED(CONFIG_DEBUG))
        vmsg(trans_buffer);
    // With CONFIG_GEM the songs are kept by gem.svc: written in tmp/ first.
    STRLCPY(filename, IS_ENABLED(CONFIG_GEM) ? "tmp" : note_path(ORDERSONG_DIR));
    stampfile(filename, &mail);
    unlink(filename);

    if (!(fp1 = fopen(filename, "w"))) {
	fclose(fp);
	unlockutmpmode();
	return 0;
    }
    STRLCPY(mail.owner, "[心情點播]");
    SNPRINTF(mail.title, "◇ %s 留言給 %s ", sender,
             receiver);

    while (fgets(buf, sizeof(buf), fp)) {
	char           *po;
	size_t          off, end;
	if (!strncmp(buf, "標題: ", 6)) {
	    clear();
	    move(10, 10);
	    outs(buf);
	    pressanykey();
	    fclose(fp);
	    fclose(fp1);
	    unlockutmpmode();
	    return 0;
	}
	/* Resume each search after the inserted text, so a value that
	 * contains the same marker is not expanded again (endless loop). */
	off = 0;
	while ((po = mbs_strstr(buf + off, "<~Src~>"))) {
	    const char *dot = "";
	    if (is_validuserid(sender) && strcmp(sender, cuser.userid) != 0)
		dot = ".";
	    po[0] = 0;
	    end = (size_t)(po - buf) + strlen(sender) + strlen(dot);
	    SNPRINTF(genbuf, "%s%s%s%s", buf, sender, dot, po + 7);
	    STRLCPY(buf, genbuf);
	    off = end < strlen(buf) ? end : strlen(buf);
	}
	off = 0;
	while ((po = mbs_strstr(buf + off, "<~Des~>"))) {
        const char *r = receiver;
        if (IS_ENABLED(CONFIG_ANGEL) && mbs_strstr(po, "小天使") && mbs_strstr(receiver, "小天使") &&
            override_receiver) {
            r = override_receiver;
        }
	    po[0] = 0;
	    end = (size_t)(po - buf) + strlen(r);
	    SNPRINTF(genbuf, "%s%s%s", buf, r, po + 7);
	    STRLCPY(buf, genbuf);
	    off = end < strlen(buf) ? end : strlen(buf);
	}
	off = 0;
	while ((po = mbs_strstr(buf + off, "<~Say~>"))) {
	    po[0] = 0;
	    end = (size_t)(po - buf) + strlen(say);
	    SNPRINTF(genbuf, "%s%s%s", buf, say, po + 7);
	    STRLCPY(buf, genbuf);
	    off = end < strlen(buf) ? end : strlen(buf);
	}
	fputs(buf, fp1);
    }
    fclose(fp1);
    fclose(fp);

    file_appendf("etc/osong.log",
              "id: %-12s ◇ %s 留言給 %s : \"%s\", 轉寄至 %s\n",
              cuser.userid, sender, receiver, say, address);

    if (IS_ENABLED(CONFIG_ANGEL) && override_receiver)
	angel_log_order_song(override_receiver);

    int appended = order_song_append(filename, &mail) != -1;
    if (!appended) {
        // The mail still goes; say the moving board will not show it.
        const char *why = IS_ENABLED(CONFIG_GEM) ? gem_last_error() : "append";
        log_filef("log/osong.err", "%s %s: %s\n", Cdatelite(&now), cuser.userid, why);
        vmsgf("留言無法放上動態看板 (%s)，請到 " BN_BUGREPORT " 板回報", why);
    }
    if (appended) {
	StatIncDailySong();
	/* Jaky 超過 MAX_ADBANNER 首歌就開始砍 */
	// XXX 載入的順序會長得像是:
	// 3. ◆ <系統> 動態看板   SYSOP [01/23/08]
	// 4. ◆ <點歌> 動態看板   Ptt   [08/26/09]
	// 5. ◆ <廣告> 動態看板   SYSOP [08/22/09]
	// 6. ◆ <看板> 動態看板   SYSOP [04/16/09]
	// 由於點歌部份算是早載入的，不能直接用 MAX_ADBANNER 不然後面都沒得玩。
	nsongs = order_song_count();
	if (nsongs > MAX_SONGS) {
	    // XXX race condition
	    order_song_trim(nsongs - MAX_SONGS);
	}
	SNPRINTF(genbuf, "%s says \"%s\" to %s.",
		sender, say, receiver);
	log_usies("OSONG", genbuf);
    }
    SNPRINTF(save_title, "%s:%s", sender, say);
    hold_mail(filename, receiver, save_title);
    if (*address) {
	save_mailbox(cuser.userid, address, save_title, NULL, filename, 0, MAILSEND_FLAG_ALLOW_FORWARD | MAILSEND_FLAG_CHECK_RECV_LIMIT, NULL);
    }
    // gem.svc keeps its own copy.
    if (IS_ENABLED(CONFIG_GEM))
        unlink(filename);

    clear();
    outs(
	 "\n\n  恭喜您完成囉...\n"
	 "  一小時內動態看板會自動重新更新，\n"
	 "  大家就可以看到您的心情點播留言囉！\n\n"
	 "  有任何問題可以到 " BN_NOTE " 板的精華區找答案，\n"
	 "  也可在 " BN_NOTE " 板精華區看到自己的留言記錄。\n"
	 "  有任何寶貴的意見也歡迎到 " BN_NOTE " 看板提出，\n"
	 "  讓親切的板主為您服務。\n");
    pressanykey();
    sortsong();
    topsong();

    unlockutmpmode();
    return 1;
}

int
ordersong(void)
{
    do_order_song();
    return 0;
}

// topsong

#define QCAST     int (*)(const void *, const void *)

typedef struct songcmp_t {
    char            name[100];
    char            cname[100];
    int             count;
}               songcmp_t;


static int
count_cmp(songcmp_t * b, songcmp_t * a)
{
    return (a->count - b->count);
}

int
topsong(void)
{
    more(FN_TOPSONG, YEA);
    return 0;
}


static void
sortsong(void)
{
    FILE           *fo, *fp = fopen(BBSHOME "/" FN_USSONG, "r");
    songcmp_t      *songs;
    int             n;
    char            buf[256], cbuf[256];
    int totalcount = 0;

    if (!fp)
	return;
    if (!(fo = fopen(FN_TOPSONG, "w"))) {
	fclose(fp);
	return;
    }
    songs = (songcmp_t *)calloc(MAX_SONGS + 1, sizeof(songcmp_t));
    if (!songs) {
	fclose(fp);
	fclose(fo);
	return;
    }
    totalcount = 0;
    /* XXX: 除了前 MAX_SONGS 首, 剩下不會排序 */
    while (fgets(buf, 200, fp)) {
	chomp(buf);
	strip_blank(cbuf, buf);
	if (!cbuf[0] || !isprint2((int)cbuf[0]))
	    continue;

	for (n = 0; n < MAX_SONGS && songs[n].name[0]; n++)
	    if (!strcmp(songs[n].cname, cbuf))
		break;
	STRLCPY(songs[n].name, buf);
	STRLCPY(songs[n].cname, cbuf);
	songs[n].count++;
	totalcount++;
    }
    qsort(songs, MAX_SONGS, sizeof(songcmp_t), (QCAST) count_cmp);
    fprintf(fo,
	    "    " ANSI_COLOR(36) "──" ANSI_COLOR(37) "名次" ANSI_COLOR(36) "──────" ANSI_COLOR(37)
	    "範本" ANSI_COLOR(36) "───────────" ANSI_COLOR(37) "次數" ANSI_COLOR(36)
	    "──" ANSI_COLOR(32) "共%d次" ANSI_COLOR(36) "──" ANSI_RESET "\n", totalcount);
    for (n = 0; n < 100 && songs[n].name[0]; n++) {
	fprintf(fo, "      %5d. %-38.38s %4d " ANSI_COLOR(32) "[%.2f]" ANSI_RESET "\n", n + 1,
		songs[n].name, songs[n].count,
		(float)songs[n].count / totalcount);
    }
    fclose(fp);
    fclose(fo);
    free(songs);
}
