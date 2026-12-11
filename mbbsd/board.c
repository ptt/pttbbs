#include "bbs.h"
#include "psb.h"
#include "activity.h"

/* personal board state
 * 相對於看板的 attr (BRD_* in ../include/pttstruct.h),
 * 這些是用在 user interface 的 flag */
#define NBRD_FAV    	 1
#define NBRD_BOARD	 2
#define NBRD_LINE   	 4
#define NBRD_FOLDER	 8
#define NBRD_TAG	16
#define NBRD_UNREAD     32
#define NBRD_SYMBOLIC   64

#define TITLE_MATCH(bptr, key)     ((key)[0] && !strcasestr((bptr)->desc, (key)) && !strcasestr((bptr)->bclass, (key)))

#define B_TOTAL(bptr)        (getbrt((bptr)->bid)->total)
#define B_LASTPOSTTIME(bptr) (getbrt((bptr)->bid)->lastposttime)
#define B_BH(bptr)           (&bcache[(bptr)->bid - 1])

#define HasFavEditPerm() HasUserPerm(PERM_BASIC)

typedef struct {
    int             bid;
    unsigned char   myattr;
} __attribute__ ((packed)) boardstat_t;

/**
 * class_bid 的意義
 *   class_bid < 0   熱門看板
 *   class_bid = 0   我的最愛
 *   class_bid = 1   分類看板
 *   class_bid > 1   其他目錄
 */
#define IN_HOTBOARD()	(class_bid < 0)
#define IN_FAVORITE()	(class_bid == 0)
#define IN_CLASSROOT()	(class_bid == 1)
#define IN_SUBCLASS()	(class_bid > 1)
#define IN_CLASS()	(class_bid > 0)
static int      class_bid = 0;

static int nbrdsize = 0;
static boardstat_t *nbrd = NULL;
/* Whether nbrd holds only the placeholder row that load_boards() puts in an
 * empty My Favorites or hot board list, so that the list stays open. */
static int nbrd_placeholder = 0;
static char	choose_board_depth = 0;
static int      brdnum;
static char     yank_flag = 1;

static time4_t   last_save_fav_and_brc;

/* These are all the states yank_flag may be. */
// XXX IS_LISTING_FAV() does not mean we are in favorite.
// That is controlled by IN_FAVORITE().
#define LIST_FAV()         (yank_flag = 0)
#define LIST_BRD()         (yank_flag = 1)
#define IS_LISTING_FAV()   (yank_flag == 0)
#define IS_LISTING_BRD()   (yank_flag == 1)

// 程式中有特別用途所以不得自行 post / 修改的看板
int
is_readonly_board(const char *bname)
{
    return (strcasecmp(bname, BN_SECURITY) == 0 ||
	    strcasecmp(bname, BN_ALLPOST ) == 0 );
}

/* Whether enter_board() can enter board boardname: its bid if so, or the
 * error enter_board() returns. */
int board_enterable(const char *boardname)
{
    boardheader_t  *bh;
    int bid;
    char bpath[PATHLEN];
    struct stat     st;

    if (boardname[0] == '\0' || !(bid = getbnum(boardname)))
	return -1;
    assert(0<=bid-1 && bid-1<MAX_BOARD);
    bh = getbcache(bid);
    if (!HasBoardPerm(bh))
	return -2;
    if (IS_GROUP(bh))
	return -1;
    if (bh->brdname[0] == '\0')
	return -3;

    setbpath(bpath, bh->brdname);
    // Mkdir(bpath);
    if (stat(bpath, &st) == -1) {
	return -3;
    }
    return bid;
}

/**
 * @param[in]	boardname	board name, case insensitive
 * @return	0	if success
 * 		-1	if not found
 * 		-2	permission denied
 * 		-3	error
 * @note enter board:
 * 	1. setup brc (currbid, currboard, currbrdattr)
 * 	2. set currbid, currBM, currmode, currdirect
 * 	3. utmp brc_id
 */
int enter_board(const char *boardname)
{
    boardheader_t  *bh;
    int bid;
    char bname[BRDNAME_SIZE];

    /* checking ... */
    if ((bid = board_enterable(boardname)) < 0)
	return bid;
    bh = getbcache(bid);
    STRLCPY(bname, bh->brdname);
    // Deleted since board_enterable() looked.
    if (bname[0] == '\0')
	return -3;

    /* really enter board */
    brc_update();
    brc_initial_board(bname);
    setutmpbid(currbid);

    set_board();
    set_currdirect(TEMP_BDIR(currboard));

    {
        uint32_t cc = get_client_code();
        int is_exempt = HasUserPerm(ACTIVITY_EXEMPT_PERMS);
        activity_nav_track(cuser.userid, cuser.firstlogin, fromhost,
                           cc, is_exempt, ACTIVITY_NAV_BOARD_SWITCH, currbid,
                           0, NULL, 0, activity_slow_alert);
    }

    return 0;
}


static void imovefav(int old)
{
    char buf[5];
    int new;

    getdata(b_lines - 1, 0, "請輸入新次序:", buf, sizeof(buf), DOECHO);
    new = atoi(buf) - 1;
    if (new < 0 || brdnum <= new){
	vmsg("輸入範圍有誤!");
	return;
    }
    move_in_current_folder(old, new);
}

void
init_brdbuf(void)
{
    if (brc_initialize())
	return;
}

void
save_brdbuf(void)
{
    fav_save();
    fav_free();
}

// Whether the user may read bptr, by the rules of bof (bof_bbs_can_read()),
// sysops passing only if with_sysop: 0 (no), 1 (yes), or 2 (NBRD_BOARD) if
// only as a hidden board that does not hide its posts (not as a friend of
// it), which the lists treat apart.
// mbbsd_person() for board_perm(), which the lists call for every board:
// built again only when what the rules of reading look at changes.
static const bof_person_t *
list_person(void)
{
    static bof_person_t me;
    static int me_usernum = -1, me_over_18;
    static uint32_t me_level;
    static time4_t me_firstlogin;

    if (me_usernum != usernum || me_level != cuser.userlevel ||
        me_firstlogin != cuser.firstlogin ||
        me_over_18 != cuser.over_18) {
        me = mbbsd_person();
        me_usernum = usernum;
        me_level = cuser.userlevel;
        me_firstlogin = cuser.firstlogin;
        me_over_18 = cuser.over_18;
    }
    return &me;
}

static int
board_perm(const boardheader_t *bptr, int with_sysop)
{
    bof_bbs_rule_t rule;

    // Sysops read every board, as bof_bbs_can_read() lets them: not
    // asked for each board of a list.
    if (with_sysop && HasUserPerm(PERM_SYSOP))
        return 1;
    bof_person_t me = *list_person();

    // An empty slot (a deleted board) passes, as it always did.
    if (!bptr->brdname[0])
        return 1;
    if (!with_sysop)
        me.bbs_perms &= ~PERM_SYSOP;
    if (bof_bbs_can_read_at(&me, (int)(bptr - bcache) + 1, &rule) !=
        BOF_OK) {
        // Without the shortcut of sysops, PERM_SYSOP still counts
        // for the level of the board, as HasUserPerm() does.
        return !with_sysop && rule == BOF_BBS_RULE_LEVEL &&
            HasUserPerm(bptr->level);
    }
    return rule == BOF_BBS_RULE_HIDDEN ? 2 : 1;
}

static int
HasBoardPermNormally(boardheader_t *bptr)
{
    return board_perm(bptr, 0);
}

int
HasBoardPerm(boardheader_t *bptr)
{
    return board_perm(bptr, 1);
}

int
BoardPermNeedsSysopOverride(boardheader_t *bptr)
{
    return HasUserPerm(PERM_SYSOP) && !HasBoardPermNormally(bptr);
}

// board configuration utilities

static int
b_post_note(void)
{
    char            yn[3];

    // if(!CBRD_IS_BM()) return DONOTHING;
    vs_hdr("自訂注意事項");

    AUTO_BFILE(buf, currboard, FN_POST_NOTE);
    move(b_lines-2, 0); clrtobot();

    if (more(buf, NA) == -1)
	more("etc/" FN_POST_NOTE, NA);

    getdata(b_lines - 2, 0, "自訂發文注意事項: (y)編輯/(d)刪除/(n)不變? [y/d/N]:",
	    yn, sizeof(yn), LCECHO);
    if (yn[0] == 'y')
	veditfile(buf);
    else if (yn[0] == 'd')
	unlink(buf);

    return FULLUPDATE;
}

static void
truncate_category(char *cat, size_t cat_sz, const char *src)
{
    int cur_w = 0;
    size_t cat_len = 0;
    while (*src && cur_w < 4) {
        int char_bytes = mb_bytes(src);
        int char_w = mb_width(src);
        if (char_bytes <= 0) char_bytes = 1;
        if (char_w <= 0) char_w = 1;
        if (cur_w + char_w > 4)
            break;
        if (cat_len + (size_t)char_bytes >= cat_sz)
            break;
        memcpy(cat + cat_len, src, char_bytes);
        cat_len += char_bytes;
        cur_w += char_w;
        src += char_bytes;
    }
    cat[cat_len] = '\0';
    mbs_safe_trim(cat);
}

#define MAX_POSTTYPES 8

typedef struct {
    boardheader_t *bp;
    int total;
    char categories[MAX_POSTTYPES][SZ_COLS(5)];
    char tmpl_files[MAX_POSTTYPES][PATHLEN];
    bool has_tmpl[MAX_POSTTYPES];
    char first_lines[MAX_POSTTYPES][128];
} posttype_tmpl_ctx_t;

// Kept const to stay in .rodata / .data.rel.ro and avoid dirtying .data RSS.
static const VCOL tmpl_coldefs[] = {
    { "", 3, 3, 100 },
    { "類別", 8, 8, 30 },
    { "範本", 6, 6, 20 },
    { "範本內容", 20, 0, 100 },
    { 0 },
};
#define TMPL_COLS (ARRAY_SIZE(tmpl_coldefs) - 1)

static void
tmpl_refresh_item(posttype_tmpl_ctx_t *cx, int idx)
{
    const char *filepath = cx->tmpl_files[idx];
    if (dashs(filepath) > 0) {
        cx->has_tmpl[idx] = true;
        cx->first_lines[idx][0] = '\0';
        FILE *fp = fopen(filepath, "r");
        if (fp) {
            char line[128];
            while (fgets(line, sizeof(line), fp)) {
                chomp(line);
                char *p = line;
                while (*p == ' ' || *p == '\t') p++;
                if (*p != '\0') {
                    strip_control_sequence(line, line);
                    strlcpy(cx->first_lines[idx], line, sizeof(cx->first_lines[idx]));
                    break;
                }
            }
            fclose(fp);
            if (cx->first_lines[idx][0] == '\0') {
                strlcpy(cx->first_lines[idx], "(空白內容)", sizeof(cx->first_lines[idx]));
            }
        }
    } else {
        if (dashf(filepath))
            unlink(filepath);
        cx->has_tmpl[idx] = false;
        cx->first_lines[idx][0] = '\0';
    }
}

static int
tmpl_header(PSB_CTX *ctx)
{
    posttype_tmpl_ctx_t *cx = (posttype_tmpl_ctx_t *)ctx->cmd.priv;
    vs_draw_hdr2("文章類別範本設定", cx->bp->brdname);
    outs("請按 Enter 編輯範本，按 d 刪除範本，按 ←/q 結束離開。\n");
    return 0;
}

static int
tmpl_renderer(int i, PSB_CTX *ctx)
{
    posttype_tmpl_ctx_t *cx = (posttype_tmpl_ctx_t *)ctx->cmd.priv;
    if (i < 0 || i >= cx->total)
        return 0;

    const char *status = cx->has_tmpl[i] ? "有" : "無";
    render_columns(ctx,
                   "",
                   cx->categories[i],
                   status,
                   cx->first_lines[i]);
    return 0;
}

static int
tmpl_footer(PSB_CTX *ctx GCC_UNUSED)
{
    vs_footer("範本設定", " (Enter)編輯 (d)刪除 	(q/←)離開");
    return 0;
}

static int
tmpl_cmd_edit(cmd_ctx_t *ctx)
{
    posttype_tmpl_ctx_t *cx = (posttype_tmpl_ctx_t *)ctx->priv;
    int idx = ctx->curr;
    if (idx < 0 || idx >= cx->total)
        return 0;

    char *filepath = cx->tmpl_files[idx];
    char bdir[PATHLEN];
    setbpath(bdir, cx->bp->brdname);
    if (!dashd(bdir))
        Mkdir(bdir);

    veditfile(filepath);
    tmpl_refresh_item(cx, idx);
    ctx->redraw = true;
    return 0;
}

static int
tmpl_cmd_delete(cmd_ctx_t *ctx)
{
    posttype_tmpl_ctx_t *cx = (posttype_tmpl_ctx_t *)ctx->priv;
    int idx = ctx->curr;
    if (idx < 0 || idx >= cx->total)
        return 0;

    if (!cx->has_tmpl[idx]) {
        vmsg("此類別尚無範本。");
        return 0;
    }

    char prompt[128];
    snprintf(prompt, sizeof(prompt), "確定要刪除「%s」的範本嗎？(y/N) ", cx->categories[idx]);
    if (vans(prompt) == 'y') {
        unlink(cx->tmpl_files[idx]);
        tmpl_refresh_item(cx, idx);
        vmsg("範本已刪除。");
        ctx->redraw = true;
    } else {
        ctx->redraw_footer_lines = 1;
    }
    return 0;
}

static const cmd_t tmpl_cmds[] = {
    { KEY_ENTER, "編輯", "編輯文章範本", tmpl_cmd_edit, 0, CMD_PRIO_MAX, true },
    { KEY_RIGHT, NULL, NULL, tmpl_cmd_edit, 0, CMD_PRIO_NONE, true },
    { 'e', NULL, NULL, tmpl_cmd_edit, 0, CMD_PRIO_NONE, true },
    { 'r', NULL, NULL, tmpl_cmd_edit, 0, CMD_PRIO_NONE, true },
    { 'd', "刪除", "刪除文章範本", tmpl_cmd_delete, 0, CMD_PRIO_HIGH, true },
    { KEY_DEL, NULL, NULL, tmpl_cmd_delete, 0, CMD_PRIO_NONE, true },
    { 0, NULL, NULL, NULL, 0, CMD_PRIO_NONE }
};

static int
b_posttype_templates(boardheader_t *bp)
{
    FILE *fp;
    char buf[256];
    posttype_tmpl_ctx_t cx;

    memset(&cx, 0, sizeof(cx));
    cx.bp = bp;
    fp = fopen(TEMP_BFILE(bp->brdname, FN_POSTTYPE), "r");
    if (!fp)
        return 0;

    int count = 0;
    while (count < MAX_POSTTYPES && fgets(buf, sizeof(buf), fp)) {
        chomp(buf);
        char *p = buf;
        while (*p == ' ' || *p == '\t') p++;
        if (*p == '#' || *p == '\0')
            continue;

        char *end = p + strlen(p) - 1;
        while (end > p && (*end == ' ' || *end == '\t')) {
            *end = '\0';
            end--;
        }
        if (*p == '\0')
            continue;

        char cat[32];
        truncate_category(cat, sizeof(cat), p);

        if (cat[0] != '\0') {
            strlcpy(cx.categories[count], cat, sizeof(cx.categories[count]));
            setbnfile(cx.tmpl_files[count], bp->brdname, "postsample", count);
            tmpl_refresh_item(&cx, count);
            count++;
        }
    }
    fclose(fp);

    if (count == 0)
        return 0;

    cx.total = count;

    PSB_CTX ctx = {
        .cmd = {
            .curr = 0,
            .total = count,
            .priv = &cx,
            .caption = "文章類別範本設定",
        },
        .header_lines = 3,
        .footer_lines = 1,
        .cols = TMPL_COLS,
        .vcols = tmpl_coldefs,
        .col_paddings = 1,
        .header = tmpl_header,
        .footer = tmpl_footer,
        .renderer = tmpl_renderer,
        .cmds = tmpl_cmds,
    };

    psb_main(&ctx);
    return 0;
}

static int
b_posttype(void)
{
    boardheader_t *bp;
    char tmpfile[PATHLEN];
    char out_tmp[PATHLEN];
    char bdir[PATHLEN];
    FILE *fp_in, *fp_out;
    char buf[256];

    assert(0 <= currbid - 1 && currbid - 1 < MAX_BOARD);
    bp = getbcache(currbid);
    AUTO_BFILE(posttype_path, bp->brdname, FN_POSTTYPE);

    scratch_path(tmpfile, sizeof(tmpfile), "posttype");
    fp_out = fopen(tmpfile, "w");
    if (!fp_out) {
        vmsg("無法建立暫存檔");
        return FULLUPDATE;
    }

    fputs("# 每一行代表一個類別，類別最多四個字（一個中文字算2字）\n"
          "# 以 # 開頭為註解，儲存檔案時會自動忽略\n"
          "# 若清空內容儲存，將會刪除看版的發文類別設定\n"
          "# 儲存離開後，可繼續設定各類別之範本（Template）\n", fp_out);

    fp_in = fopen(posttype_path, "r");
    if (fp_in) {
        while (fgets(buf, sizeof(buf), fp_in)) {
            fputs(buf, fp_out);
        }
        fclose(fp_in);
    }
    fclose(fp_out);

    int res = veditfile(tmpfile);
    if (res >= 0) {
        fp_in = fopen(tmpfile, "r");
        if (fp_in) {
            snprintf(out_tmp, sizeof(out_tmp), "%s.new", posttype_path);
            FILE *fp_new = fopen(out_tmp, "w");
            int valid_count = 0;

            if (fp_new) {
                while (fgets(buf, sizeof(buf), fp_in)) {
                    chomp(buf);
                    char *p = buf;
                    while (*p == ' ' || *p == '\t') p++;
                    if (*p == '#' || *p == '\0')
                        continue;

                    char *end = p + strlen(p) - 1;
                    while (end > p && (*end == ' ' || *end == '\t')) {
                        *end = '\0';
                        end--;
                    }
                    if (*p == '\0')
                        continue;

                    char cat[32];
                    truncate_category(cat, sizeof(cat), p);

                    if (cat[0] != '\0') {
                        fprintf(fp_new, "%s\n", cat);
                        valid_count++;
                    }
                }
                fclose(fp_new);

                if (valid_count > 0) {
                    setbpath(bdir, bp->brdname);
                    if (!dashd(bdir))
                        Mkdir(bdir);
                    rename(out_tmp, posttype_path);
                    b_posttype_templates(bp);
                    vmsg("發文類別已更新。");
                } else {
                    unlink(out_tmp);
                    unlink(posttype_path);
                    vmsg("已清除發文類別設定。");
                }
            }
            fclose(fp_in);
        }
    }

    else {
        if (dashf(posttype_path) && vans("要編輯現有類別的範本嗎？(y/N) ") == 'y') {
            b_posttype_templates(bp);
        }
    }

    unlink(tmpfile);
    return FULLUPDATE;
}

static int
b_notes_edit(void)
{
    if (CBRD_IS_BM()) {
	assert(0<=currbid-1 && currbid-1<MAX_BOARD);
	b_note_edit_bname(currbid);
	return FULLUPDATE;
    }
    return 0;
}

// integrated board config
typedef struct {
    boardheader_t *bp;
    PSB_CTX *psb;
    int touched;
    bool readonly;
    bool can_edit;
    // Set while getting values for the modlog, which must not
    // include the personal parts (e.g. the user's own login count).
    bool for_log;
    // Reason of the change, if the setter asked for one.
    char reason[MODLOG_REASON_LEN];
    // The change is also recorded in BN_POLICELOG, see modlog_police().
    bool police;
} bconfig_ctx_t;

typedef struct BConfigItem {
    char hotkey;
    const char *desc;
    const char *on_str;
    const char *off_str;
    int flag;
    int perm;
    const char *(*getter)(const bconfig_ctx_t *cx, const struct BConfigItem *item,
                          char *buf, size_t sz);
    cmd_cb_t setter;
    // The board file the setter edits, to tell if it changed.
    const char *bfile;
    // What Enter does in read only mode.
    cmd_cb_t viewer;
} BConfigItem;

static const char *
bcfg_get_flag(const bconfig_ctx_t *cx, const BConfigItem *item, char *buf, size_t sz)
{
    strlcpy(buf, (cx->bp->brdattr & item->flag) ? item->on_str : item->off_str, sz);
    return buf;
}

static const char *
bcfg_get_title(const bconfig_ctx_t *cx, const BConfigItem *item GCC_UNUSED,
               char *buf, size_t sz)
{
    strlcpy(buf, cx->bp->desc, sz);
    return buf;
}

static const char *
bcfg_get_no_downvote(const bconfig_ctx_t *cx, const BConfigItem *item GCC_UNUSED,
               char *buf, size_t sz)
{
    bool disabled = IS_ENABLED(CONFIG_RATING) ?
        !(cx->bp->brdattr & BRD_SCORE) : (cx->bp->brdattr & BRD_NO_COMMENTS);
    strlcpy(buf, (disabled || (cx->bp->brdattr & BRD_NO_DOWNVOTE))
                 ? ANSI_COLOR(1) "不開放" ANSI_RESET : "開放", sz);
    return buf;
}

#if !IS_ENABLED(CONFIG_RATING)
static const char *
bcfg_get_fastrecmd(const bconfig_ctx_t *cx, const BConfigItem *item GCC_UNUSED,
                   char *buf, size_t sz)
{
    const boardheader_t *bp = cx->bp;
    int d = 0;
    if (bp->brdattr & BRD_NO_COMMENTS)
        d = -1;
    else if ((bp->brdattr & BRD_NO_FAST_COMMENT) && bp->fastcomment_pause > 0)
        d = bp->fastcomment_pause;
    if (d > 0)
        snprintf(buf, sz, ANSI_COLOR(1) "限制 (間隔 %d 秒)" ANSI_RESET, d);
    else if (d < 0)
        strlcpy(buf, ANSI_COLOR(1) "限制 (已禁推)" ANSI_RESET, sz);
    else
        strlcpy(buf, "開放", sz);
    return buf;
}
#endif

static const char *
bcfg_get_edit_entry(const bconfig_ctx_t *cx, const BConfigItem *item GCC_UNUSED,
                    char *buf, size_t sz)
{
    strlcpy(buf, cx->readonly ? "[唯讀檢視]" : "[進入編輯]", sz);
    return buf;
}

static const char *
bcfg_get_enter_entry(const bconfig_ctx_t *cx, const BConfigItem *item GCC_UNUSED,
                     char *buf, size_t sz)
{
    strlcpy(buf, cx->readonly ? "[唯讀檢視]" : "[進入管理]", sz);
    return buf;
}

static const char *
bcfg_get_post_logins(const bconfig_ctx_t *cx, const BConfigItem *item GCC_UNUSED,
                     char *buf, size_t sz)
{
    const boardheader_t *bp = cx->bp;
    int limit = (int)bp->post_limit_logins * 10;
    if (limit == 0) {
        strlcpy(buf, "無限制", sz);
    } else if (cx->for_log) {
        snprintf(buf, sz, "%d 次以上", limit);
    } else {
        int my_logins = (int)cuser.numlogindays;
        if (my_logins < limit) {
            snprintf(buf, sz, "%d 次以上 " ANSI_COLOR(1;31) "*未達標" ANSI_RESET " (您: %d 次)", limit, my_logins);
        } else {
            snprintf(buf, sz, "%d 次以上 (您: %d 次)", limit, my_logins);
        }
    }
    return buf;
}

static const char *
bcfg_get_post_badpost(const bconfig_ctx_t *cx, const BConfigItem *item GCC_UNUSED,
                      char *buf, size_t sz)
{
    const boardheader_t *bp = cx->bp;
    if (bp->post_limit_badpost == 0) {
        strlcpy(buf, "無限制", sz);
    } else if (cx->for_log) {
        snprintf(buf, sz, "%d 篇以下", 255 - (int)bp->post_limit_badpost);
    } else {
        int limit = 255 - (int)bp->post_limit_badpost;
        int my_bad = (int)cuser.badpost;
        if (my_bad > limit) {
            snprintf(buf, sz, "%d 篇以下 " ANSI_COLOR(1;31) "*已超標" ANSI_RESET " (您: %d 篇)", limit, my_bad);
        } else {
            snprintf(buf, sz, "%d 篇以下 (您: %d 篇)", limit, my_bad);
        }
    }
    return buf;
}

static const char *
bcfg_get_post_perm(const bconfig_ctx_t *cx, const BConfigItem *item GCC_UNUSED,
                   char *buf, size_t sz)
{
    const boardheader_t *bp = cx->bp;
    char reason[128];
    const char *pmsg = postperm_msg(bp->brdname);
    char *rmsg = get_board_restriction_reason(currbid, sizeof(reason), reason);

    if (!pmsg && !rmsg) {
        snprintf(buf, sz, ANSI_COLOR(1;32) "具有發文與" COMMENT_STR "權限" ANSI_RESET);
    } else if (pmsg) {
        snprintf(buf, sz, ANSI_COLOR(1;31) "★受限:" ANSI_RESET " %s", pmsg);
    } else {
        snprintf(buf, sz, ANSI_COLOR(1;31) "★受限:" ANSI_RESET " %s", rmsg);
    }
    return buf;
}

static const char *
bcfg_get_petition_limits(const bconfig_ctx_t *cx, const BConfigItem *item GCC_UNUSED,
                     char *buf, size_t sz)
{
    const boardheader_t *bp = cx->bp;
    int llogin = (int)bp->petition_limit_logins * 10;
    int lbad = bp->petition_limit_badpost ? (255 - (int)bp->petition_limit_badpost) : -1;
    if (llogin == 0 && lbad < 0) {
        strlcpy(buf, "無特別限制", sz);
    } else if (llogin > 0 && lbad >= 0) {
        snprintf(buf, sz, "登入 %d 次以上 / 退文 %d 篇以下", llogin, lbad);
    } else if (llogin > 0) {
        snprintf(buf, sz, "登入 %d 次以上", llogin);
    } else {
        snprintf(buf, sz, "退文 %d 篇以下", lbad);
    }
    return buf;
}

#define PERM_POSTLIMIT  (PERM_BOARDS | PERM_SYSGROUPOP)
#define PERM_SYSGROUPOP (PERM_SYSOP | PERM_GROUP_LEAD)
#define PERM_POLICEOP   (PERM_SYSOP | PERM_POLICE | PERM_GROUP_LEAD)
#ifdef ALLOW_BM_SET_NOSELFDELPOST
# define PERM_SELFDEL   (PERM_BM | PERM_SYSGROUPOP)
#else
# define PERM_SELFDEL   PERM_SYSGROUPOP
#endif

static const char *
bcfg_getter(const bconfig_ctx_t *cx, const BConfigItem *item, char *buf, size_t sz)
{
    (item->getter ? item->getter : bcfg_get_flag)(cx, item, buf, sz);
    if (!cx->readonly && item->perm != PERM_BM) {
        const char *note = NULL;
        if (item->perm == PERM_SYSOP)
            note = " (限站長)";
        else if (item->perm == PERM_SYSGROUPOP)
            note = " (限群組長/站長)";
        else if (item->perm == (int)PERM_POLICEOP)
            note = " (限警察/群組長/站長)";
        else if (item->perm == (int)PERM_POSTLIMIT)
            note = " (限總管/群組長)";
        if (note)
            strlcat(buf, note, sz);
    }
    return buf;
}

static int
bcfg_set_title(cmd_ctx_t *ctx)
{
    bconfig_ctx_t *cx = (bconfig_ctx_t *)ctx->priv;
    boardheader_t *bp = cx->bp;
    char genbuf[SZ_COLS(BTLEN + 1)];
    ctx->reload = true;
    move(b_lines, 0); clrtoeol();
    outs("請輸入看板新中文敘述: ");
    vgetstr(genbuf, BTLEN, 0, bp->desc);
    if (!genbuf[0] || strcmp(genbuf, bp->desc) == 0)
        return 0;
    cx->touched = 1;
    strip_control_sequence(genbuf, genbuf);
    strlcpy(bp->desc, genbuf, sizeof(bp->desc));
    return 0;
}

static int
bcfg_set_hide(cmd_ctx_t *ctx)
{
    bconfig_ctx_t *cx = (bconfig_ctx_t *)ctx->priv;
    boardheader_t *bp = cx->bp;
    char ans[2];
    ctx->reload = true;
    move(b_lines - 2, 0); clrtobot();
    if (getdata(b_lines - 1, 0, (bp->brdattr & BRD_HIDE) ?
            ANSI_COLOR(1;32) " +++ 確定要解除看板隱形嗎?" ANSI_RESET " [y/N]: " :
            ANSI_COLOR(1;31) " --- 確定要隱形看板嗎?" ANSI_RESET " [y/N]: ",
            ans, sizeof(ans), LCECHO) < 1 || ans[0] != 'y')
        return 0;
    if (bp->brdattr & BRD_HIDE) {
        bp->brdattr &= ~BRD_HIDE;
        bp->brdattr &= ~BRD_POSTMASK;
    } else {
        bp->brdattr |= BRD_HIDE;
        bp->brdattr |= BRD_POSTMASK;
    }
    hbflreload(currbid);
    board_touch_perm(currbid, time4_to_time(now));
    cx->touched = 1;
    vmsg((bp->brdattr & BRD_HIDE) ? " 注意: 看板已隱形" : " 注意: 看板已解除隱形");
    return 0;
}

static int
bcfg_set_bmcount(cmd_ctx_t *ctx)
{
    bconfig_ctx_t *cx = (bconfig_ctx_t *)ctx->priv;
    cx->bp->brdattr ^= BRD_BMCOUNT;
    cx->touched = 1;
    ctx->reload = true;
    return 0;
}

static int
bcfg_set_restrictedpost(cmd_ctx_t *ctx)
{
    bconfig_ctx_t *cx = (bconfig_ctx_t *)ctx->priv;
    cx->bp->brdattr ^= BRD_RESTRICTEDPOST;
    cx->touched = 1;
    ctx->reload = true;
    return 0;
}

static int
bcfg_set_noreply(cmd_ctx_t *ctx)
{
    bconfig_ctx_t *cx = (bconfig_ctx_t *)ctx->priv;
    cx->bp->brdattr ^= BRD_NOREPLY;
    cx->touched = 1;
    ctx->reload = true;
    return 0;
}

static int
bcfg_set_noselfdelpost(cmd_ctx_t *ctx)
{
    bconfig_ctx_t *cx = (bconfig_ctx_t *)ctx->priv;
    cx->bp->brdattr ^= BRD_NOSELFDELPOST;
    cx->touched = 1;
    ctx->reload = true;
    return 0;
}

#if IS_ENABLED(CONFIG_COMMENT_EDIT)
static int
bcfg_set_comment_readonly(cmd_ctx_t *ctx)
{
    bconfig_ctx_t *cx = (bconfig_ctx_t *)ctx->priv;
    cx->bp->brdattr ^= BRD_COMMENT_READONLY;
    cx->touched = 1;
    ctx->reload = true;
    return 0;
}
#endif

#if IS_ENABLED(CONFIG_RATING)
static int
bcfg_set_score(cmd_ctx_t *ctx)
{
    bconfig_ctx_t *cx = (bconfig_ctx_t *)ctx->priv;
    cx->bp->brdattr ^= BRD_SCORE;
    cx->touched = 1;
    ctx->reload = true;
    return 0;
}
#endif

static int
bcfg_set_norecommend(cmd_ctx_t *ctx)
{
    bconfig_ctx_t *cx = (bconfig_ctx_t *)ctx->priv;
    cx->bp->brdattr ^= BRD_NO_COMMENTS;
    cx->touched = 1;
    ctx->reload = true;
    return 0;
}

static int
bcfg_set_no_downvote(cmd_ctx_t *ctx)
{
    bconfig_ctx_t *cx = (bconfig_ctx_t *)ctx->priv;
    boardheader_t *bp = cx->bp;
    if (IS_ENABLED(CONFIG_RATING) ? !(bp->brdattr & BRD_SCORE) :
                                    (bp->brdattr & BRD_NO_COMMENTS))
        bp->brdattr |= BRD_NO_DOWNVOTE;
    bp->brdattr ^= BRD_NO_DOWNVOTE;
    cx->touched = 1;
    ctx->reload = true;
    if (!(bp->brdattr & BRD_NO_DOWNVOTE)) {
        if (IS_ENABLED(CONFIG_RATING))
            bp->brdattr |= BRD_SCORE;
        else
            bp->brdattr &= ~BRD_NO_COMMENTS;
    }
    return 0;
}

#if !IS_ENABLED(CONFIG_RATING)
static int
bcfg_set_fastrecmd(cmd_ctx_t *ctx)
{
    bconfig_ctx_t *cx = (bconfig_ctx_t *)ctx->priv;
    boardheader_t *bp = cx->bp;
    bp->brdattr &= ~BRD_NO_COMMENTS;
    bp->brdattr ^= BRD_NO_FAST_COMMENT;
    cx->touched = 1;
    ctx->reload = true;
    if (bp->brdattr & BRD_NO_FAST_COMMENT) {
        char buf[8] = "";
        if (bp->fastcomment_pause > 0)
            sprintf(buf, "%d", bp->fastcomment_pause);
        getdata_str(b_lines - 1, 0,
                    "請輸入連推時間限制(單位: 秒) [5~240]: ",
                    buf, 4, NUMECHO, buf);
        if (buf[0] >= '0' && buf[0] <= '9')
            bp->fastcomment_pause = atoi(buf);
        if (bp->fastcomment_pause < 5 || bp->fastcomment_pause > 240) {
            if (buf[0])
                vmsg("輸入時間無效，請使用 5~240 之間的數字。");
            bp->fastcomment_pause = 0;
            bp->brdattr &= ~BRD_NO_FAST_COMMENT;
        }
    }
    return 0;
}
#endif

#if !IS_ENABLED(CONFIG_NEST)
static int
bcfg_set_commentshowip(cmd_ctx_t *ctx)
{
    bconfig_ctx_t *cx = (bconfig_ctx_t *)ctx->priv;
    boardheader_t *bp = cx->bp;
    ctx->reload = true;
#if IS_ENABLED(CONFIG_RATING)
    bp->brdattr ^= BRD_COMMENT_SHOWIP;
    cx->touched = 1;
#else
    char ans[2];
    move(b_lines - 2, 0); clrtobot();
    if (getdata(b_lines - 1, 0, (bp->brdattr & BRD_COMMENT_SHOWIP) ?
            ANSI_COLOR(1;32) " --- 確定要停止記錄" COMMENT_STR " IP 嗎?" ANSI_RESET " [y/N]: " :
            ANSI_COLOR(1;31) " +++ 確定要記錄" COMMENT_STR " IP 嗎?" ANSI_RESET " [y/N]: ",
            ans, sizeof(ans), LCECHO) < 1 || ans[0] != 'y')
        return 0;
    bp->brdattr ^= BRD_COMMENT_SHOWIP;
    cx->touched = 1;
    vmsg((bp->brdattr & BRD_COMMENT_SHOWIP) ? " 注意: 開始記錄" COMMENT_STR "IP" : " 注意: 已停止記錄" COMMENT_STR "IP");
#endif
    return 0;
}
#endif

#if !IS_ENABLED(CONFIG_RATING)
static int
bcfg_set_alignedcmt(cmd_ctx_t *ctx)
{
    bconfig_ctx_t *cx = (bconfig_ctx_t *)ctx->priv;
    cx->bp->brdattr ^= BRD_ALIGNEDCMT;
    cx->touched = 1;
    ctx->reload = true;
    return 0;
}
#endif

#if !IS_ENABLED(CONFIG_COMMENT_EDIT)
static int
bcfg_set_mask_content(cmd_ctx_t *ctx)
{
    bconfig_ctx_t *cx = (bconfig_ctx_t *)ctx->priv;
    cx->bp->brdattr ^= BRD_BM_MASK_CONTENT;
    cx->touched = 1;
    ctx->reload = true;
    return 0;
}
#endif

#if !BOF_FILES_ARE_CACHE
static int
bcfg_set_cplog(cmd_ctx_t *ctx)
{
    bconfig_ctx_t *cx = (bconfig_ctx_t *)ctx->priv;
    cx->bp->brdattr ^= BRD_CPLOG;
    cx->touched = 1;
    ctx->reload = true;
    return 0;
}
#endif

static int
bcfg_set_cooldown(cmd_ctx_t *ctx)
{
    bconfig_ctx_t *cx = (bconfig_ctx_t *)ctx->priv;
    char ans[MODLOG_REASON_LEN], yn[3];
    // What bconfig_cmd_select() will record, from bconfig_items[].
    const char *on = "已設為冷靜模式", *off = "未設定";
    bool is_on = (cx->bp->brdattr & BRD_COOLDOWN) != 0;
    ctx->reload = true;
    int y = modlog_form(cx->bp->brdname, "冷靜模式");
    mvprints(y, 0, "冷靜模式: %s => %s", is_on ? on : off, is_on ? off : on);
    if ((y = modlog_police_ask_reason(cx->bp->brdname, y + 2, ans,
                                      sizeof(ans))) < 0)
        return 0;
    bof_modlog_t log;
    bof_modlog_set_change(bof_modlog_init(&log, "修改看板設定"), "冷靜模式",
                      is_on ? on : off, is_on ? off : on);
    y = modlog_police_preview(y, cx->bp->brdname, ans, &log) + 1;
    getdata(y, 0, is_on ? "確定要解除冷靜模式嗎? [y/N]: " :
                          "確定要設定冷靜模式嗎? [y/N]: ",
            yn, sizeof(yn), LCECHO);
    if (yn[0] != 'y')
        return 0;
    cx->bp->brdattr ^= BRD_COOLDOWN;
    strlcpy(cx->reason, ans, sizeof(cx->reason));
    cx->police = true;
    post_policelog(cx->bp->brdname, NULL, "冷靜", ans, (cx->bp->brdattr & BRD_COOLDOWN));
    cx->touched = 1;
    return 0;
}

static int
bcfg_set_over18(cmd_ctx_t *ctx)
{
    bconfig_ctx_t *cx = (bconfig_ctx_t *)ctx->priv;
    ctx->reload = true;
    if (!cuser.over_18)
        vmsg("板主本身未滿 18 歲。");
    else {
        cx->bp->brdattr ^= BRD_OVER18;
        cx->touched = 1;
    }
    return 0;
}

static int
bcfg_set_post_logins(cmd_ctx_t *ctx)
{
    bconfig_ctx_t *cx = (bconfig_ctx_t *)ctx->priv;
    boardheader_t *bp = cx->bp;
    char buf[16] = "";
    ctx->reload = true;
    if (bp->post_limit_logins > 0)
        snprintf(buf, sizeof(buf), "%d", (int)bp->post_limit_logins * 10);
    getdata_str(b_lines - 1, 0,
                STR_LOGINDAYS "下限 (0~2550，以10為單位，0表示無限制)：",
                buf, 6, NUMECHO, buf);
    int temp = atoi(buf);
    if (temp < 0 || temp > 2550) {
        vmsg("輸入數值無效，請使用 0~2550 之間的數字。");
        return 0;
    }
    bp->post_limit_logins = (uint8_t)(temp / 10);
    cx->touched = 1;
    assert(0 <= currbid - 1 && currbid - 1 < MAX_BOARD);
    save_board_header(currbid, bp);
    log_usies("SetBoard", bp->brdname);
    vmsg("已更新發文登入次數限制。");
    return 0;
}

static int
bcfg_set_post_badpost(cmd_ctx_t *ctx)
{
    bconfig_ctx_t *cx = (bconfig_ctx_t *)ctx->priv;
    boardheader_t *bp = cx->bp;
    char buf[16] = "";
    ctx->reload = true;
    if (bp->post_limit_badpost > 0)
        snprintf(buf, sizeof(buf), "%d", 255 - (int)bp->post_limit_badpost);
    else
        strcpy(buf, "255");
    getdata_str(b_lines - 1, 0,
                "退文篇數上限 (0~255，不限制請輸入 255)：",
                buf, 4, NUMECHO, buf);
    int temp = atoi(buf);
    if (temp < 0 || temp > 255) {
        vmsg("輸入數值無效，請使用 0~255 之間的數字。");
        return 0;
    }
    bp->post_limit_badpost = (temp == 255) ? 0 : (uint8_t)(255 - temp);
    cx->touched = 1;
    assert(0 <= currbid - 1 && currbid - 1 < MAX_BOARD);
    save_board_header(currbid, bp);
    log_usies("SetBoard", bp->brdname);
    vmsg("已更新發文退文篇數限制。");
    return 0;
}

static int
bcfg_show_post_perm(cmd_ctx_t *ctx GCC_UNUSED)
{
    char reason[128];
    char buf[256];
    const char *pmsg = postperm_msg(currboard);
    char *rmsg = get_board_restriction_reason(currbid, sizeof(reason), reason);
    if (!pmsg && !rmsg) {
        snprintf(buf, sizeof(buf), "您的登入: %d 次, 退文: %d 篇, 目前具有發文" COMMENT_STR "權限。",
                 (int)cuser.numlogindays, (int)cuser.badpost);
    } else {
        snprintf(buf, sizeof(buf), "您的登入: %d 次, 退文: %d 篇, 無發文" COMMENT_STR "權限 (%s)。",
                 (int)cuser.numlogindays, (int)cuser.badpost, pmsg ? pmsg : rmsg);
    }
    vmsg(buf);
    return 0;
}

static int
bcfg_set_petition_limits(cmd_ctx_t *ctx)
{
    bconfig_ctx_t *cx = (bconfig_ctx_t *)ctx->priv;
    boardheader_t *bp = cx->bp;
    ctx->reload = true;
    editLimits(&bp->petition_limit_logins, &bp->petition_limit_badpost,
               PETITION_LIMITS_NOTICE);
    cx->touched = 1;
    assert(0 <= currbid - 1 && currbid - 1 < MAX_BOARD);
    save_board_header(currbid, bp);
    log_usies("SetBoard", bp->brdname);
    vmsg("已更新預設連署限制。");
    return 0;
}

static int
bcfg_set_muted(cmd_ctx_t *ctx)
{
    ctx->reload = true;
    clear();
    edit_muted_list_for_board(currboard);
    clear();
    return 0;
}

static int
bcfg_set_visible(cmd_ctx_t *ctx)
{
    static const user_list_cfg_t cfg = {
        .title = "看板會員名單",
        .desc_prompt = "看板會員描述：",
        .max_entries = MAX_USERS,
        .allow_wmsg = 1,
        .allow_clean = 1,
        .import_fn = NULL,
    };
    ctx->reload = true;
    clear();
    if (edit_user_list(TEMP_BFILE(currboard, FN_VISABLE), &cfg)) {
        assert(0 <= currbid - 1 && currbid - 1 < MAX_BOARD);
        hbflreload(currbid);
    }
    clear();
    return 0;
}

static int
bcfg_set_poll_voters(cmd_ctx_t *ctx)
{
    static const user_list_cfg_t cfg = {
        .title = "私人投票名單",
        .desc_prompt = "投票者描述：",
        .max_entries = MAX_FRIEND,
        .allow_wmsg = 0,
        .allow_clean = 1,
        .import_fn = NULL,
    };
    ctx->reload = true;
    clear();
    edit_user_list(TEMP_BFILE(currboard, FN_POLL_VOTERS), &cfg);
    clear();
    return 0;
}

#if IS_ENABLED(CONFIG_REPORT_CONTENT)
static const char *
bcfg_get_reports(const bconfig_ctx_t *cx, const BConfigItem *item GCC_UNUSED,
                 char *buf, size_t sz)
{
    int n = board_open_reports(cx->bp->brdname);
    if (n > 0)
        snprintf(buf, sz, ANSI_COLOR(1;31) "[%d 件未處理]" ANSI_RESET, n);
    else
        strlcpy(buf, "[無未處理]", sz);
    return buf;
}

static int
bcfg_set_reports(cmd_ctx_t *ctx)
{
    bconfig_ctx_t *cx = (bconfig_ctx_t *)ctx->priv;
    ctx->reload = true;
    psb_reports(cx->bp->brdname);
    clear();
    return 0;
}
#endif

static int
bcfg_set_poll_maintain(cmd_ctx_t *ctx)
{
    ctx->reload = true;
    clear();
    b_poll_maintain();
    clear();
    return 0;
}

static int
bcfg_set_posttype(cmd_ctx_t *ctx)
{
    ctx->reload = true;
    clear();
    b_posttype();
    clear();
    return 0;
}

static int
bcfg_set_postnote(cmd_ctx_t *ctx)
{
    ctx->reload = true;
    clear();
    b_post_note();
    clear();
    return 0;
}

static int
bcfg_set_notes_edit(cmd_ctx_t *ctx)
{
    ctx->reload = true;
    clear();
    b_notes_edit();
    clear();
    return 0;
}

#define PERM_MODLOG_AUDIT (PERM_BM | PERM_POLICEOP | PERM_BOARDS | PERM_GROUP_OP)

static const char *
bcfg_get_modlog(const bconfig_ctx_t *cx, const BConfigItem *item GCC_UNUSED,
                  char *buf, size_t sz)
{
    if (!cx->readonly)
        strlcpy(buf, "[進入編輯]", sz);
    else if (dashf(TEMP_BFILE(cx->bp->brdname, FN_MODLOG)))
        strlcpy(buf, "[閱讀]", sz);
    else
        strlcpy(buf, "(尚無記錄)", sz);
    return buf;
}

static const char *
bcfg_get_modlog_audit(const bconfig_ctx_t *cx GCC_UNUSED,
                         const BConfigItem *item GCC_UNUSED,
                         char *buf, size_t sz)
{
    strlcpy(buf, psb_check_perm(PERM_MODLOG_AUDIT) ?
            "[唯讀檢視]" : "(限管理人員)", sz);
    return buf;
}

static int
bcfg_view_modlog(cmd_ctx_t *ctx)
{
    ctx->reload = true;
    clear();
    modlog_view(currboard, 0);
    clear();
    return 0;
}

static int
bcfg_view_modlog_audit(cmd_ctx_t *ctx)
{
    if (!psb_check_perm(PERM_MODLOG_AUDIT)) {
        vmsg("僅供管理人員檢視。");
        return 0;
    }
    ctx->reload = true;
    clear();
    modlog_view(currboard, 1);
    clear();
    return 0;
}

static int
bcfg_set_modlog(cmd_ctx_t *ctx)
{
    ctx->reload = true;
    clear();
    modlog_edit(currboard);
    clear();
    return 0;
}

static const BConfigItem bconfig_items[] = {
    { 'l', "看板管理紀錄(自動公告)", NULL, NULL, 0, PERM_BM, bcfg_get_modlog, bcfg_set_modlog, NULL, bcfg_view_modlog },
    { 'b', "中文敘述", NULL, NULL, 0, PERM_BM, bcfg_get_title, bcfg_set_title },
    { 0,   "公開狀態 (是否隱形)", ANSI_COLOR(1;31) "隱形" ANSI_RESET, "公開", BRD_HIDE, PERM_BM, NULL, bcfg_set_hide },
    { 'g', "隱板時進入十大排行榜", ANSI_COLOR(1) "可以" ANSI_RESET, "不可", BRD_BMCOUNT, PERM_BM, NULL, bcfg_set_bmcount },
    { 'e', "非看板會員發文", ANSI_COLOR(1) "不開放" ANSI_RESET, "開放", BRD_RESTRICTEDPOST, PERM_SYSOP, NULL, bcfg_set_restrictedpost },
    { 'y', "回應文章", ANSI_COLOR(1) "不開放" ANSI_RESET, "開放", BRD_NOREPLY, PERM_SYSGROUPOP, NULL, bcfg_set_noreply },
    { 'd', "自刪文章", ANSI_COLOR(1) "不開放" ANSI_RESET, "開放", BRD_NOSELFDELPOST, PERM_SELFDEL, NULL, bcfg_set_noselfdelpost },
#if IS_ENABLED(CONFIG_NEST)
    { 'r', "留言 (X推文)", ANSI_COLOR(1) "不開放" ANSI_RESET, "開放", BRD_NO_COMMENTS, PERM_BM, NULL, bcfg_set_norecommend },
    { 'u', "[留言] 自刪與修改", ANSI_COLOR(1) "不開放" ANSI_RESET, "開放", BRD_COMMENT_READONLY, PERM_BM, NULL, bcfg_set_comment_readonly },
    { 'z', "評分 (%推噓)", ANSI_COLOR(1) "開放" ANSI_RESET, "不開放", BRD_SCORE, PERM_BM, NULL, bcfg_set_score },
    { 's', "[評分] 噓文", NULL, NULL, 0, PERM_BM, bcfg_get_no_downvote, bcfg_set_no_downvote },
#else
    { 'r', "推薦文章 (推文)", ANSI_COLOR(1) "不開放" ANSI_RESET, "開放", BRD_NO_COMMENTS, PERM_BM, NULL, bcfg_set_norecommend },
#if IS_ENABLED(CONFIG_COMMENT_EDIT)
    { 'u', "[推文] 自刪與修改", ANSI_COLOR(1) "不開放" ANSI_RESET, "開放", BRD_COMMENT_READONLY, PERM_BM, NULL, bcfg_set_comment_readonly },
#endif
    { 's', "噓文", NULL, NULL, 0, PERM_BM, bcfg_get_no_downvote, bcfg_set_no_downvote },
    { 'f', "快速連推文章", NULL, NULL, 0, PERM_BM, bcfg_get_fastrecmd, bcfg_set_fastrecmd },
    { 'i', "推文時記錄來源 IP", ANSI_COLOR(1) "自動記錄" ANSI_RESET, "不會記錄", BRD_COMMENT_SHOWIP, PERM_BM, NULL, bcfg_set_commentshowip },
    { 'a', "推文開頭自動對齊", ANSI_COLOR(1) "對齊" ANSI_RESET, "不用對齊", BRD_ALIGNEDCMT, PERM_BM, NULL, bcfg_set_alignedcmt },
#endif
#if !IS_ENABLED(CONFIG_COMMENT_EDIT)
    { 'k', "板主刪除部份違規文字", ANSI_COLOR(1) "可" ANSI_RESET, "無法", BRD_BM_MASK_CONTENT, PERM_SYSGROUPOP, NULL, bcfg_set_mask_content },
#endif
#if !BOF_FILES_ARE_CACHE  // nest.svc keeps every crosspost
    { 'x', "轉錄文章自動記錄", ANSI_COLOR(1) "會 (需發文權限)" ANSI_RESET, "不會", BRD_CPLOG, PERM_BM, NULL, bcfg_set_cplog },
#endif
    { 'j', "冷靜模式", ANSI_COLOR(1;31) "已設為冷靜模式" ANSI_RESET, "未設定", BRD_COOLDOWN, PERM_POLICEOP, NULL, bcfg_set_cooldown },
    { 0,   "未滿十八歲進入", ANSI_COLOR(1) "禁止" ANSI_RESET, "允許", BRD_OVER18, PERM_BM, NULL, bcfg_set_over18 },
    { 0,   "[發文條件] 登入次數", NULL, NULL, 0, PERM_POSTLIMIT, bcfg_get_post_logins, bcfg_set_post_logins },
    { 0,   "[發文條件] 退文篇數", NULL, NULL, 0, PERM_POSTLIMIT, bcfg_get_post_badpost, bcfg_set_post_badpost },
    { 0,   "個人發文" COMMENT_STR "權限", NULL, NULL, 0, 0, bcfg_get_post_perm, bcfg_show_post_perm },
    { 0,   "預設連署限制 (登入/退文)", NULL, NULL, 0, PERM_BM, bcfg_get_petition_limits, bcfg_set_petition_limits },
    // Changes are put in the modlog by edit_muted_list_for_board().
    { 'w', "[名單] 設定禁言名單(水桶)", NULL, NULL, 0, PERM_BM, bcfg_get_edit_entry, bcfg_set_muted },
    { 'v', "[名單] 可見會員名單", NULL, NULL, 0, PERM_BM, bcfg_get_edit_entry, bcfg_set_visible, FN_VISABLE },
    { 'o', "[名單] 投票限制名單", NULL, NULL, 0, PERM_BM, bcfg_get_edit_entry, bcfg_set_poll_voters, FN_POLL_VOTERS },
    // Changes are put in the modlog by poll_maintain().
    { 'm', "[管理] 舉辦與管理投票", NULL, NULL, 0, PERM_BM, bcfg_get_enter_entry, bcfg_set_poll_maintain },
#if IS_ENABLED(CONFIG_REPORT_CONTENT)
    { 't', "[管理] 處理檢舉", NULL, NULL, 0, PERM_BM, bcfg_get_reports, bcfg_set_reports, NULL, bcfg_set_reports },
#endif
    { 'c', "[管理] 文章類別設定", NULL, NULL, 0, PERM_BM, bcfg_get_edit_entry, bcfg_set_posttype, FN_POSTTYPE },
    { 'n', "[管理] 發文注意事項", NULL, NULL, 0, PERM_BM, bcfg_get_edit_entry, bcfg_set_postnote, FN_POST_NOTE },
    { 'p', "[管理] 編輯進板畫面", NULL, NULL, 0, PERM_BM, bcfg_get_edit_entry, bcfg_set_notes_edit, "notes" },
    { 0,   "[紀錄] 看板管理稽核紀錄", NULL, NULL, 0, PERM_MODLOG_AUDIT, bcfg_get_modlog_audit, bcfg_view_modlog_audit, NULL, bcfg_view_modlog_audit },
};

static void
bcfg_get_plain(bconfig_ctx_t *cx, const BConfigItem *item, char *buf, size_t sz)
{
    cx->for_log = true;
    (item->getter ? item->getter : bcfg_get_flag)(cx, item, buf, sz);
    cx->for_log = false;
    strip_control_sequence(buf, buf);
}

typedef struct {
    bool exists;
    ino_t ino;
    off_t size;
    time_t mtime;
} bcfg_fstat_t;

static void
bcfg_stat_file(const char *bname, const char *fn, bcfg_fstat_t *fs)
{
    struct stat st;
    memset(fs, 0, sizeof(*fs));
    if (stat(TEMP_BFILE(bname, fn), &st) != 0)
        return;
    fs->exists = true;
    fs->ino = st.st_ino;
    fs->size = st.st_size;
    fs->mtime = st.st_mtime;
}

// Saves the changes made so far, so what was put in the modlog is
// what the board has even if the connection drops before leaving.
static void
bconfig_commit(bconfig_ctx_t *cx)
{
    assert(0 <= currbid - 1 && currbid - 1 < MAX_BOARD);
    if (!cx->touched) {
        // Others (e.g. the polls) may have changed the board meanwhile.
        get_boardheader(cx->bp, currbid);
        return;
    }
    // The bottom posts are not edited here, keep the latest ones.
    boardheader_t cur;
    if (get_boardheader(&cur, currbid) > 0)
        memcpy(cx->bp->bottom, cur.bottom, sizeof(cx->bp->bottom));
    save_board_header(currbid, cx->bp);
    log_usies("SetBoard", cx->bp->brdname);
    cx->touched = 0;
}

static int
bconfig_cmd_select(cmd_ctx_t *ctx) {
    assert(ctx->curr >= 0 && ctx->curr < (int)ARRAY_SIZE(bconfig_items));
    const BConfigItem *item = &bconfig_items[ctx->curr];
    bconfig_ctx_t *cx = (bconfig_ctx_t *)ctx->priv;
    if (!psb_check_perm(item->perm)) {
        vmsg("您沒有修改此項設定的權限");
        return 0;
    }
    if (!item->setter)
        return 0;
    // Viewers are not settings.
    if (item->viewer)
        return item->setter(ctx);

    char before[SZ_COLS(128)], after[SZ_COLS(128)];
    bcfg_fstat_t fs0, fs1;
    bcfg_get_plain(cx, item, before, sizeof(before));
    if (item->bfile)
        bcfg_stat_file(cx->bp->brdname, item->bfile, &fs0);
    cx->reason[0] = '\0';
    cx->police = false;

    int ret = item->setter(ctx);
    void (*record)(const char *, const char *, const bof_modlog_t *) =
        cx->police ? modlog_police : modlog;
    bof_modlog_t log;

    // Put what was changed in the modlog.
    if (item->bfile) {
        bcfg_stat_file(cx->bp->brdname, item->bfile, &fs1);
        if (fs0.exists != fs1.exists ||
            (fs1.exists && (fs0.ino != fs1.ino || fs0.size != fs1.size ||
                            fs0.mtime != fs1.mtime))) {
            bof_modlog_init(&log, fs1.exists ? "編輯看板設定" : "刪除看板設定");
            bof_modlog_set_field(&log, "項目", "%s", item->desc);
            record(cx->bp->brdname, cx->reason, &log);
        }
    } else {
        bcfg_get_plain(cx, item, after, sizeof(after));
        if (strcmp(before, after) != 0) {
            bof_modlog_set_change(bof_modlog_init(&log, "修改看板設定"), item->desc,
                              before, after);
            record(cx->bp->brdname, cx->reason, &log);
        }
    }
    bconfig_commit(cx);
    return ret;
}

static int
bconfig_cmd_view(cmd_ctx_t *ctx) {
    assert(ctx->curr >= 0 && ctx->curr < (int)ARRAY_SIZE(bconfig_items));
    const BConfigItem *item = &bconfig_items[ctx->curr];
    if (item->viewer)
        return item->viewer(ctx);
    return 0;
}

static int
bconfig_cmd_view_modlog(cmd_ctx_t *ctx) {
    for (size_t i = 0; i < ARRAY_SIZE(bconfig_items); i++) {
        if (bconfig_items[i].viewer == bcfg_view_modlog) {
            ctx->curr = (int)i;
            ctx->redraw = true;
            break;
        }
    }
    return bcfg_view_modlog(ctx);
}

static int
bconfig_find_item_by_key(int key) {
    if (key <= 0)
        return -1;
    int k_lower = (key >= 'A' && key <= 'Z') ? (key - 'A' + 'a') : key;
    for (size_t i = 0; i < ARRAY_SIZE(bconfig_items); i++) {
        int item_k = bconfig_items[i].hotkey;
        int item_k_lower = (item_k >= 'A' && item_k <= 'Z') ? (item_k - 'A' + 'a') : item_k;
        if (item_k && item_k_lower == k_lower)
            return (int)i;
    }
    return -1;
}

static int
bconfig_cmd_hotkey(cmd_ctx_t *ctx) {
    int idx = bconfig_find_item_by_key(ctx->key);
    if (idx >= 0) {
        ctx->curr = idx;
        ctx->redraw = true;
        return bconfig_cmd_select(ctx);
    }
    return 0;
}

// Right only enters the lists and management pages, like entering a board;
// it does not change settings, which takes Enter or the hotkey. Space
// pages down as in other lists.
static int
bconfig_cmd_enter(cmd_ctx_t *ctx) {
    assert(ctx->curr >= 0 && ctx->curr < (int)ARRAY_SIZE(bconfig_items));
    const BConfigItem *item = &bconfig_items[ctx->curr];
    if (item->viewer || item->getter == bcfg_get_edit_entry ||
        item->getter == bcfg_get_enter_entry)
        return bconfig_cmd_select(ctx);
    return 0;
}

static const cmd_t bconfig_edit_cmds[];
static const cmd_t bconfig_readonly_cmds[];

// Hotkeys take either case, as they did before b_config used cmd_t. The
// commands are lowercase, so an uppercase key is turned into the lowercase
// one if that is a command here; other uppercase keys (e.g. P, N, Q) keep
// their meaning.
static int
bconfig_on_key(PSB_CTX *psb) {
    int key = psb->cmd.key;
    if (key < 'A' || key > 'Z')
        return PSB_NA;
    int lower = key - 'A' + 'a';
    for (const cmd_t *c = psb->cmds; c->key || c->func; c++) {
        if (c->key == lower && psb_check_perm(c->permission)) {
            psb->cmd.key = lower;
            break;
        }
    }
    return PSB_NA;
}

static int
bconfig_cmd_toggle_edit(cmd_ctx_t *ctx) {
    bconfig_ctx_t *cx = (bconfig_ctx_t *)ctx->priv;
    PSB_CTX *psb = cx->psb;
    cx->readonly = !cx->readonly;
    if (cx->readonly) {
        psb->cmds = bconfig_readonly_cmds;
        ctx->caption = "看板設定(唯讀)";
    } else {
        psb->cmds = bconfig_edit_cmds;
        ctx->caption = "看板設定(編輯)";
    }
    psb->cached_cols = 0;
    ctx->redraw = true;
    return 0;
}

static const cmd_t bconfig_readonly_cmds[] = {
    { Ctrl('P'), "開啟編輯", "開啟看板設定修改與管理模式", bconfig_cmd_toggle_edit, PERM_BM | PERM_POLICEOP, CMD_PRIO_MAX },
    { 'l', "管理紀錄", "閱讀看板管理紀錄", bconfig_cmd_view_modlog, 0, CMD_PRIO_HIGH },
    { KEY_ENTER, NULL, "閱讀選取的公告或記錄", bconfig_cmd_view, 0, CMD_PRIO_NONE, true },
    { KEY_RIGHT, NULL, NULL, bconfig_cmd_view, 0, CMD_PRIO_NONE, true },
    { 0, NULL, NULL, NULL, 0, CMD_PRIO_NONE }
};

static const cmd_t bconfig_edit_cmds[] = {
    { KEY_ENTER, "切換/執行", "切換選取的設定值或進入管理功能", bconfig_cmd_select, 0, CMD_PRIO_MAX, true },
    { KEY_RIGHT, NULL, NULL, bconfig_cmd_enter, 0, CMD_PRIO_NONE, true },
    { Ctrl('P'), NULL, "切換回唯讀檢視模式", bconfig_cmd_toggle_edit, 0, CMD_PRIO_NONE },
    { 'w', "禁言名單", "設定看板禁言名單(水桶)", bconfig_cmd_hotkey, PERM_BM, CMD_PRIO_HIGH, true },
    { 'v', "可見名單", "編輯看板可見會員名單", bconfig_cmd_hotkey, PERM_BM, CMD_PRIO_NORM, true },
    { 'm', "舉辦投票", "舉辦或管理看板投票", bconfig_cmd_hotkey, PERM_BM, CMD_PRIO_NORM, true },
    { 'c', "文章類別", "設定看板文章類別", bconfig_cmd_hotkey, PERM_BM, CMD_PRIO_NORM, true },
    { 'o', NULL, "編輯投票限制名單", bconfig_cmd_hotkey, PERM_BM, CMD_PRIO_NONE, true },
    { 'b', NULL, "修改看板中文敘述", bconfig_cmd_hotkey, PERM_BM, CMD_PRIO_NONE, true },
    { 'g', NULL, "切換隱板是否進入十大排行榜", bconfig_cmd_hotkey, PERM_BM, CMD_PRIO_NONE, true },
    { 'e', NULL, "切換非看板會員發文限制", bconfig_cmd_hotkey, PERM_SYSOP, CMD_PRIO_NONE, true },
    { 'y', NULL, "切換是否開放回應文章", bconfig_cmd_hotkey, PERM_SYSGROUPOP, CMD_PRIO_NONE, true },
    { 'd', NULL, "切換是否開放自刪文章", bconfig_cmd_hotkey, PERM_SELFDEL, CMD_PRIO_NONE, true },
#if IS_ENABLED(CONFIG_RATING)
    { 'z', NULL, "切換是否開放評分", bconfig_cmd_hotkey, PERM_BM, CMD_PRIO_NONE, true },
#endif
    { 'r', NULL, "切換是否開放" COMMENT_STR, bconfig_cmd_hotkey, PERM_BM, CMD_PRIO_NONE, true },
#if IS_ENABLED(CONFIG_COMMENT_EDIT)
    { 'u', NULL, "切換" COMMENT_STR "是否開放自刪與修改", bconfig_cmd_hotkey, PERM_BM, CMD_PRIO_NONE, true },
#endif
    { 's', NULL, "切換是否開放噓文", bconfig_cmd_hotkey, PERM_BM, CMD_PRIO_NONE, true },
#if IS_ENABLED(CONFIG_RATING)
    { 'i', NULL, "切換留言預設是否顯示 IP", bconfig_cmd_hotkey, PERM_BM, CMD_PRIO_NONE, true },
#else
    { 'f', NULL, "設定快速連推間隔限制", bconfig_cmd_hotkey, PERM_BM, CMD_PRIO_NONE, true },
    { 'i', NULL, "切換推文是否記錄來源 IP", bconfig_cmd_hotkey, PERM_BM, CMD_PRIO_NONE, true },
    { 'a', NULL, "切換推文開頭是否自動對齊", bconfig_cmd_hotkey, PERM_BM, CMD_PRIO_NONE, true },
#endif
#if !IS_ENABLED(CONFIG_COMMENT_EDIT)
    { 'k', NULL, "切換板主刪除部份違規文字", bconfig_cmd_hotkey, PERM_SYSGROUPOP, CMD_PRIO_NONE, true },
#endif
    { 'x', NULL, "切換轉錄文章是否自動記錄", bconfig_cmd_hotkey, PERM_BM, CMD_PRIO_NONE, true },
    { 'j', NULL, "切換冷靜模式", bconfig_cmd_hotkey, PERM_POLICEOP, CMD_PRIO_NONE, true },
    { 'p', NULL, "編輯進板畫面", bconfig_cmd_hotkey, PERM_BM, CMD_PRIO_NONE, true },
    { 'n', NULL, "編輯發文注意事項", bconfig_cmd_hotkey, PERM_BM, CMD_PRIO_NONE, true },
    { 'l', "管理紀錄", "編輯管理紀錄", bconfig_cmd_hotkey, PERM_BM, CMD_PRIO_NORM, true },
    { 0, NULL, NULL, NULL, 0, CMD_PRIO_NONE }
};

static int
bconfig_col_measurer(int i, int col, PSB_CTX *ctx) {
    if (i < 0)
        return 0;
    bconfig_ctx_t *cx = (bconfig_ctx_t *)ctx->cmd.priv;
    const BConfigItem *item = &bconfig_items[i];
    if (col == 0)
        return stream_width(item->desc);
    if (col == 1) {
        char val[128];
        bcfg_getter(cx, item, val, sizeof(val));
        return stream_width(val);
    }
    return 0;
}

static int
bconfig_header(PSB_CTX *ctx) {
    bconfig_ctx_t *cx = (bconfig_ctx_t *)ctx->cmd.priv;
    boardheader_t *bp = cx->bp;
    char mode_buf[80];
    const char *mode;

    if (cx->readonly) {
        mode = cx->can_edit ? "[唯讀模式 (按 Ctrl-P 編輯)]" : "[唯讀檢視]";
    } else {
        char perms[64] = "";
        if (HasUserPerm(PERM_SYSOP))
            strlcat(perms, " 站長", sizeof(perms));
        else if (HasUserPerm(PERM_BOARDS))
            strlcat(perms, " 看板總管", sizeof(perms));

        if (CBRD_IS_GROUP_LEAD())
            strlcat(perms, " 群組長", sizeof(perms));
        if (CBRD_IS_GROUP_OP())
            strlcat(perms, " 小組長", sizeof(perms));
        if (CBRD_IS_BM())
            strlcat(perms, " 板主", sizeof(perms));

        if (HasUserPerm(PERM_POLICEOP))
            strlcat(perms, " 警察", sizeof(perms));

        snprintf(mode_buf, sizeof(mode_buf), "[管理權限:%s]", perms[0] ? perms : " 無");
        mode = mode_buf;
    }

    vs_draw_hdr2("看板設定與管理", mode);

    char bm_buf[BOARD_MODERATORS_FORMAT_SIZE];
    board_format_moderators(bp, bm_buf, sizeof(bm_buf));
    prints("名稱: " ANSI_COLOR(1;33) "%s" ANSI_RESET
           "  板主: ", bp->brdname);
    if (bm_buf[0] && bp->moderator_notes[0]) {
        prints(ANSI_COLOR(1;36) "%s" ANSI_RESET " " ANSI_COLOR(1;32) "%s" ANSI_RESET "\n",
               bm_buf, bp->moderator_notes);
    } else if (bm_buf[0]) {
        prints(ANSI_COLOR(1;36) "%s" ANSI_RESET "\n", bm_buf);
    } else if (bp->moderator_notes[0]) {
        prints(ANSI_COLOR(1;32) "%s" ANSI_RESET "\n", bp->moderator_notes);
    } else {
        prints("(無)\n");
    }
    return 0;
}

static int
bconfig_renderer(int i, PSB_CTX *ctx) {
    bconfig_ctx_t *cx = (bconfig_ctx_t *)ctx->cmd.priv;
    int w0 = ctx->col_widths[0];
    int w1 = ctx->col_widths[1];
    const BConfigItem *item = &bconfig_items[i];
    char val[SZ_COLS(128)];
    bcfg_getter(cx, item, val, sizeof(val));
    if (w1 > 0) {
        val[stream_col_offset(w1, val, NULL)] = 0;
    }
    int pad0 = w0 - stream_width(item->desc);
    char key = 0;
    if (!cx->readonly && psb_check_perm(item->perm)) {
        key = item->hotkey;
    }
    char key_buf[32];
    if (key) {
        snprintf(key_buf, sizeof(key_buf), "(" ANSI_COLOR(1;33) "%c" ANSI_RESET ")", key);
    } else {
        strcpy(key_buf, "   ");
    }
    prints("  " ANSI_COLOR(1;36) "%2d" ANSI_RESET ". %s%s%*s  %s" ANSI_RESET "\n",
           i + 1, key_buf, item->desc, pad0 > 0 ? pad0 : 0, "", val);
    return 0;
}

int
b_config(void)
{
    boardheader_t bh;
    if (get_boardheader(&bh, currbid) <= 0)
        return FULLUPDATE;
    boardheader_t *bp = &bh;
    bool can_edit = psb_check_perm(PERM_BM | PERM_POLICEOP);

    bconfig_ctx_t cx = {
        .bp = bp,
        .touched = 0,
        .readonly = true,
        .can_edit = can_edit,
    };

    PSB_CTX ctx = {
        .cmd = {
            .curr = 0,
            .total = ARRAY_SIZE(bconfig_items),
            .priv = &cx,
            .caption = can_edit ? "看板設定" : "看板資訊",
        },
        .wrap = true,
        .header_lines = 2,
        .footer_lines = 1,
        .allow_pbs_version_message = 0,
        .cols = 2,
        .col_paddings = 10,
        .col_measurer = bconfig_col_measurer,
        .header = bconfig_header,
        .renderer = bconfig_renderer,
        .cmds = bconfig_readonly_cmds,
        .on_key = bconfig_on_key,
    };
    cx.psb = &ctx;

    psb_main(&ctx);

    if (cx.touched) {
        assert(0 <= currbid - 1 && currbid - 1 < MAX_BOARD);
        save_board_header(currbid, bp);
        log_usies("SetBoard", bp->brdname);
    }

    return FULLUPDATE;
}

int
b_quick_acl(int ent GCC_UNUSED, fileheader_t *fhdr GCC_UNUSED,
            const char *direct GCC_UNUSED)
{
    const boardheader_t *bp = getbcache(currbid);
    if (!bp)
        return FULLUPDATE;

    if (!CBRD_IS_BM() && !HasUserPerm(PERM_SYSOP))
        return FULLUPDATE;

    char uid[IDLEN+2];
    strncpy(uid, fhdr->owner, sizeof(uid));
#ifdef STR_SAFEDEL_TITLE
    // Deleted "(本文已被刪除) [author]" or removed "(本文已被移除) <author>"
    // (older mbbsd wrote STR_SAFEDEL_TITLE for both).
    const char *safedel_prefix =
        strncmp(fhdr->title, STR_SAFEDEL_TITLE,
                strlen(STR_SAFEDEL_TITLE)) == 0 ? STR_SAFEDEL_TITLE :
        strncmp(fhdr->title, STR_SAFEREMOVE_TITLE,
                strlen(STR_SAFEREMOVE_TITLE)) == 0 ? STR_SAFEREMOVE_TITLE :
        NULL;
    if (fhdr->filename[0] == '.' && safedel_prefix) {
        char *ps = &fhdr->title[strlen(safedel_prefix)];
        if (ps[0] == ' ' && (ps[1] == '[' || ps[1] == '<')) {
            char close = (ps[1] == '[') ? ']' : '>';
            ps += 2;
            char *pe = strchr(ps, close);
            if (pe) {
                size_t len = pe - ps;
                if (len >= sizeof(uid))
                    len = 0; // Too long to be a user ID.
                memcpy(uid, ps, len);
                uid[len] = '\0';
            }
        }
    }
#endif // STR_SAFEDEL_TITLE
    if (!uid[0] || !is_validuserid(uid) || !searchuser(uid, uid)) {
        vmsg("該使用者帳號不存在");
        return FULLUPDATE;
    }

    edit_user_acl_for_board(uid, bp->brdname);

    return FULLUPDATE;
}

static int
check_newpost(boardstat_t * ptr)
{				/* Ptt 改 */
    time4_t         ftime;

    ptr->myattr &= ~NBRD_UNREAD;
    if (B_BH(ptr)->brdattr & (BRD_GROUPBOARD | BRD_SYMBOLIC) ||
	    ptr->myattr & (NBRD_LINE | NBRD_FOLDER))
	return 0;

    if (B_TOTAL(ptr) == 0) {
        setbtotal(ptr->bid);
        setbottomtotal(ptr->bid);
    }
    if (B_TOTAL(ptr) == 0)
	return 0;

    // Note: 以前這裡有 if(ftime > now [+10]) 就重設 ftime 的 code;
    // 但實際的狀況是那樣產生的 lastposttime 會與看板內的文章不同，
    // 造成未讀符號永遠不會消失。 又，在這邊的 now 其實是非同步的，
    // 所以若有人在進入這裡面卡很久(ex, system overload)那就會非常容易
    // 變成 ftime > now.
    ftime = time_to_time4(B_LASTPOSTTIME(ptr));

    if (brc_unread_time(ptr->bid, ftime, 0))
	ptr->myattr |= NBRD_UNREAD;

    return 1;
}

static boardstat_t *
addnewbrdstat(int n, int state)
{
    boardstat_t    *ptr;

    // ptt 2 local modification
    // XXX maybe some developer discovered signed short issue?
    assert(n != -32769);

    assert(0<=n && n<MAX_BOARD);
    assert(0<=brdnum && brdnum<nbrdsize);
    ptr = &nbrd[brdnum++];
    //boardheader_t  *bptr = &bcache[n];
    //ptr->total = &(SHM->total[n]);
    //ptr->lastposttime = &(SHM->lastposttime[n]);

    ptr->bid = n + 1;
    ptr->myattr = state;
    if ((B_BH(ptr)->brdattr & BRD_HIDE) && state == NBRD_BOARD)
	B_BH(ptr)->brdattr |= BRD_POSTMASK;
    if (!IS_LISTING_FAV())
	ptr->myattr &= ~NBRD_FAV;
    check_newpost(ptr);
    return ptr;
}

/* Whether a board list row is a board. In My Favorites, folder and line rows
 * hold the folder or line id where board rows hold the bid. */
static int
brdstat_is_board(const boardstat_t *ptr)
{
    return !(ptr->myattr & (NBRD_LINE | NBRD_FOLDER));
}

/* The bid a link leads to, or 0 when its target is gone. Deleting the target
 * empties its slot, and a new link can take the slot. */
static int
link_target_bid(const boardheader_t *link)
{
    int bid = link->link_target;
    const boardheader_t *bh;

    if (bid < 1 || bid > MAX_BOARD)
        return 0;
    bh = getbcache(bid);
    if (!bh->brdname[0] || (bh->brdattr & BRD_SYMBOLIC))
        return 0;
    return bid;
}


static int groupop_unlimited(void);
static int group_modes_covering(int bid);

static void
load_boards(char *key)
{
    const char     *storage_key = (key && key[0]) ? TEMP_MB_TO_STORAGE(key) : "";
    int             type = (HasUserFlag(UF_BRDSORT)) ? 1 : 0;
    int             i;
    int             state;

    // override type in class root, because usually we don't need to sort
    // class root; and there may be out-of-sync in that mode.
    if (IN_CLASSROOT())
	type = 1;

    brdnum = 0;
    nbrd_placeholder = 0;
    if (nbrd) {
        free(nbrd);
	nbrdsize = 0;
	nbrd = NULL;
    }
    if (!IN_CLASS()) {
	if(IS_LISTING_FAV()){
            fav_t   *fav = get_current_fav();
            int     nfav;

	    // XXX TODO 很多人死在這裡，但我不確定他們是 fav 臨時壞掉還是該永久修正
	    // workaround 應該是 nfav = fav ? get_data_number(fav) : 0;
            if (!get_current_fav()) {
                vmsgf("我的最愛系統錯誤，請到" BN_BUGREPORT "報告您之前進行了哪些動作，謝謝");
                refresh();
                assert(get_current_fav());
                exit(-1);
            }

            // Boards may be deleted while the user is online.
            fav_remove_deleted_boards();
            nfav = get_data_number(fav);
	    if( nfav == 0 ) {
		nbrdsize = 1;
		nbrd = (boardstat_t *)malloc(sizeof(boardstat_t) * 1);
		addnewbrdstat(0, 0); // dummy
		nbrd_placeholder = 1;
    		return;
	    }
	    nbrdsize = nfav;
	    nbrd = (boardstat_t *)malloc(sizeof(boardstat_t) * nfav);
            for( i = 0 ; i < fav->DataTail; ++i ){
		int state;
		if (!(fav->favh[i].attr & FAVH_FAV))
		    continue;

		if ( !key[0] ){
		    if (get_item_type(&fav->favh[i]) == FAVT_LINE )
			state = NBRD_LINE;
		    else if (get_item_type(&fav->favh[i]) == FAVT_FOLDER )
			state = NBRD_FOLDER;
		    else {
			state = NBRD_BOARD;
			if (is_set_attr(&fav->favh[i], FAVH_UNREAD))
			    state |= NBRD_UNREAD;
		    }
		} else {
		    if (get_item_type(&fav->favh[i]) == FAVT_LINE )
			continue;
		    else if (get_item_type(&fav->favh[i]) == FAVT_FOLDER ){
			if( strcasestr(
			    get_folder_title(fav_getid(&fav->favh[i])),
			    key)
			)
			    state = NBRD_FOLDER;
			else
			    continue;
		    }else{
			boardheader_t *bptr = getbcache(fav_getid(&fav->favh[i]));
			if (strcasestr(bptr->desc, storage_key) || strcasestr(bptr->bclass, storage_key))
			    state = NBRD_BOARD;
			else
			    continue;
			if (is_set_attr(&fav->favh[i], FAVH_UNREAD))
			    state |= NBRD_UNREAD;
		    }
		}

		if (is_set_attr(&fav->favh[i], FAVH_TAG))
		    state |= NBRD_TAG;
		if (is_set_attr(&fav->favh[i], FAVH_ADM_TAG))
		    state |= NBRD_TAG;
		// 有些人 某些 bid < 0 Orzz // ptt2 local modification
		if (fav_getid(&fav->favh[i]) < 1)
		    continue;
		addnewbrdstat(fav_getid(&fav->favh[i]) - 1, NBRD_FAV | state);
	    }
	}
	else if(IN_HOTBOARD()){
	    int nhot = SHM->hotboards.num;

	    nbrdsize = nhot > 0 ? nhot : 1; // room for the placeholder
	    nbrd = (boardstat_t *)malloc(sizeof(boardstat_t) * nbrdsize);
	    for( i = 0 ; i < nhot; ++i ) {
		int bidx = SHM->hotboards.bids[i];
		if(bidx < 0 || bidx >= MAX_BOARD)
		    continue;
		if (TITLE_MATCH(&bcache[bidx], storage_key))
		    continue;
		addnewbrdstat(bidx, HasBoardPerm(&bcache[bidx]));
	    }
	    // Every hot board can be skipped, when SHM is read while the hot
	    // boards are rewritten.
	    if (brdnum == 0) {
		addnewbrdstat(0, 0); // dummy
		nbrd_placeholder = 1;
	    }
	}
	else { // general case
	    nbrdsize = num_boards();
	    assert(0<nbrdsize && nbrdsize<=MAX_BOARD);
	    nbrd = (boardstat_t *) malloc(sizeof(boardstat_t) * nbrdsize);
	    for (i = 0; i < nbrdsize; i++) {
		int n = SHM->bsorted[type][i];
		boardheader_t *bptr;
		if (n < 0)
		    continue;
		bptr = &bcache[n];
		if (bptr == NULL)
		    continue;
		if (!bptr->brdname[0] ||
		    (bptr->brdattr & (BRD_GROUPBOARD | BRD_SYMBOLIC)) ||
		    !((state = HasBoardPerm(bptr)) || CBRD_IS_GROUP_OP()) ||
		    TITLE_MATCH(bptr, storage_key))
		    continue;
		addnewbrdstat(n, state);
	    }
	}
    } else { /* load boards of a subclass */
	boardheader_t  *bptr;
	int bid, n, *kids;

	assert(0<=class_bid-1 && class_bid-1<MAX_BOARD);
	// The list's modes can be out of date: see list_groupop_now(). Its
	// group can even be gone, its slot now holding a board or link, and
	// group_modes_covering() would go by the group that one is in.
	// Sysops and board admins are not limited.
	int list_modes = (groupop_unlimited() || group_exists(class_bid)) ?
	    group_modes_covering(class_bid) : 0;
	int list_op = list_modes & MODE_GROUP_OP;
	int list_lead = list_modes & MODE_GROUP_LEAD;

	n = board_children(class_bid, type, NULL, 0);
	kids = (int *)malloc(sizeof(int) * (n + 1));
	// The group may have changed in between: never more than n.
	int got = board_children(class_bid, type, kids, n);
	if (got < n)
	    n = got;
	nbrdsize = n + 1;
	nbrd = (boardstat_t *) malloc(nbrdsize * sizeof(boardstat_t));
	for (i = 0; i < n; i++) {
	    bid = kids[i];
	    assert(0<=bid-1 && bid-1<MAX_BOARD);
            bptr = getbcache(bid);
	    state = HasBoardPerm(bptr);
	    if ( !(state || list_op) || TITLE_MATCH(bptr, storage_key) )
		continue;

	    // A link is listed as its target to those who do not lead.
	    int shown = bid;
	    if (bptr->brdattr & BRD_SYMBOLIC) {
		/* Only SYSOP/GroupLead knows a board is a link or not. */
		if (list_lead)
		    state |= NBRD_SYMBOLIC;
		else {
		    shown = link_target_bid(bptr);
		    if (!shown) {
			vmsg("連結已損毀，請至 SYSOP 回報此問題。");
			continue;
		    }
		}
	    }
	    assert(0<=shown-1 && shown-1<MAX_BOARD);
	    addnewbrdstat(shown-1, state);
	}
	free(kids);
    }
}

/* The number of rows in nbrd, not counting the placeholder row. */
static int
brdlist_rows(void)
{
    return nbrd_placeholder ? 0 : brdnum;
}

static int
search_board(const char *bname)
{
    int num = 0;
    assert(brdnum <= nbrdsize);

    for (num = 0; num < brdlist_rows(); num++) {
	boardstat_t *bptr = &nbrd[num];
	if (IS_LISTING_FAV() && !(bptr->myattr & NBRD_BOARD))
	    continue;
	if (!strcasecmp(B_BH(bptr)->brdname, bname))
	    return num;
    }
    return -1;
}

static int
search_local_board(void)
{
    char            genbuf[BRDNAME_SIZE];
    struct Vector   namelist;

    move(0, 0);
    clrtoeol();
    move(1, 0);
    clrtoeol();
    move(0, 0);

    Vector_init(&namelist, BRDNAME_SIZE);
    assert(brdnum <= nbrdsize);
    Vector_resize(&namelist, brdlist_rows());
    for (int num = 0; num < brdlist_rows(); num++) {
        boardstat_t *bptr = &nbrd[num];
        if (brdstat_is_board(bptr) &&
            (HasBoardPerm(B_BH(bptr)) || CBRD_IS_GROUP_OP()))
            Vector_add(&namelist, B_BH(bptr)->brdname);
    }
    namecomplete2(&namelist, ANSI_REVERSE "【 搜尋所在位置看板 】"
	    ANSI_RESET "\n請輸入看板名稱(空白自動搜尋): ", genbuf);
    Vector_delete(&namelist);

    if (!*genbuf)
        return -1;

    return search_board(genbuf);
}

static int
unread_position(char *dirfile, boardstat_t * ptr)
{
    fileheader_t    fh;
    char            fname[FNSIZE + 1] = "";  /* read() leaves the NUL */
    register int    num, fd, step, total;

    total = B_TOTAL(ptr);
    num = total > 0 ? total + 1 : 1;
    if (total > 0 && (ptr->myattr & NBRD_UNREAD) && (fd = open(dirfile, O_RDWR)) > 0) {
	if (!brc_initial_board(B_BH(ptr)->brdname)) {
	    num = 1;
	} else {
	    posix_fadvise(fd, 0, 0, POSIX_FADV_SEQUENTIAL);
	    num = total - 1;
	    step = 4;
	    while (num > 0) {
		lseek(fd, (off_t) (num * sizeof(fh)), SEEK_SET);
		if (read(fd, fname, FNSIZE) <= 0 ||
		    !brc_unread(ptr->bid, fname, 0))
		    break;
		num -= step;
		if (step < 32)
		    step += step >> 1;
	    }
	    if (num < 0)
		num = 0;
	    while (num < total) {
		lseek(fd, (off_t) (num * sizeof(fh)), SEEK_SET);
		if (read(fd, fname, FNSIZE) <= 0 ||
		    brc_unread(ptr->bid, fname, 0))
		    break;
		num++;
	    }
	}
	close(fd);
    }
    if (num < 0)
	num = 0;
    return num;
}

static char
get_fav_type(boardstat_t *ptr)
{
    if (ptr->myattr & NBRD_FOLDER)
	return FAVT_FOLDER;
    else if (ptr->myattr & NBRD_BOARD)
	return FAVT_BOARD;
    else if (ptr->myattr & NBRD_LINE)
	return FAVT_LINE;
    return 0;
}

static const cmd_t myfav_cmds[];
static const cmd_t board_fav_cmds[];
static const cmd_t board_admin_cmds[];
static const cmd_t boardlist_cmds[];

static const char *
brdlist_caption(void)
{
    if (IN_CLASSROOT())
        return "分類看板";
    if (IN_FAVORITE())
        return "我的最愛";
    return "看板列表";
}

static void
brdlist_foot(void)
{
    const cmd_layer_t layers[] = {
        { IS_LISTING_FAV() ? myfav_cmds : board_fav_cmds, NULL },
        { board_admin_cmds, NULL },
        { boardlist_cmds,   NULL },
        { bbs_global_cmds,  NULL },
        { NULL, NULL }
    };
    vs_cmd_bar(IN_CLASSROOT() ? VS_FOOTER : (VS_SUB_HEADER | VS_FOOTER),
               brdlist_caption(), layers);
}

static const char *
make_class_color(const char *name)
{
    /* 0;34 is too dark */
    uint32_t val = 0;
    for (int i = 0; i < 4 && name[i]; i++)
        val += (uint8_t)name[i];
    uint32_t index = val & 0x07;
    const char *colorset[8] = {"", ANSI_COLOR(32),
	ANSI_COLOR(33), ANSI_COLOR(36), ANSI_COLOR(1;34),
	ANSI_COLOR(1), ANSI_COLOR(1;32), ANSI_COLOR(1;33)};

    return colorset[index];
}

// The foreground color digit ('1'..'7', for ESC "[1;3%cm") of a count
// shown as 爆, with tiers at 1, 2, 5, 10, 30, 60 and 100 times base
// (1000 for board users). 0 below base.
static char
hot_count_color(int n, int base)
{
    if (n >= base * 100) return '5'; /* Purple */
    if (n >= base * 60)  return '3'; /* Yellow */
    if (n >= base * 30)  return '2'; /* Green */
    if (n >= base * 10)  return '6'; /* Cyan */
    if (n >= base * 5)   return '4'; /* Blue */
    if (n >= base * 2)   return '1'; /* Red */
    if (n >= base)       return '7'; /* White */
    return 0;
}

#define HILIGHT_COLOR	ANSI_COLOR(1;36)
#define HILIGHT_COLOR2	ANSI_COLOR(36)

typedef struct {
    int  *num;
    int  *newflag;
    char *keyword;
    size_t keyword_sz;
    cmd_layer_t *layers;
} boardlist_ctx_t;

// Kept const to stay in .rodata / .data.rel.ro and avoid dirtying .data RSS.
static const VCOL brdlist_coldefs[] = {
    {"", 1, 1, 100},
    {"  編號   ", 9, 9, 20},
    {"看  板       ", 13, 13, 100},
    {"類別   ", 7, 7, 75},
    {"中   文   敘   述", 34, BTLEN + 1, 90},
    {"人氣 ", 3, 3, 80},
    {"板   主", 12, 0, 70},
    {0},
};
static const VCOL brdlist_coldefs_unread[] = {
    {"", 1, 1, 100},
    {"  總數   ", 9, 9, 20},
    {"看  板       ", 13, 13, 100},
    {"類別   ", 7, 7, 75},
    {"中   文   敘   述", 34, BTLEN + 1, 90},
    {"人氣 ", 3, 3, 80},
    {"板   主", 12, 0, 70},
    {0},
};
#define BRDLIST_COLS (ARRAY_SIZE(brdlist_coldefs) - 1)

static int
brdlist_header(PSB_CTX *ctx)
{
    boardlist_ctx_t *cx = (boardlist_ctx_t *)ctx->cmd.priv;
    int newflag = *cx->newflag;
    if (unlikely(IN_CLASSROOT())) {
	currstat = CLASS;
	redraw_title("分類看板", BBSNAME);
	move(1, 0);
	// TODO move ascii art to adbanner?
	outs(
	    "                                                              "
	    "◣  ╭—" ANSI_COLOR(33) "●\n"
	    "                                                    ╬—  " ANSI_RESET " "
	    "◢█" ANSI_COLOR(47) "⊙" ANSI_COLOR(40) "██◣╤\n"
	    "  " ANSI_COLOR(44) "   ︿︿︿︿︿︿︿︿                               "
	    ANSI_COLOR(33) "║" ANSI_RESET ANSI_COLOR(44) " ◣◢███▼▼▼║ " ANSI_RESET "\n"
	    "  " ANSI_COLOR(44) "                                                  "
	    ANSI_COLOR(33) "  " ANSI_RESET ANSI_COLOR(44) " ◤◥███▲▲▲ ║" ANSI_RESET "\n"
	    "                                  ︿︿︿︿︿︿︿︿    " ANSI_COLOR(33)
	    "│" ANSI_RESET "   ◥████◤ ║\n"
	    "                                                      " ANSI_COLOR(33) "╫"
	    "——" ANSI_RESET "  ◤      —＋" ANSI_RESET);
    } else {
	redraw_title("看板列表", BBSNAME);
	ctx->vcols = newflag ? brdlist_coldefs_unread : brdlist_coldefs;
    }
    return 0;
}

static int
brdlist_footer(PSB_CTX *ctx GCC_UNUSED)
{
    brdlist_foot();
    return 0;
}

static int
brdlist_empty_renderer(PSB_CTX *ctx GCC_UNUSED)
{
    if (IS_LISTING_FAV()) {
	if (!HasFavEditPerm()) {
	    mvouts(3, 10,
		"--- 註冊的使用者才能新增看板喔 (可按 s 手動選取) ---");
	} else {
	    mvouts(3, 10,
		"--- 空目錄，請按 a 新增或用 y 列出全部看板後按 z 增刪 ---");
	}
    } else {
        mvouts(3, 10,
            "--- 本目錄目前尚無看板 ---");
    }
    return 0;
}

static int
brdlist_separator(int newflag, int head, boardstat_t *ptr) {
    if (!newflag)
        prints("%7d %c ", head, ptr->myattr & NBRD_TAG ? 'D' : ' ');
    else
        prints("%7s   ", "");

    if (!(ptr->myattr & NBRD_FAV))
        outs(ANSI_COLOR(1;30));

    outs("------------"
         "      "
         // "------"
         "------------------------------------------"
         ANSI_RESET);
    clrtoeol();
    return 0;
}

static int
brdlist_folder(int newflag, int head, boardstat_t *ptr) {
    const char *title = get_folder_title(ptr->bid);
    fav_type_t *folder = getfolder(ptr->bid);
    fav_t *fp = folder ? get_fav_folder(folder) : NULL;
    prints("%7d %c ",
           newflag ?
           get_data_number(fp) :
           head, ptr->myattr & NBRD_TAG ? 'D' : ' ');

    prints("%sMyFavFolder" ANSI_RESET "  目錄 □%-34s",
           !(HasUserFlag(UF_FAV_NOHILIGHT)) ?
           HILIGHT_COLOR : "",
           title ? title : "");
    clrtoeol();
    return 0;
}

static int
brdlist_hidden(int newflag, int head, boardstat_t *ptr, const boardheader_t *bh) {
    const char *reason = (bh->brdattr & BRD_HIDE) ? "[隱板]" : "[禁入]";

    if (newflag)
        prints("%7s", "");
    else
        prints("%7d", head);

    // we don't print BM and popularity, so subject can be
    // longer
    prints("X%c %-13.13s%-7.7s %-48.48s",
           ptr->myattr & NBRD_TAG ? 'D' : ' ',
           bh->brdname,
           reason,
#ifdef USE_REAL_DESC_FOR_HIDDEN_BOARD_IN_MYFAV
           bh->desc
#else
           "<目前無法進入此看板>"
#endif
           );
    clrtoeol();
    return 0;
}

#define BRDLIST_POLL_TAG "[投票中]"
#define BRDLIST_LOTTERY_TAG "[樂透]"

/* The tag shown after the description: an open poll first, then a lottery
 * still taking bets (stop_gamble() closes it only on the next bet). */
static const char *
brdlist_desc_tag(const boardheader_t *bh)
{
    if (bh->npolls)
        return BRDLIST_POLL_TAG;
    if (IS_ENABLED(CONFIG_LOTTERY) && bh->lottery == BRD_LOTTERY_OPEN &&
        !(bh->brdattr & BRD_GROUPBOARD)) {
        time_t end = lottery_end(bh);
        if (!end || end > time4_to_time(now))
            return BRDLIST_LOTTERY_TAG;
    }
    return NULL;
}

/* Fills w columns with desc, cut with an ellipsis to leave room, and the
 * (ASCII and Big5 only) tag in yellow at the right end. */
static void
brdlist_format_tag_desc(char *buf, size_t sz, const char *desc, int w,
                        const char *tag)
{
    int tag_w = strlen(tag);
    int dw = w - tag_w - 1, cols = stream_width(desc);
    int off = strlen(desc);
    const char *ellipsis = "";

    if (cols > dw) {
        off = stream_col_offset(dw - 2, desc, &cols);
        ellipsis = VCOL_ELLIPSIS;
        cols += 2;
    }
    snprintf(buf, sz, "%.*s%s%*s" ANSI_COLOR(1;33) "%s" ANSI_RESET,
             off, desc, ellipsis, w - tag_w - cols, "", tag);
}

static int
brdlist_renderer(int idx, PSB_CTX *ctx)
{
    boardlist_ctx_t *cx = (boardlist_ctx_t *)ctx->cmd.priv;
    int newflag = *cx->newflag;
    int head = idx + 1;
    boardstat_t *ptr;
    char *unread[2] = {ANSI_COLOR(37) "  " ANSI_RESET, ANSI_COLOR(1;31) "ˇ" ANSI_RESET};

    assert(0 <= idx && idx < nbrdsize);
    ptr = &nbrd[idx];

    if (ptr->myattr & NBRD_LINE)
        return brdlist_separator(newflag, head, ptr);

    if (ptr->myattr & NBRD_FOLDER)
        return brdlist_folder(newflag, head, ptr);

    boardheader_t bh;
    if (get_boardheader(&bh, ptr->bid) <= 0)
        return 0;

#ifdef USE_REAL_DESC_FOR_HIDDEN_BOARD_IN_MYFAV
    const int should_show_sensitive_info = true;
#else
    // Show sensitive info if permission is *not* given by solely
    // PERM_SYSOP, CBRD_IS_GROUP_OP, or both.
    const int should_show_sensitive_info =
        !BoardPermNeedsSysopOverride(B_BH(ptr)) &&
        !(CBRD_IS_GROUP_OP() && !HasBoardPerm(B_BH(ptr)));
#endif

    if (IN_CLASSROOT()) {
        char col_num[32];
        if (newflag && (bh.brdattr & BRD_GROUPBOARD)) {
            SNPRINTF(col_num, "          ");
        } else if (should_show_sensitive_info) {
            SNPRINTF(col_num, "%7d%c%s",
                    newflag ? (int)(B_TOTAL(ptr)) : head,
                    !(bh.brdattr & BRD_HIDE) ? ' ' :
                    (bh.brdattr & BRD_POSTMASK) ? ')' : '-',
                    (ptr->myattr & NBRD_TAG) ? "D " :
                    (bh.brdattr & BRD_GROUPBOARD) ? "  " :
                    unread[ptr->myattr & NBRD_UNREAD ? 1 : 0]);
        } else {
            if (newflag)
                SNPRINTF(col_num, "%7sX%s", "", (ptr->myattr & NBRD_TAG) ? "D " : unread[0]);
            else
                SNPRINTF(col_num, "%7dX%s", head, (ptr->myattr & NBRD_TAG) ? "D " : unread[0]);
        }

        char t_desc[SZ_COLS(BTLEN + 1) + 32];
        const char *mb_desc = bh.desc;
        int d_cols = 0;
        const char *tag = should_show_sensitive_info ?
                          brdlist_desc_tag(&bh) : NULL;
        if (tag) {
            brdlist_format_tag_desc(t_desc, sizeof(t_desc), mb_desc, 40, tag);
            d_cols = 40;
        } else {
            int d_off = stream_col_offset(40, mb_desc, &d_cols);
            strlcpy(t_desc, mb_desc, d_off + 1);
        }

        char bm_buf[BOARD_MODERATORS_FORMAT_SIZE];
        board_format_moderators(&bh, bm_buf, sizeof(bm_buf));
        char full_bm[BOARD_MODERATORS_FORMAT_SIZE + sizeof(bh.moderator_notes) + 1];
        if (bm_buf[0] && bh.moderator_notes[0])
            snprintf(full_bm, sizeof(full_bm), "%s/%s", bm_buf, bh.moderator_notes);
        else if (bm_buf[0])
            strlcpy(full_bm, bm_buf, sizeof(full_bm));
        else
            strlcpy(full_bm, bh.moderator_notes, sizeof(full_bm));
        const char *mb_bm = full_bm;
        // bm_off below is at most strlen(full_bm), so t_bm holds it all.
        char t_bm[sizeof(full_bm)];
        int max_bm = (t_columns > 68) ? t_columns - 68 : 0;
        int bm_off = stream_col_offset(max_bm, mb_bm, NULL);
        strlcpy(t_bm, mb_bm, bm_off + 1);

        prints("          %s%s%*s %s", col_num, t_desc,
               40 - d_cols > 0 ? 40 - d_cols : 0, "",
               t_bm);
        clrtoeol();
        return 0;
    }

    if (!HasBoardPerm(B_BH(ptr)) && !groupop_covers(ptr->bid)) {
        return brdlist_hidden(newflag, head, ptr, &bh);
    }

    // Normal entries.

    char col_num[32];
    if (newflag && (bh.brdattr & BRD_GROUPBOARD)) {
        SNPRINTF(col_num, "         ");
    } else if (should_show_sensitive_info) {
        SNPRINTF(col_num, "%6d%c%s",
                newflag ? (int)(B_TOTAL(ptr)) : head,
                !(bh.brdattr & BRD_HIDE) ? ' ' :
                (bh.brdattr & BRD_POSTMASK) ? ')' : '-',
                (ptr->myattr & NBRD_TAG) ? "D " :
                (bh.brdattr & BRD_GROUPBOARD) ? "  " :
                unread[ptr->myattr & NBRD_UNREAD ? 1 : 0]);
    } else {
        if (newflag)
            SNPRINTF(col_num, "%6sX%s", "", (ptr->myattr & NBRD_TAG) ? "D " : unread[0]);
        else
            SNPRINTF(col_num, "%6dX%s", head, (ptr->myattr & NBRD_TAG) ? "D " : unread[0]);
    }

    char col_name[64];
    SNPRINTF(col_name, "%s%s" ANSI_RESET,
            ((!(HasUserFlag(UF_FAV_NOHILIGHT)) &&
              getboard(ptr->bid) != NULL))?  HILIGHT_COLOR : "",
            bh.brdname);

    const char *sym = (bh.brdattr & BRD_SYMBOLIC) ? "☆" :
                      (bh.brdattr & BRD_GROUPBOARD) ? "Σ" : "◎";

    char col_class[64];
    SNPRINTF(col_class, "%s%s " ANSI_COLOR(0;37) "%s" ANSI_RESET,
            make_class_color(bh.bclass),
            bh.bclass,
            should_show_sensitive_info ? sym : "");

    char col_desc[128];
    // Column 4 is the description, as in brdlist_coldefs.
    int desc_w = psb_col_x(ctx, 5) - psb_col_x(ctx, 4);
    const char *tag = should_show_sensitive_info ? brdlist_desc_tag(&bh) : NULL;
    if (tag && desc_w > (int)strlen(tag) + 3)
        brdlist_format_tag_desc(col_desc, sizeof(col_desc), bh.desc, desc_w,
                                tag);
    else
        SNPRINTF(col_desc, "%s",
                should_show_sensitive_info ? bh.desc : "");

    char col_nuser[64];
    int nuser = getbrt(ptr->bid)->nuser;
    if (!should_show_sensitive_info)
        SNPRINTF(col_nuser, "   ");
    else if (bh.brdattr & BRD_COOLDOWN)
        SNPRINTF(col_nuser, "靜 ");
    else if (nuser < 1)
        SNPRINTF(col_nuser, "   ");
    else if (nuser <= 10)
        SNPRINTF(col_nuser, "%2d ", nuser);
    else if (nuser <= 50)
        SNPRINTF(col_nuser, ANSI_COLOR(1;33) "%2d" ANSI_RESET " ", nuser);
    else if (nuser >= 1000)
        SNPRINTF(col_nuser, ESC_STR "[1;3%cm" "爆!" ANSI_RESET,
                 hot_count_color(nuser, 1000));
    else if (nuser >= 100)
        SNPRINTF(col_nuser, ANSI_COLOR(1) "HOT" ANSI_RESET);
    else
        SNPRINTF(col_nuser, ANSI_COLOR(1;31) "%2d" ANSI_RESET " ", nuser);

    char bm_buf[BOARD_MODERATORS_FORMAT_SIZE];
    board_format_moderators(&bh, bm_buf, sizeof(bm_buf));
    char full_bm[BOARD_MODERATORS_FORMAT_SIZE + sizeof(bh.moderator_notes) + 1];
    if (bm_buf[0] && bh.moderator_notes[0])
        snprintf(full_bm, sizeof(full_bm), "%s/%s", bm_buf, bh.moderator_notes);
    else if (bm_buf[0])
        strlcpy(full_bm, bm_buf, sizeof(full_bm));
    else
        strlcpy(full_bm, bh.moderator_notes, sizeof(full_bm));
    render_columns(ctx, "", col_num, col_name, col_class, col_desc, col_nuser,
            full_bm);
    return 0;
}

static int
brdlist_cursor(int y, PSB_CTX *ctx GCC_UNUSED)
{
    cursor_show(y, IN_CLASSROOT() ? 10 : 0);
    return 0;
}

static bool
brdlist_cursor_clear(int y, PSB_CTX *ctx GCC_UNUSED)
{
    return cursor_clear(y, IN_CLASSROOT() ? 10 : 0);
}

static void
set_menu_group_op(const boardheader_t *bp)
{
    if (HasUserPerm(PERM_NOCITIZEN))
        return;
    if (!bp)
        return;

    int bid = bp - bcache + 1;
    int is_bm = 0;
    if (bid > 0 && bid <= MAX_BOARD && is_board_moderator(bid)) {
        is_bm = 1;
    } else if (HasUserPerm(PERM_BOARDS)) {
        is_bm = 1;
    }

    if (!is_bm)
        return;

    currmode |= MODE_GROUP_OP;
    if (bp->gid == 1)
        currmode |= MODE_GROUP_LEAD;
}

/* For a link row, copies the row to target with the link's target in place
 * of the link, and returns target, so that the row itself stays the link.
 * Returns ptr for other rows, and NULL when the link's target is gone. */
static boardstat_t *
follow_link(boardstat_t *ptr, boardstat_t *target)
{
    // Ask the board: My Favorites rows never have NBRD_SYMBOLIC.
    if (!brdstat_is_board(ptr) || !(B_BH(ptr)->brdattr & BRD_SYMBOLIC))
        return ptr;
    *target = *ptr;
    target->bid = link_target_bid(B_BH(ptr));
    if (!target->bid)
        return NULL;
    target->myattr &= ~NBRD_SYMBOLIC;
    // A link has no unread state; take the target's, so that new-post mode
    // starts at its first unread post.
    check_newpost(target);
    return target;
}

/* Group trees are shallow, so walks up a gid chain give up after this many
 * steps in case of a gid cycle. */
#define GROUP_DEPTH_MAX 64

#define GROUP_MODES (MODE_GROUP_OP | MODE_GROUP_LEAD)

/* Sysops and board admins are not limited to the groups they manage. */
static int
groupop_unlimited(void)
{
    return HasUserPerm(PERM_SYSOP | PERM_BOARDS);
}

/* The group modes that the groups on gid's chain (gid itself and the groups
 * above it) give the user by listing them as moderators, as
 * set_menu_group_op() does: MODE_GROUP_OP for any such group, and
 * MODE_GROUP_LEAD as well for one right under the class root. As there,
 * users with PERM_NOCITIZEN get none. gid may also be a board, which is then
 * checked against the groups it is in. gid 1 is the class root. */
static int
group_roles(int gid)
{
    int depth, roles = 0;

    if (HasUserPerm(PERM_NOCITIZEN))
        return 0;
    for (depth = 0; depth < GROUP_DEPTH_MAX && 1 < gid && gid <= MAX_BOARD;
         depth++) {
        const boardheader_t *gh = getbcache(gid);
        if (!GROUP_LISTS_BOARDS(gh)) {
            // Above gid, only a group that lists its boards counts. A board
            // or link there took the slot of a group deleted with boards in
            // it (old records: free_board_slot() keeps such slots free now),
            // and the boards of the hot board group are listed nowhere.
            if (depth > 0)
                break;
        } else if (is_board_moderator(gid)) {
            roles |= (gh->gid == 1) ? GROUP_MODES : MODE_GROUP_OP;
        }
        gid = gh->gid;
    }
    return roles;
}

/* The group modes that the groups above board or group bid give, not bid
 * itself: those of its group, which gives none unless it is a group that
 * lists its boards, as in group_roles(), and is not bid. A few old groups
 * have their own bid as gid. */
static int
group_roles_above(int bid)
{
    int gid = getbcache(bid)->gid;

    if (gid < 1 || gid > MAX_BOARD || gid == bid ||
        !GROUP_LISTS_BOARDS(getbcache(gid)))
        return 0;
    return group_roles(gid);
}

/* Whether moving bid into group gid would make a gid cycle: gid is bid itself
 * or inside it. Only a group can have gid inside it. A plain board can still
 * be gid itself when it is bid 1, the class root list, as initbbs sets it up.
 * Every group is inside the class root, so the walk stops there even if the
 * root's own gid lists it in a group, and a root group can never be moved. */
static int
gid_is_within(int gid, int bid)
{
    int depth;

    if (!IS_GROUP(getbcache(bid)))
        return gid == bid;
    for (depth = 0; depth < MAX_BOARD && 0 < gid && gid <= MAX_BOARD; depth++) {
        if (gid == bid)
            return 1;
        if (gid == 1)
            break;
        gid = getbcache(gid)->gid;
    }
    return 0;
}

/* Group-op and group-lead modes of the board list the user is in, kept by
 * board_enter_group(). */
static int list_groupop;

/* Drops the group modes that roles, as group_roles() returns them, does not
 * give. Sysops and board admins keep the modes. */
static void
groupop_keep(int roles)
{
    if (!groupop_unlimited())
        currmode &= ~(GROUP_MODES & ~roles);
}

/* Drops the group modes that do not cover board or group bid: group-op mode
 * unless bid is a group the user manages or is inside one, and group-lead
 * mode unless bid is a group the user leads or is inside one. Sysops and
 * board admins keep the modes. */
static void
groupop_narrow(int bid)
{
    // With no modes to drop, skip walking up the groups.
    if (currmode & GROUP_MODES)
        groupop_keep(group_roles(bid));
}

/* Sets the group modes as set_board() enters board bid: those of the board
 * list the board is read from, less any that bid is not inside a group to
 * give, since a link, the hot board list or a jump by name can lead outside.
 * Starting from the list's modes each time gives them back on a jump back
 * into the user's groups. Sysops and board admins keep the modes. */
void
groupop_set_board(int bid)
{
    if (groupop_unlimited())
        return;
    currmode = (currmode & ~GROUP_MODES) | list_groupop;
    // To group_roles(), bid 1 is the class root, but initbbs makes it the
    // SYSOP board, which is in a group like other boards.
    if (bid == 1 && !(getbcache(1)->brdattr & BRD_GROUPBOARD)) {
        groupop_keep(group_roles_above(1));
        return;
    }
    groupop_narrow(bid);
}

/* The group modes to give back to groupop_restore() after entering boards,
 * which changes them. */
int
groupop_save(void)
{
    return currmode & GROUP_MODES;
}

void
groupop_restore(int saved)
{
    currmode = (currmode & ~GROUP_MODES) | (saved & GROUP_MODES);
}

/* The group modes that are on and cover board or group bid: as in
 * groupop_narrow(), bid must be inside a group that gives the user the mode,
 * unless the user is a sysop or board admin. */
static int
group_modes_covering(int bid)
{
    if (groupop_unlimited())
        return GROUP_MODES;
    // With no modes on, skip walking up the groups.
    if (!(currmode & GROUP_MODES))
        return 0;
    return currmode & GROUP_MODES & group_roles(bid);
}

/* Whether group mode `mode`, MODE_GROUP_OP or MODE_GROUP_LEAD, is on and
 * covers board or group bid. */
static int
group_mode_covers(int mode, int bid)
{
    return (group_modes_covering(bid) & mode) != 0;
}

int
groupop_covers(int bid)
{
    return group_mode_covers(MODE_GROUP_OP, bid);
}

int
groupop_leads(int bid)
{
    return group_mode_covers(MODE_GROUP_LEAD, bid);
}

/* Whether group mode `mode` still holds in the group list the user is in,
 * for the commands that add to it or change it, saying so when the group is
 * gone and then closing the list (when ctx is given), whose rows are gone
 * too. The list got its modes when it was entered, but while it is open,
 * another session can move the group into one the user only manages, or
 * delete it and let another group take its slot. m_newbrd() and
 * make_board_link_interactively() check again before writing. */
static int
list_groupop_now(cmd_ctx_t *ctx, int mode)
{
    if (IN_CLASS() && !group_exists(class_bid)) {
        vmsg(MSG_GROUP_GONE);
        if (ctx)
            ctx->quit = true;
        return 0;
    }
    return group_mode_covers(mode, class_bid);
}

/* Whether group mode `mode` is on and lets the user change the settings of
 * board or group bid, going by the groups above it as they are now: the
 * settings, a group's BM list included, belong to those. 'E' checks it before
 * opening m_mod_board(), which checks again before writing. Sysops and board
 * admins may. */
int
groupop_may_edit(int bid, int mode)
{
    if (groupop_unlimited())
        return 1;
    return (currmode & mode) && (group_roles_above(bid) & mode);
}

// Whether bh is right in BN_LOSTGROUP.
static int
in_lost_group(const boardheader_t *bh)
{
    return bh->gid >= 1 && bh->gid <= MAX_BOARD &&
        strcmp(getbcache(bh->gid)->brdname, BN_LOSTGROUP) == 0 &&
        IS_GROUP(getbcache(bh->gid));
}

static int
paste_taged_brds(int gid)
{
    fav_t *fav;
    int  bid, tmp, denied = 0, raised = 0, looped = 0;

    if (gid <= 0  || ! (HasUserPerm(PERM_SYSOP) || CBRD_IS_GROUP_OP()) ||
        vans("貼上標記的看板?(y/N)")!='y') return 0;
    // The group of the list may be deleted by now.
    if (!group_exists(gid)) {
        vmsg(MSG_GROUP_GONE);
        return 0;
    }
    /* Group ops may only move boards between groups they manage, and not to
     * where the groups give them modes the board's group does not, as a
     * group they lead does for a board from a group they only manage. */
    int unlimited = groupop_unlimited();
    int into_roles = unlimited ? 0 : group_roles(gid);
    fav = get_fav_root();
    for (tmp = 0; tmp < fav->DataTail; tmp++) {
	    boardheader_t  *bh;
	    bid = fav_getid(&fav->favh[tmp]);
	    assert(0<=bid-1 && bid-1<MAX_BOARD);
	    bh = getbcache(bid);
	    if( !is_set_attr(&fav->favh[tmp], FAVH_ADM_TAG))
		continue;
	    set_attr(&fav->favh[tmp], FAVH_ADM_TAG, FALSE);
	    // The tagged board may have been deleted since.
	    if (!bh->brdname[0])
		continue;
	    if (bh->gid != gid) {
		// A group lead may take a board from BN_LOSTGROUP into a group
		// they lead: no group it was in can claim it.
		if (!unlimited && in_lost_group(bh)) {
		    if (!(into_roles & MODE_GROUP_LEAD)) {
			denied++;
			continue;
		    }
		} else if (!unlimited) {
		    int from_roles = group_roles_above(bid);
		    if (!(into_roles & from_roles & MODE_GROUP_OP)) {
			denied++;
			continue;
		    }
		    if (into_roles & ~from_roles) {
			raised++;
			continue;
		    }
		}
		if (gid_is_within(gid, bid)) {
		    looped++;
		    continue;
		}
		bh->gid = gid;
		assert(0<=bid-1 && bid-1<MAX_BOARD);
		save_board_header(bid, bh);
		log_usies("SetBoardGID", bh->brdname);
		// a group moved to or from the root needs another permission
		board_enable_moderator_perms(bh);
	    }
	}
    sort_bcache();
    if (denied)
	vmsg("部分看板不在您管理的群組內，未搬移。");
    if (raised)
	vmsg("部分看板搬到這裡會讓您取得群組長權限，未搬移。");
    if (looped)
	vmsg("群組不能搬進自己底下，未搬移。");
    return 1;
}

/* Whether a '/' keyword filter is on, and if so says that the command can't
 * run. The rows of a filtered list are not positions in the folder, so
 * commands that put an item at a position refuse while it is on. */
static int
fav_filter_blocks(const char *keyword)
{
    if (!keyword[0])
        return 0;
    vmsg("搜尋關鍵字時不能用這個功能，請先按 ← 取消關鍵字。");
    return 1;
}

static void
choose_board_add_favorite(int ch, int brdnum, int *num_ptr, char *keyword)
{
    if (!IN_FAVORITE() || !HasFavEditPerm())
        return;

    char bname[BRDNAME_SIZE];
    int bid;
    move(0, 0);
    clrtoeol();
    CompleteBoard(ANSI_REVERSE "【 增加我的最愛 】" ANSI_RESET "\n"
                  "請輸入欲加入的看板名稱(按空白鍵自動搜尋)：",
                  bname);

    if (!bname[0] || !(bid = getbnum(bname)) || !HasBoardPerm(getbcache(bid)))
        return;

    fav_type_t *ptr = getboard(bid);
    if (ptr != NULL) {
        int i;
        for (i = 0; i < brdlist_rows(); ++i) {
            if (bid == nbrd[i].bid && brdstat_is_board(&nbrd[i])) {
                *num_ptr = i;
                break;
            }
        }
        if (i == brdlist_rows()) {
            assert(keyword[0]);
            vmsg("已經在我的最愛裡了, 取消關鍵字就能看到囉");
            keyword[0] = '\0';
        }
    } else if (ch == 'i' && fav_filter_blocks(keyword)) {
        return;
    } else {
        ptr = fav_add_board(bid);
        if (ptr == NULL) {
            vmsg("你的最愛太多了啦 真花心");
        } else {
            ptr->attr |= NBRD_FAV;
            if (ch == 'i' && get_data_number(get_current_fav()) > 1)
                move_in_current_folder(brdnum, *num_ptr);
            else
                *num_ptr = brdnum;
        }
    }
}


static void choose_board(int newflag);

///////////////////////////////////////////////////////////////////////////
// Layer 1: Boardlist Base Commands

static int
board_cmd_whereami(cmd_ctx_t *ctx) {
    whereami();
    ctx->redraw = true;
    return 0;
}

static int
board_cmd_toggle_newflag(cmd_ctx_t *ctx) {
    boardlist_ctx_t *cx = (boardlist_ctx_t *)ctx->priv;
    *cx->newflag ^= 1;
    ctx->redraw = true;
    return 0;
}

static int
board_cmd_quit(cmd_ctx_t *ctx) {
    boardlist_ctx_t *cx = (boardlist_ctx_t *)ctx->priv;
    if (cx->keyword[0]) {
        cx->keyword[0] = 0;
        brdnum = -1;
        ctx->reload = true;
        return 0;
    }
    ctx->quit = true;
    return 0;
}

static int
board_cmd_pgup(cmd_ctx_t *ctx) {
    if (ctx->curr)
        ctx->curr -= ctx->rows;
    else
        ctx->curr = ctx->total - 1;
    return 0;
}

static int
board_cmd_end(cmd_ctx_t *ctx) {
    ctx->curr = ctx->total - 1;
    return 0;
}

static int
board_cmd_pgdn(cmd_ctx_t *ctx) {
    if (ctx->curr == ctx->total - 1)
        ctx->curr = 0;
    else
        ctx->curr += ctx->rows;
    return 0;
}

static int
board_cmd_home(cmd_ctx_t *ctx) {
    ctx->curr = 0;
    return 0;
}

static int
board_cmd_tag(cmd_ctx_t *ctx) {
    int num = ctx->curr;
    boardstat_t *ptr;
    assert(0 <= num && num < nbrdsize);
    ptr = &nbrd[num];
    if (IS_LISTING_FAV()) {
        fav_tag(ptr->bid, get_fav_type(ptr), EXCH);
    } else if (HasUserPerm(PERM_SYSOP) ||
               HasUserPerm(PERM_GROUP_LEAD) ||
               HasUserPerm(PERM_GROUP_OP) ||
               HasUserPerm(PERM_BOARDS)) {
        if (ptr->myattr & NBRD_TAG)
            set_attr(getadmtag(ptr->bid), FAVH_ADM_TAG, FALSE);
        else
            fav_add_admtag(ptr->bid);
    }
    ptr->myattr ^= NBRD_TAG;
    ctx->redraw = true;
    if (++ctx->curr >= ctx->total)
        ctx->curr = 0;
    return 0;
}

static int
board_cmd_num(cmd_ctx_t *ctx) {
    int tmp;
    if ((tmp = search_num(ctx->key, ctx->total)) >= 0)
        ctx->curr = tmp;
    ctx->redraw_footer_lines = 1;
    return 0;
}

static int
board_cmd_search_keyword(cmd_ctx_t *ctx) {
    boardlist_ctx_t *cx = (boardlist_ctx_t *)ctx->priv;
    if (IN_HOTBOARD()) {
        vmsg("熱門看板模式下不支援中文關鍵字搜尋");
        ctx->redraw_footer_lines = 1;
    } else {
        getdata_buf(b_lines - 1, 0, "請輸入看板中文關鍵字:",
                    cx->keyword, cx->keyword_sz, DOECHO);
        trim(cx->keyword);
        brdnum = -1;
        ctx->reload = true;
    }
    return 0;
}

static int
board_cmd_sort(cmd_ctx_t *ctx) {
    if (IS_LISTING_FAV()) {
        int tmp;
        move(b_lines - 2, 0); clrtobot();
        outs("重新排序看板 "
             ANSI_COLOR(1;33) "(注意, 這個動作會覆寫原來設定)" ANSI_RESET " \n");
        tmp = vans("排序方式 (1)按照板名排序 (2)按照類別排序 ==> [0]取消 ");
        if (tmp == '1')
            fav_sort_by_name();
        else if (tmp == '2')
            fav_sort_by_class();
    } else {
        pwcuToggleSortBoard();
    }
    brdnum = -1;
    ctx->reload = true;
    return 0;
}

static int
board_cmd_mark_read(cmd_ctx_t *ctx) {
    int num = ctx->curr;
    int ch = ctx->key;
    boardstat_t *ptr, target;
    assert(0 <= num && num < nbrdsize);
    ptr = &nbrd[num];
    if (nbrd[num].bid < 0 || !brdstat_is_board(ptr))
        return 0;
    // A link marks the board it leads to.
    ptr = follow_link(ptr, &target);
    if (ptr == NULL || !HasBoardPerm(B_BH(ptr)))
        return 0;
    if (ch == 'v') {
        ptr->myattr &= ~NBRD_UNREAD;
        brc_toggle_all_read(ptr->bid, 1);
    } else {
        brc_toggle_all_read(ptr->bid, 0);
        ptr->myattr |= NBRD_UNREAD;
    }
    ctx->redraw = true;
    return 0;
}

static int
board_cmd_search_local(cmd_ctx_t *ctx) {
    int tmp;
    ctx->redraw = true;
    if ((tmp = search_local_board()) != -1)
        ctx->curr = tmp;
    return 0;
}

static int
board_cmd_search_global(cmd_ctx_t *ctx) {
    boardlist_ctx_t *cx = (boardlist_ctx_t *)ctx->priv;
    char bname[BRDNAME_SIZE];
    int tmp;
    int tmpbid = currutmp->brc_id;
    move(0, 0);
    clrtoeol();
    CompleteBoard(ANSI_REVERSE
                  "【 搜尋全站看板 】" ANSI_RESET
                  "  (若要限定搜尋範圍為目前列表請改用 Ctrl-S)\n"
                  "請輸入看板名稱(按空白鍵自動搜尋): ",
                  bname);
    ctx->redraw = true;
    if (!*bname)
        return 0;
    if ((tmp = search_board(bname)) != -1) {
        ctx->curr = tmp;
        return 0;
    }
    int saved = groupop_save();
    if (board_enterable(bname) >= 0)
        ReadBoard(bname);
    groupop_restore(saved);
    setutmpbid(tmpbid);
    setutmpmode(*cx->newflag ? READNEW : READBRD);
    return 0;
}

static void
board_enter_fav_folder(boardstat_t *ptr, cmd_ctx_t *ctx) {
    boardlist_ctx_t *cx = (boardlist_ctx_t *)ctx->priv;
    int t = ctx->curr;
    *cx->num = 0;
    if (fav_folder_in(ptr->bid) == 0) {
        choose_board(0);
        fav_folder_out();
    }
    *cx->num = t;
    ctx->curr = t;
    LIST_FAV();
    brdnum = -1;
    ctx->reload = true;
}

static void
board_enter_normal(boardstat_t *ptr, cmd_ctx_t *ctx) {
    boardlist_ctx_t *cx = (boardlist_ctx_t *)ctx->priv;
    char buf[PATHLEN];
    if (!HasBoardPerm(B_BH(ptr)))
        return;
    brc_initial_board(B_BH(ptr)->brdname);
    if (*cx->newflag) {
        setbdir(buf, currboard);
        int tmp = unread_position(buf, ptr);
        int head = tmp - t_lines / 2;
        getkeep(buf, head > 1 ? head : 1, tmp + 1);
    }
    int saved = groupop_save();
    Read();
    // Reading enters boards through set_board(); the list has its own modes.
    groupop_restore(saved);
    check_newpost(ptr);
    ctx->redraw = true;
    setutmpmode(*cx->newflag ? READNEW : READBRD);
}

static void
board_enter_group(boardstat_t *ptr, cmd_ctx_t *ctx) {
    boardlist_ctx_t *cx = (boardlist_ctx_t *)ctx->priv;
    move(12, 1);
    int bidtmp = class_bid;
    int currmodetmp = currmode;
    int list_groupop_tmp = list_groupop;
    int tmp1 = ctx->curr;
    *cx->num = 0;
    class_bid = (B_BH(ptr)->brdattr & BRD_TOP) ? -1 : ptr->bid;

    // Add the modes this group gives, as entering a group the user leads from
    // one they only manage does, then keep only those that the groups it is
    // in give: a link can lead to a group the user does not manage or lead,
    // and set_menu_group_op() also gives modes in the class root, which is
    // not a group anyone manages or leads here.
    if (!CBRD_IS_GROUP_OP() || !CBRD_IS_GROUP_LEAD())
        set_menu_group_op(B_BH(ptr));
    groupop_narrow(ptr->bid);
    list_groupop = groupop_save();

    if (B_BH(ptr)->bnote) {
        int mr = more(TEMP_BFILE(B_BH(ptr)->brdname, fn_notes), NA);
        if (mr != -1 && mr != READ_NEXT)
            pressanykey();
    }
    int tmp = currutmp->brc_id;
    setutmpbid(ptr->bid);
    free(nbrd);
    nbrd = NULL;
    nbrdsize = 0;
    if (IS_LISTING_FAV()) {
        LIST_BRD();
        choose_board(0);
        LIST_FAV();
    } else {
        choose_board(0);
    }
    currmode = currmodetmp;
    list_groupop = list_groupop_tmp;
    *cx->num = tmp1;
    ctx->curr = tmp1;
    class_bid = bidtmp;
    setutmpbid(tmp);
    brdnum = -1;
    ctx->reload = true;
}

static int
board_cmd_select(cmd_ctx_t *ctx) {
    int num = ctx->curr;
    assert(0 <= num && num < nbrdsize);
    boardstat_t *ptr = &nbrd[num];
    boardstat_t target;

    if (IS_LISTING_FAV()) {
        if (ptr->myattr & NBRD_LINE)
            return 0;
        if (ptr->myattr & NBRD_FOLDER) {
            board_enter_fav_folder(ptr, ctx);
            return 0;
        }
    }
    ptr = follow_link(ptr, &target);
    if (ptr == NULL) {
        vmsg("此連結的看板已不存在。");
        ctx->redraw_footer_lines = 1;
        return 0;
    }

    assert(0 <= ptr->bid - 1 && ptr->bid - 1 < MAX_BOARD);
    // The board may have been deleted since the list was loaded, leaving
    // an empty record. brc_initial_board() would then find no board by
    // that name and enter DEFAULT_BOARD instead.
    if (!B_BH(ptr)->brdname[0]) {
        vmsg("此看板已不存在。");
        brdnum = -1;
        ctx->reload = true;
        return 0;
    }
    if (B_BH(ptr)->brdattr & BRD_GROUPBOARD)
        board_enter_group(ptr, ctx);
    else
        board_enter_normal(ptr, ctx);
    return 0;
}

static int
board_cmd_save_brc(cmd_ctx_t *ctx) {
    if (time4_diff(now, last_save_fav_and_brc) > 10 * 60) {
        fav_save();
        brc_finalize();
        last_save_fav_and_brc = now;
        vmsg("已儲存看板閱讀記錄");
    } else {
        vmsgf("間隔時間太短, 暫不儲存看板閱讀記錄 [請等 %d 秒]",
              (int)(600 - time4_diff(now, last_save_fav_and_brc)));
    }
    ctx->redraw_footer_lines = 1;
    return 0;
}

static const cmd_t boardlist_cmds[] = {
    { KEY_LEFT, "回上層", "離開看板列表", board_cmd_quit, 0, CMD_PRIO_QUIT },
    { 'e', NULL, NULL, board_cmd_quit, 0, CMD_PRIO_NONE },
    { EOF, NULL, NULL, board_cmd_quit, 0, CMD_PRIO_NONE },
    { 'q', NULL, NULL, board_cmd_quit, 0, CMD_PRIO_NONE },
    { 'Q', NULL, NULL, board_cmd_quit, 0, CMD_PRIO_NONE },
    { KEY_RIGHT, "進入", "進入選取的看板或目錄", board_cmd_select, 0, CMD_PRIO_NORM, true },
    { 's', "找看板", "搜尋全站看板名稱", board_cmd_search_global, 0, CMD_PRIO_NORM },
    { '/', "搜尋", "搜尋看板中文關鍵字", board_cmd_search_keyword, 0, CMD_PRIO_NORM },
    { 'c', "新文章", "切換顯示看板編號或文章數", board_cmd_toggle_newflag, 0, CMD_PRIO_NORM },
    { 'C', NULL, NULL, board_cmd_toggle_newflag, 0, CMD_PRIO_NONE },
    { 'S', "排序", "切換看板排序方式", board_cmd_sort, 0, CMD_PRIO_NORM },
    { 'v', "已讀/未讀", "標記看板為已讀/未讀", board_cmd_mark_read, 0, CMD_PRIO_HIGH, true },
    { 'V', NULL, NULL, board_cmd_mark_read, 0, CMD_PRIO_NONE, true },
    { KEY_PGUP, "上頁", "向上翻頁", board_cmd_pgup, 0, CMD_PRIO_NAV },
    { 'P', NULL, NULL, board_cmd_pgup, 0, CMD_PRIO_NONE },
    { 'b', NULL, NULL, board_cmd_pgup, 0, CMD_PRIO_NONE },
    { Ctrl('B'), NULL, NULL, board_cmd_pgup, 0, CMD_PRIO_NONE },
    { KEY_PGDN, "下頁", "向下翻頁", board_cmd_pgdn, 0, CMD_PRIO_NAV },
    { ' ', NULL, NULL, board_cmd_pgdn, 0, CMD_PRIO_NONE },
    { 'N', NULL, NULL, board_cmd_pgdn, 0, CMD_PRIO_NONE },
    { Ctrl('F'), NULL, NULL, board_cmd_pgdn, 0, CMD_PRIO_NONE },
    { '0', NULL, "移至第一筆", board_cmd_home, 0, CMD_PRIO_NONE },
    { KEY_HOME, NULL, NULL, board_cmd_home, 0, CMD_PRIO_NONE },
    { KEY_END, NULL, "移至最後一筆", board_cmd_end, 0, CMD_PRIO_NONE },
    { '$', NULL, NULL, board_cmd_end, 0, CMD_PRIO_NONE },
    { '1', NULL, "輸入編號跳轉", board_cmd_num, 0, CMD_PRIO_NONE },
    { '2', NULL, NULL, board_cmd_num, 0, CMD_PRIO_NONE },
    { '3', NULL, NULL, board_cmd_num, 0, CMD_PRIO_NONE },
    { '4', NULL, NULL, board_cmd_num, 0, CMD_PRIO_NONE },
    { '5', NULL, NULL, board_cmd_num, 0, CMD_PRIO_NONE },
    { '6', NULL, NULL, board_cmd_num, 0, CMD_PRIO_NONE },
    { '7', NULL, NULL, board_cmd_num, 0, CMD_PRIO_NONE },
    { '8', NULL, NULL, board_cmd_num, 0, CMD_PRIO_NONE },
    { '9', NULL, NULL, board_cmd_num, 0, CMD_PRIO_NONE },
    { Ctrl('Y'), NULL, "查詢目前位置", board_cmd_whereami, 0, CMD_PRIO_NONE },
    { Ctrl('W'), NULL, NULL, board_cmd_whereami, 0, CMD_PRIO_NONE },
    { 't', "標記", "標記看板項目", board_cmd_tag, PERM_BASIC, CMD_PRIO_HIGH, true },
    { Ctrl('S'), NULL, "搜尋目前列表看板", board_cmd_search_local, 0, CMD_PRIO_NONE, true },
    { KEY_ENTER, NULL, NULL, board_cmd_select, 0, CMD_PRIO_NONE, true },
    { 'r', NULL, NULL, board_cmd_select, 0, CMD_PRIO_NONE, true },
    { 'l', NULL, NULL, board_cmd_select, 0, CMD_PRIO_NONE, true },
    { 'w', NULL, "手動儲存閱讀記錄", board_cmd_save_brc, 0, CMD_PRIO_NONE },
    { 0, NULL, NULL, NULL, 0, CMD_PRIO_NONE }
};

///////////////////////////////////////////////////////////////////////////
// Layer 2: Board Admin Commands

static int
board_cmd_reset_sort(cmd_ctx_t *ctx) {
    if (!IN_CLASS())
        return 0;
    sort_bcache();
    brdnum = -1;
    ctx->reload = true;
    return 0;
}

static int
board_cmd_del_link(cmd_ctx_t *ctx) {
    if (ctx->total <= 0)
        return 0;
    int num = ctx->curr;
    assert(0 <= num && num < nbrdsize);
    boardstat_t *ptr = &nbrd[num];
    if (ptr->myattr & NBRD_SYMBOLIC) {
        char name[IDLEN + 1];
        STRLCPY(name, B_BH(ptr)->brdname);
        int target = B_BH(ptr)->link_target;
        if (vans("確定刪除連結？[N/y]") != 'y') {
            ctx->redraw = true;
            return 0;
        }
        // Checked once confirmed, as the list may be older than the record:
        // another session can delete the link, and a new board or link take
        // its slot, while the prompt waits. Links share names (see
        // make_board_link()), so compare the target as well.
        if (!(B_BH(ptr)->brdattr & BRD_SYMBOLIC) ||
            strcmp(B_BH(ptr)->brdname, name) ||
            B_BH(ptr)->link_target != target)
            vmsg("此連結已不存在。");
        // The link itself must be inside a group the user leads.
        else if (!groupop_leads(ptr->bid))
            vmsg("此連結不在您擔任群組長的群組內。");
        else
            delete_board_link(getbcache(ptr->bid), ptr->bid);
    }
    brdnum = -1;
    ctx->reload = true;
    return 0;
}

static int
board_cmd_edit_board(cmd_ctx_t *ctx) {
    if (ctx->total <= 0)
        return 0;
    int num = ctx->curr;
    assert(0 <= num && num < nbrdsize);
    boardstat_t *ptr = &nbrd[num];
    if (!brdstat_is_board(ptr))
        return 0;
    // The row may be a link target or a hot board outside the user's groups.
    // A group's settings, BM list included, belong to the groups above it,
    // so go by those, not by the row.
    int roles = group_roles_above(ptr->bid);
    if (!groupop_may_edit(ptr->bid, MODE_GROUP_OP)) {
        vmsg((B_BH(ptr)->brdattr & BRD_GROUPBOARD) ?
             "群組的設定要由上一層群組的小組長修改。" :
             "此看板不在您管理的群組內。");
        ctx->redraw = true;
        return 0;
    }
    move(1, 0);
    clrtobot();
    // Deleting a board in m_mod_board() takes group-lead mode, which must
    // come from those groups as well.
    int saved = groupop_save();
    groupop_keep(roles);
    // m_mod_board() looks the board up by name, and several links can share
    // a name (see make_board_link()), so the name may lead to another link.
    if (getbnum(B_BH(ptr)->brdname) == ptr->bid)
        m_mod_board(B_BH(ptr)->brdname);
    else
        vmsg("有其他同名的看板連結，請改用 D 刪除此連結。");
    groupop_restore(saved);
    brdnum = -1;
    ctx->reload = true;
    return 0;
}

static int
board_cmd_new_group(cmd_ctx_t *ctx) {
    if (!IN_CLASS() || !list_groupop_now(ctx, MODE_GROUP_OP)) {
        ctx->redraw = true;
        return 0;
    }
    int new_bid = m_newbrd(class_bid, 1);
    brdnum = -1;
    ctx->reload = true;
    if (new_bid > 0) {
        load_boards("");
        for (int i = 0; i < brdnum; i++) {
            if (nbrd[i].bid == new_bid) {
                ctx->curr = i;
                break;
            }
        }
    }
    return 0;
}

static int
board_cmd_new_board(cmd_ctx_t *ctx) {
    if (!IN_CLASS() || !list_groupop_now(ctx, MODE_GROUP_OP)) {
        ctx->redraw = true;
        return 0;
    }
    int new_bid = m_newbrd(class_bid, 0);
    brdnum = -1;
    ctx->reload = true;
    if (new_bid > 0) {
        load_boards("");
        for (int i = 0; i < brdnum; i++) {
            if (nbrd[i].bid == new_bid) {
                ctx->curr = i;
                break;
            }
        }
    }
    return 0;
}

static int
board_cmd_edit_note(cmd_ctx_t *ctx) {
    if (!IN_SUBCLASS() || !list_groupop_now(ctx, MODE_GROUP_OP)) {
        ctx->redraw = true;
        return 0;
    }
    char buf[PATHLEN];
    setbpath(buf, getbcache(class_bid)->brdname);
    Mkdir(buf);
    b_note_edit_bname(class_bid);
    brdnum = -1;
    ctx->reload = true;
    return 0;
}

#define PERM_BRD_OR_GROUPOP (PERM_BOARDS | PERM_GROUP_OP | PERM_GROUP_LEAD)

static const cmd_t board_admin_cmds[] = {
    { 'F', NULL, "重設群組排序快取", board_cmd_reset_sort, PERM_SYSOP, CMD_PRIO_NONE },
    { 'f', NULL, NULL, board_cmd_reset_sort, PERM_SYSOP, CMD_PRIO_NONE },
    { 'D', NULL, "刪除看板連結", board_cmd_del_link, PERM_BOARDS | PERM_GROUP_LEAD, CMD_PRIO_NONE, true },
    { 'E', NULL, "修改看板設定", board_cmd_edit_board, PERM_BRD_OR_GROUPOP, CMD_PRIO_NONE, true },
    { 'R', NULL, "新增群組目錄", board_cmd_new_group, PERM_BRD_OR_GROUPOP, CMD_PRIO_NONE },
    { 'B', NULL, "開闢新看板", board_cmd_new_board, PERM_BRD_OR_GROUPOP, CMD_PRIO_NONE },
    { 'W', NULL, "編輯群組進板畫面", board_cmd_edit_note, PERM_BRD_OR_GROUPOP, CMD_PRIO_NONE },
    { 0, NULL, NULL, NULL, 0, CMD_PRIO_NONE }
};

///////////////////////////////////////////////////////////////////////////
// Layer 3: MyFav Overlay Commands

static int
fav_cmd_tag_all(cmd_ctx_t *ctx) {
    if (ctx->total <= 0 || !IS_LISTING_FAV())
        return 0;
    assert(brdnum <= nbrdsize);
    for (int i = 0; i < brdnum; i++) {
        boardstat_t *ptr = &nbrd[i];
        assert(nbrdsize > 0);
        fav_tag(ptr->bid, get_fav_type(ptr), 2);
        ptr->myattr ^= NBRD_TAG;
    }
    ctx->redraw = true;
    return 0;
}

static int
fav_cmd_yank(cmd_ctx_t *ctx) {
    if (!(IN_CLASS())) {
        if (get_current_fav() != NULL || !IS_LISTING_FAV())
            yank_flag ^= 1;
        brdnum = -1;
        ctx->reload = true;
    }
    return 0;
}

static int
fav_cmd_del_tagged(cmd_ctx_t *ctx) {
    if (vans("刪除所有標記[N]?") == 'y') {
        fav_remove_all_tagged_item();
        brdnum = -1;
        ctx->reload = true;
    }
    return 0;
}

static int
fav_cmd_add_tagged(cmd_ctx_t *ctx) {
    fav_add_all_tagged_item();
    brdnum = -1;
    ctx->reload = true;
    return 0;
}

static int
fav_cmd_untag_all(cmd_ctx_t *ctx) {
    fav_remove_all_tag();
    brdnum = -1;
    ctx->reload = true;
    return 0;
}

static int
fav_cmd_paste_tagged(cmd_ctx_t *ctx) {
    // As for 'B' and the others, the list's modes may be out of date.
    if (IN_CLASS() && !list_groupop_now(ctx, MODE_GROUP_OP)) {
        ctx->redraw = true;
        return 0;
    }
    if (IN_CLASS() && paste_taged_brds(class_bid)) {
        brdnum = -1;
        ctx->reload = true;
    }
    return 0;
}

static int
fav_cmd_add_line_or_link(cmd_ctx_t *ctx) {
    boardlist_ctx_t *cx = (boardlist_ctx_t *)ctx->priv;
    int num = ctx->curr;
    if (IN_CLASS()) {
        if (!list_groupop_now(ctx, MODE_GROUP_LEAD)) {
            ctx->redraw = true;
            return 0;
        }
        brdnum = -1;
        ctx->reload = true;
        if (make_board_link_interactively(class_bid) < 0)
            return 0;
    } else if (IS_LISTING_FAV()) {
        if (fav_filter_blocks(cx->keyword)) {
            ctx->redraw_footer_lines = 1;
            return 0;
        }
        if (fav_add_line() == NULL) {
            vmsg("新增失敗，分隔線/總最愛 數量達最大值。");
            return 0;
        }
        if (brdlist_rows() > 0)
            move_in_current_folder(brdnum, num);
        brdnum = -1;
        ctx->reload = true;
    }
    return 0;
}

static int
fav_cmd_toggle_or_del(cmd_ctx_t *ctx) {
    int num = ctx->curr;
    int ch = ctx->key;
    assert(0 <= num && num < nbrdsize);
    boardstat_t *ptr = &nbrd[num];

    brdnum = -1;
    ctx->reload = true;
    if (IS_LISTING_FAV()) {
        if ((ptr->myattr & NBRD_FAV) && vans("你確定刪除嗎? [N/y]") == 'y') {
            fav_remove_item(ptr->bid, get_fav_type(ptr));
            ptr->myattr &= ~NBRD_FAV;
        }
        return 0;
    }

    if (getboard(ptr->bid) != NULL) {
        fav_remove_item(ptr->bid, FAVT_BOARD);
        ptr->myattr &= ~NBRD_FAV;
    } else if (ch != 'd') {
        if (fav_add_board(ptr->bid) == NULL)
            vmsg("你的最愛太多了啦 真花心");
        else
            ptr->myattr |= NBRD_FAV;
    }
    return 0;
}

static int
fav_cmd_move(cmd_ctx_t *ctx) {
    boardlist_ctx_t *cx = (boardlist_ctx_t *)ctx->priv;
    if (IN_FAVORITE() && IS_LISTING_FAV()) {
        if (fav_filter_blocks(cx->keyword)) {
            ctx->redraw_footer_lines = 1;
            return 0;
        }
        imovefav(ctx->curr);
        brdnum = -1;
        ctx->reload = true;
    }
    return 0;
}

static int
fav_cmd_add_folder(cmd_ctx_t *ctx) {
    boardlist_ctx_t *cx = (boardlist_ctx_t *)ctx->priv;
    if (!IS_LISTING_FAV())
        return 0;
    if (fav_filter_blocks(cx->keyword)) {
        ctx->redraw_footer_lines = 1;
        return 0;
    }
    if (fav_stack_full()) {
        vmsg("目錄已達最大層數!!");
        return 0;
    }
    fav_type_t *ft = fav_add_folder();
    if (ft == NULL) {
        vmsg("新增失敗，目錄/總最愛 數量達最大值。");
        return 0;
    }
    fav_set_folder_title(ft, "新的目錄");
    if (brdlist_rows() > 0)
        move_in_current_folder(brdnum, ctx->curr);
    brdnum = -1;
    ctx->reload = true;
    return 0;
}

static int
fav_cmd_edit_title(cmd_ctx_t *ctx) {
    int num = ctx->curr;
    char buf[PATHLEN];
    assert(0 <= num && num < nbrdsize);
    if ((nbrd[num].myattr & NBRD_FOLDER)) {
        fav_type_t *ft = getfolder(nbrd[num].bid);
        if (!ft)
            return 0;
        STRLCPY(buf, get_item_title(ft));
        getdata_buf(b_lines - 1, 0, "請修改名稱: ", buf, FAV_FOLDER_TITLE_LEN + 1, DOECHO);
        fav_set_folder_title(ft, buf);
        brdnum = -1;
        ctx->reload = true;
    }
    return 0;
}

static int
fav_cmd_backup(cmd_ctx_t *ctx) {
    char c;
    brdnum = -1;
    ctx->reload = true;
    if (get_current_fav() != get_fav_root()) {
        vmsg("請到我的最愛最上層執行本功能");
        return 0;
    }
    c = vans("請選擇 2)備份我的最愛 3)取回最愛備份 [Q]");
    if (!c || vans("確定嗎 [y/N] ") != 'y')
        return 0;
    AUTO_USERFILE(fname, FAV);
    AUTO_STR(buf, "%s.bak", fname);
    if (c == '2') {
        fav_save();
        Copy(fname, buf);
    } else if (c == '3') {
        if (!dashf(buf)) {
            vmsg("你沒有備份你的最愛喔");
            return 0;
        }
        Copy(buf, fname);
        fav_free();
        fav_load();
    }
    return 0;
}

static int
fav_cmd_add_board(cmd_ctx_t *ctx) {
    boardlist_ctx_t *cx = (boardlist_ctx_t *)ctx->priv;
    choose_board_add_favorite(ctx->key, brdnum, &ctx->curr, cx->keyword);
    brdnum = -1;
    ctx->reload = true;
    return 0;
}

static const cmd_t myfav_cmds[] = {
    { 'a', "增加看板", "輸入看板名稱加入最愛", fav_cmd_add_board, PERM_BASIC, CMD_PRIO_HIGH },
    { 'A', NULL, NULL, fav_cmd_add_board, PERM_BASIC, CMD_PRIO_NONE },
    { 'i', NULL, NULL, fav_cmd_add_board, PERM_BASIC, CMD_PRIO_NONE },
    { 'y', "列出全部", "切換顯示全部看板/我的最愛", fav_cmd_yank, PERM_BASIC, CMD_PRIO_NORM },
    { 'Y', NULL, NULL, fav_cmd_yank, PERM_BASIC, CMD_PRIO_NONE },
    { 'd', "刪除", "從我的最愛移除項目", fav_cmd_toggle_or_del, PERM_BASIC, CMD_PRIO_HIGH, true },
    { 'm', NULL, "將看板加入或移出最愛", fav_cmd_toggle_or_del, PERM_BASIC, CMD_PRIO_NONE, true },
    { 'z', NULL, NULL, fav_cmd_toggle_or_del, PERM_BASIC, CMD_PRIO_NONE, true },
    { 'Z', NULL, NULL, fav_cmd_toggle_or_del, PERM_BASIC, CMD_PRIO_NONE, true },
    { 'g', "新增目錄", "在我的最愛新增子目錄", fav_cmd_add_folder, PERM_BASIC, CMD_PRIO_HIGH },
    { 'G', NULL, NULL, fav_cmd_add_folder, PERM_BASIC, CMD_PRIO_NONE },
    { 'M', "移動位置", "移動最愛項目順序", fav_cmd_move, PERM_BASIC, CMD_PRIO_HIGH, true },
    { 'L', "加分隔線", "新增分隔線或看板連結", fav_cmd_add_line_or_link, PERM_BASIC, CMD_PRIO_LOW },
    { 'T', "改目錄名", "修改最愛子目錄標題", fav_cmd_edit_title, PERM_BASIC, CMD_PRIO_LOW, true },
    { 'K', "備份還原", "備份或還原我的最愛", fav_cmd_backup, PERM_BASIC, CMD_PRIO_LOW },
    { '*', NULL, "反選全部標記", fav_cmd_tag_all, PERM_BASIC, CMD_PRIO_NONE, true },
    { Ctrl('D'), NULL, "刪除所有已標記項目", fav_cmd_del_tagged, PERM_BASIC, CMD_PRIO_NONE },
    { Ctrl('A'), NULL, "將標記項目加入最愛", fav_cmd_add_tagged, PERM_BASIC, CMD_PRIO_NONE },
    { Ctrl('E'), NULL, "清除所有標記", fav_cmd_untag_all, PERM_BASIC, CMD_PRIO_NONE },
    { Ctrl('T'), NULL, NULL, fav_cmd_untag_all, PERM_BASIC, CMD_PRIO_NONE },
    { Ctrl('P'), NULL, "貼上標記看板", fav_cmd_paste_tagged, PERM_SYSOP | PERM_BRD_OR_GROUPOP, CMD_PRIO_NONE },
    { 0, NULL, NULL, NULL, 0, CMD_PRIO_NONE }
};

static const cmd_t board_fav_cmds[] = {
    { 'm', "加入最愛", "將看板加入或移出最愛", fav_cmd_toggle_or_del, PERM_BASIC, CMD_PRIO_HIGH, true },
    { 'M', NULL, NULL, fav_cmd_toggle_or_del, PERM_BASIC, CMD_PRIO_NONE, true },
    { 'z', NULL, NULL, fav_cmd_toggle_or_del, PERM_BASIC, CMD_PRIO_NONE, true },
    { 'Z', NULL, NULL, fav_cmd_toggle_or_del, PERM_BASIC, CMD_PRIO_NONE, true },
    { 'y', "只列最愛", "切換顯示全部看板/我的最愛", fav_cmd_yank, PERM_BASIC, CMD_PRIO_NORM },
    { 'Y', NULL, NULL, fav_cmd_yank, PERM_BASIC, CMD_PRIO_NONE },
    { 'L', NULL, "新增看板連結", fav_cmd_add_line_or_link, PERM_BRD_OR_GROUPOP, CMD_PRIO_NONE },
    { '*', NULL, "反選全部標記", fav_cmd_tag_all, PERM_BASIC, CMD_PRIO_NONE, true },
    { Ctrl('A'), NULL, "將標記項目加入最愛", fav_cmd_add_tagged, PERM_BASIC, CMD_PRIO_NONE },
    { Ctrl('E'), NULL, "清除所有標記", fav_cmd_untag_all, PERM_BASIC, CMD_PRIO_NONE },
    { Ctrl('T'), NULL, NULL, fav_cmd_untag_all, PERM_BASIC, CMD_PRIO_NONE },
    { Ctrl('P'), NULL, "貼上標記看板", fav_cmd_paste_tagged, PERM_SYSOP | PERM_BRD_OR_GROUPOP, CMD_PRIO_NONE },
    { 0, NULL, NULL, NULL, 0, CMD_PRIO_NONE }
};

// Returns: 1 = loaded successfully, 0 = retry loop (continue), -1 = exit loop (break)
static int
board_reload_and_check_empty(char *keyword) {
    load_boards(keyword);
    if (brdnum > 0)
        return 1;

    if (keyword[0] != 0) {
        vmsg("沒有任何看板標題有此關鍵字");
        keyword[0] = 0;
        brdnum = -1;
        return 0;
    }
    if (!IS_LISTING_BRD())
        return 1;
    // Another session may have deleted the group, which is why it is empty;
    // list_groupop_now() says so.
    if (!list_groupop_now(NULL, MODE_GROUP_OP))
        return -1;
    if (paste_taged_brds(class_bid) || m_newbrd(class_bid, 0) == -1)
        return -1;
    brdnum = -1;
    return 0;
}

static int
board_find_first_unread(int num, int total) {
    assert(total <= nbrdsize);
    for (int i = num; i < total; i++) {
        if (nbrd[i].myattr & NBRD_UNREAD)
            return i;
    }
    return num;
}

static int
brdlist_loader(PSB_CTX *ctx)
{
    boardlist_ctx_t *cx = (boardlist_ctx_t *)ctx->cmd.priv;
    cx->layers[0].cmds = IS_LISTING_FAV() ? myfav_cmds : board_fav_cmds;
    ctx->header_lines = IN_CLASSROOT() ? 7 : 3;
    ctx->cmd.caption = brdlist_caption();

    if (brdnum <= 0) {
        while (brdnum <= 0) {
            int status = board_reload_and_check_empty(cx->keyword);
            if (status < 0) {
                ctx->cmd.quit = true;
                return 0;
            }
            if (status > 0)
                break;
        }
        if (*cx->newflag && brdlist_rows() > 0) {
            ctx->cmd.curr = board_find_first_unread(ctx->cmd.curr,
                                                    brdlist_rows());
        }
    }

    ctx->cmd.total = brdlist_rows();
    return 0;
}

static void
choose_board(int newflag)
{
    static int      num = 0;
    char            keyword[SZ_COLS(13)] = "";
    boardlist_ctx_t cx = {
        .num = &num,
        .newflag = &newflag,
        .keyword = keyword,
        .keyword_sz = sizeof(keyword),
    };
    cmd_layer_t layers[] = {
        { myfav_cmds,       &cx },
        { board_admin_cmds, &cx },
        { boardlist_cmds,   &cx },
        { bbs_global_cmds,  NULL },
        { NULL, NULL }
    };
    cx.layers = layers;

    setutmpmode(newflag ? READNEW : READBRD);
    // made a moderator meanwhile: the list commands need the permission
    check_new_perm();
    if (get_fav_root() == NULL) {
        fav_load();
        if (!get_current_fav()) {
            vmsgf("我的最愛載入失敗，請到" BN_BUGREPORT "報告您之前進行了哪些動作，謝謝");
            refresh();
            assert(get_current_fav());
            exit(-1);
        }
    }

    ++choose_board_depth;
    brdnum = 0;
    if (!cuser.userlevel)
        LIST_BRD();

    PSB_CTX psbctx = {
        .cmd = {
            .curr = num,
            .priv = &cx,
            .caption = brdlist_caption(),
        },
        .header_lines = IN_CLASSROOT() ? 7 : 3,
        .footer_lines = 1,
        .cols = BRDLIST_COLS,
        .vcols = newflag ? brdlist_coldefs_unread : brdlist_coldefs,
        .col_paddings = 1,
        .custom_header_columns = IN_CLASSROOT() ? true : false,
        .wrap = true,
        .layers = layers,
        .loader = brdlist_loader,
        .header = brdlist_header,
        .footer = brdlist_footer,
        .renderer = brdlist_renderer,
        .empty_renderer = brdlist_empty_renderer,
        .cursor = brdlist_cursor,
        .cursor_clear = brdlist_cursor_clear,
    };

    psb_main(&psbctx);
    num = psbctx.cmd.curr;

    free(nbrd);
    nbrd = NULL;
    nbrdsize = 0;
    --choose_board_depth;
}

int
Class(void)
{
    init_brdbuf();
    class_bid = 1;
    LIST_BRD();
    choose_board(0);
    return 0;
}

int
TopBoards(void)
{
    init_brdbuf();
    class_bid = -1;
    LIST_BRD();
    choose_board(0);
    return 0;
}

int
Favorite(void)
{
    init_brdbuf();
    class_bid = 0;
    LIST_FAV();
    choose_board(0);
    return 0;
}

int
New(void)
{
    int             mode0 = currutmp->mode;
    int             stat0 = currstat;

    class_bid = 0;
    init_brdbuf();
    choose_board(1);
    currutmp->mode = mode0;
    currstat = stat0;
    return 0;
}

