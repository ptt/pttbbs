
#include "bbs.h"
#include "gem.h"
#include "daemons.h"
#include "activity.h"
#include "content.h"
#include "livepost.h"
#include "comments.h"
#include <arpa/inet.h>

#define WHEREAMI_LEVEL	16

#define NEWIDPOST_LIMIT_DAYS (14)

static int comment(int ent, fileheader_t * fhdr, const char *direct);
static int vote_post(int ent, fileheader_t * fhdr, const char *direct);
static int view_post_votes(int ent, const fileheader_t *fhdr, const char *direct);
static int view_postinfo(int ent, const fileheader_t * fhdr,
                         const char *direct, int crs_ln);

static int bnote_lastbid = -1; // 決定是否要顯示進板畫面的 cache

// comment types (推/噓/→)
//  most people use comments just for one-line reply.
//  so we may change default to (RECTYPE_ARROW)= comment only.
//  however, the traditional behavior (which does not have
//  BRC info for 'new comments available') uses RECTYPE_GOOD.


// Whether the posts of board bid are listed (and searched) by their
// number of comments rather than their score: with ratings
// (CONFIG_RATING, always on with nest.svc), on boards that do not rate
// posts (BRD_SCORE). Without ratings (the files backend), the score of
// the pushes and boos of comments, as PTT always did.
int
board_lists_comments(int bid)
{
    const boardheader_t *bp;

    if (!IS_ENABLED(CONFIG_RATING))
        return 0;
    bp = bid > 0 ? getbcache(bid) : NULL;
    return bp && !(bp->brdattr & BRD_SCORE);
}

/**
 * Test if the fhdr looks like really belong to user
 */
int
is_file_owner(const fileheader_t *fhdr, const userec_t *usr) {
    // XXX there are two known issues here:
    //  1. Anonymous post don't work anymore.
    //  2. People cross-posting (^X) very old post can't own it.
    // Since ptt.cc does not have anonymous boards anymore, these issues are in
    // low priority.  Sites using anonymous boards can fix on your own.
    if (strcmp(fhdr->owner, usr->userid) != EQUSTR)
        return 0;

    // deal with the format M.TIMESTAMP, return as 0 if unknown
    if (strlen(fhdr->filename) > 3) {
        time4_t ts = get_fhdr_stamp_ts(fhdr->filename);
        if (ts && time4_ge(ts, usr->firstlogin))
            return 1;
    }
    return 0;
}

int
is_file_owner_id(const fileheader_t *fhdr, const char *userid) {
    userec_t xuser;
    if (getuser(userid, &xuser) <= 0)
        return 0;
    return is_file_owner(fhdr, &xuser);
}

// The account that wrote fhdr, or 0 if it is gone: expired IDs and their
// user slots are given to new accounts, which must not get the mail, fees
// or bad posts of the old posts.
int
get_post_author_uid(const fileheader_t *fhdr)
{
    userec_t xuser;
    time4_t posted = get_fhdr_stamp_ts(fhdr->filename);
    // An anonymous post keeps its author in multi.anon_uid.
    int uid = (fhdr->filemode & FILE_ANONYMOUS) ?
        (int)fhdr->multi.anon_uid : searchuser(fhdr->owner, NULL);

    if (uid <= 0 || passwd_query(uid, &xuser) < 0 || !xuser.userid[0] ||
        !posted || time4_lt(posted, xuser.firstlogin))
        return 0;
    return uid;
}

/* query money by fileheader pointer.
 * return <0 if money is not valid.
 */
int
query_file_money(const fileheader_t *pfh)
{
    if(pfh->filemode & INVALIDMONEY_MODES || pfh->multi.money > VALID_POST_MONEY)
	return -1;

    return pfh->multi.money;
}

// The file to read post fh of board from, as bof gives it (up to date);
// where it would be if bof cannot tell (e.g. it is gone).
void
post_file_of(const char *board, const fileheader_t *fh, char *path, size_t sz)
{
    AUTO_BFILE(dir, board, FN_DIR);
    bof_post_ref_t ref = {
        .community = board, .bbs_dir = dir, .bbs_header = fh,
    };
    if (bof_bbs_get_post_file(&ref, path, sz) != BOF_OK)
        snprintf(path, sz, "boards/%c/%s/%s", board[0], board, fh->filename);
}

// What the board keeps beside a post's record when the record changed: the
// search cache expires, and search.svc gets the score.
void
post_record_changed(const char *direct, int ent, const fileheader_t *fhdr)
{
    if (currstat != RMAIL && currbid > 0) {
	boardheader_t *bp = getbcache(currbid);
	if (bp) {
	    syncnow();
	    bp->SRexpire = time4_next(bp->SRexpire, now);
	}
	search_svc_hint_comment(direct, currbid, ent, fhdr);
    }
}

// The bof reference of the post fhdr at position ent of direct, and the
// actor (the current user), for calling bof.
static bof_post_ref_t
bof_ref(const char *direct, int ent, const fileheader_t *fhdr)
{
    bof_post_ref_t ref = {
        .community = currboard, .bbs_dir = direct, .bbs_index = ent,
        .bbs_header = fhdr,
    };
    return ref;
}

static bof_actor_t
bof_me(void)
{
    return mbbsd_actor(currboard, false);
}

static void
check_locked(fileheader_t *fhdr)
{
    if (currstat == RMAIL)
	return;
    if (!currboard[0] || currbid <= 0)
	return;
    if (!(fhdr->filemode & FILE_SOLVED))
	return;
    if (!(fhdr->filemode & FILE_MARKED))
	return;

#ifdef ALERT_M_PLUS_L
    {
        VREFSCR scr;
        static char did_prompt = 0;

        if (did_prompt)
            return;

        scr = vscr_save();
        vs_hdr("結案並停止回應");
        move(5, 0);
        outs("  請注意，本功能 (m+L) 是「結案並終止回應」(禁回文" COMMENT_STR ")，\n"
             "  一直都不是「鎖定文章(變唯讀)」。"
             "正牌「鎖定文章」是只有站長可用的 ^E。\n\n"
             "  所以終止回應後使用者仍可修改此檔。\n\n"
             "  未來我們會考慮是否該修改讓 m+L 有鎖定的能力，"
             "但短期內此行為不會改變。\n\n"
             "  請勿再提報此項為「鎖定有 bug」, 謝謝\n\n"
             ANSI_COLOR(1;31)
             "  另外，此功能目前有同步問題，"
             "已在線上的板友在離開看板前都有機會回應/" COMMENT_STR "。\n"
             ANSI_RESET
             );
        did_prompt = 1;
        pressanykey();
        vscr_restore(scr);
    }
#endif
}

/* hack for listing modes */
enum LISTMODES {
    LISTMODE_DATE = 0,
    LISTMODE_MONEY,
};
static int currlistmode = LISTMODE_DATE;

#define IS_LISTING_MONEY \
	(currlistmode == LISTMODE_MONEY || \
	 ((currmode & MODE_SELECT) && (currsrmode & RS_MONEY)))

/* What the score column of the post list shows: the board default
 * (board_lists_comments()), the score (V), or the number of comments (C).
 * Kept for the session like currlistmode, switched from Q. */
enum SCORE_LISTMODES {
    SCORE_LISTMODE_DEFAULT = 0,
    SCORE_LISTMODE_SCORE,
    SCORE_LISTMODE_COMMENTS,
};
static int currscorelistmode = SCORE_LISTMODE_DEFAULT;

// The color digit of a comment count shown as the hot mark: red, then
// cyan, green, yellow and purple at 10, 30, 60 and 100 times
// MAX_DISPLAY_SCORE. Unlike the board list, no white or blue tier.
static char
hot_comment_color(int n)
{
    if (n >= MAX_DISPLAY_SCORE * 100) return '5'; /* Purple */
    if (n >= MAX_DISPLAY_SCORE * 60)  return '3'; /* Yellow */
    if (n >= MAX_DISPLAY_SCORE * 30)  return '2'; /* Green */
    if (n >= MAX_DISPLAY_SCORE * 10)  return '6'; /* Cyan */
    return '1';                                   /* Red */
}

int
post_list_shows_comments(void)
{
    if (!IS_ENABLED(CONFIG_RATING))
        return 0;
    if (currscorelistmode == SCORE_LISTMODE_COMMENTS)
        return 1;
    if (currscorelistmode == SCORE_LISTMODE_SCORE)
        return 0;
    return board_lists_comments(currbid);
}

static time4_t  *board_note_time = NULL;

void
set_board(void)
{
    boardheader_t  *bp;
    boardheader_t   bh;

    bp = getbcache(currbid);
    if (!HasBoardPerm(bp)) {
	vmsg("access control violation, exit");
	u_exit("access control violation!");
	exit(-1);
    }

    if (BoardPermNeedsSysopOverride(bp))
 	vmsg("進入未經授權看板");

    board_note_time = &bp->bupdate;

    if (get_boardheader(&bh, currbid) <= 0)
        bh = *bp;

    if (!does_board_have_bm(&bh)) {
	if (bh.moderator_notes[0]) {
	    SNPRINTF(currBM, "板主:%s", bh.moderator_notes);
	    mbs_safe_trim(currBM);
	} else
	    strcpy(currBM, "徵求中");
    } else {
	/* calculate with other title information */
	int l = 0;

	char bm_buf[BOARD_MODERATORS_FORMAT_SIZE];
	board_format_moderators(&bh, bm_buf, sizeof(bm_buf));
	if (bh.moderator_notes[0])
	    SNPRINTF(currBM, "板主:%s/%s", bm_buf, bh.moderator_notes);
	else
	    SNPRINTF(currBM, "板主:%s", bm_buf);
	// currBM may cut the last multibyte character in half.
	mbs_safe_trim(currBM);
	l += stream_width(bh.desc);
	l += 8 + stream_width(currboard); /* trailing stuff */
	l += stream_width(bh.brdname);
	l = t_columns - l - stream_width(currBM);

#ifdef _DEBUG
	{
	    char buf[PATHLEN];
	    sprintf(buf, "title=%d, brdname=%d, currBM=%d, t_c=%d, l=%d",
		    strlen(bp->title), strlen(bp->brdname),
		    strlen(currBM), t_columns, l);
	    vmsg(buf);
	}
#endif

	if(l < 0 && ((l += stream_width(currBM)) > 7))
	{
	    // Cut by display columns without splitting a multibyte character.
	    int off = stream_col_offset(l - 2, currBM, NULL);
	    currBM[off] = 0;
	    strlcat(currBM, "..", sizeof(currBM));
	}
    }

    /* init basic perm, but post perm is checked on demand */
    currmode = (currmode & (MODE_DIRTY | MODE_GROUP_OP | MODE_GROUP_LEAD)) | MODE_STARTED;
    // Group-op and group-lead modes hold only inside the groups giving them.
    groupop_set_board(currbid);
    // The moderator mode is bof's (bof_bbs_may_moderate()): board admins,
    // the moderators, and on a board with none the ops of the groups above
    // it, as for any client of bof, not only when entered from their groups.
    {
	bof_person_t me = mbbsd_person();
	bof_community_t c;
	if (bof_bbs_get_community_at(currbid, &c) == BOF_OK &&
	    bof_bbs_may_moderate(&me, &c))
	    currmode |= MODE_BM;
    }
}

#ifdef QUERY_ARTICLE_URL


static int
IsBoardForWeb(const boardheader_t *bp) {
    if (!bp || !IS_OPENBRD(bp))
        return 0;
    if (strcmp(bp->brdname, BN_ALLPOST) == 0)
	return 0;
    return 1;
}

static int
GetWebUrl(const boardheader_t *bp, const fileheader_t *fhdr, char *buf,
          size_t szbuf)
{
    const char *folder = bp->brdname, *fn = fhdr->filename, *ext = ".html";

#ifdef USE_AID_URL
    char aidc[32] = "";
    aidu_t aidu = fn2aidu(fhdr->filename);
    if (!aidu)
	return 0;

    aidu2aidc(aidc, aidu);
    fn = aidc;
    ext = "";
#endif

    if (!fhdr || !*fhdr->filename || *fhdr->filename == 'L' ||
        *fhdr->filename == '.')
	return 0;

    return snprintf(buf, szbuf, URL_PREFIX "/%s/%s%s", folder, fn, ext);
}

#endif // QUERY_ARTICLE_URL

/* Picks up a permission change that someone else made (ALERT_PWD_PERM). */
void
check_new_perm(void)
{
    if (!ISNEWPERM(currutmp))
	return;
    if (IS_ENABLED(CONFIG_DEBUG))
	file_appendf("log/newperm.log",
		"%-13s: reloaded perm %s\n",
		cuser.userid, Cdate(&now));
    currmode &= ~MODE_POSTCHECKED;
    pwcuReload();
    CLEAR_ALERT_NEWPERM(currutmp);
}

int
CheckModifyPerm(const char **preason)
{
    static time4_t last_chk_time = 0x0BAD0BB5; /* any magic number */
    static int last_board_index = 0; /* for speed up */
    static const char *last_reason = NULL;
    int valid_index = 0;
    boardheader_t *bp = NULL;

    assert(preason);

    // check if my own permission is changed.
    check_new_perm();

    if (currmode & MODE_POSTCHECKED)
    {
        // if board is different, rebuild cache
        if (currbid != last_board_index) {
            if (IS_ENABLED(CONFIG_DEBUG))
                log_filef("log/reload_board_perm.log",
                          "%-13s: reload board perm (curr=%d, last=%d)\n",
                          cuser.userid, currbid, last_board_index);
            currmode &= ~MODE_POSTCHECKED;
            last_board_index = 0;
        }

	/* checked? let's check if perm reloaded or board changed*/
	if (last_board_index < 1 || last_board_index > SHM->Bnumber)
	{
	    /* invalid board index, refetch. */
	    last_board_index = getbnum(currboard);
	    valid_index = 1;
	}
	assert(0<=last_board_index-1 && last_board_index-1<MAX_BOARD);
	bp = getbcache(last_board_index);

	if(bp->perm_reload != last_chk_time)
	    currmode &= ~MODE_POSTCHECKED;
    }

    if (!(currmode & MODE_POSTCHECKED))
    {
	if(!valid_index)
	{
	    last_board_index = getbnum(currboard);
	    bp = getbcache(last_board_index);
	}
	last_chk_time = bp->perm_reload;
	currmode |= MODE_POSTCHECKED;

	// vmsg("reload board postperm");

        last_reason = postperm_msg(currboard);
        *preason = last_reason;

	if (last_reason) {
            currmode &= ~MODE_POST;
            return 0;
        } else {
	    currmode |= MODE_POST;
	    return 1;
	}
    }
    *preason = last_reason;
    return (currmode & MODE_POST);
}

/* check post perm on demand, no double checks in current board
 * currboard MUST be defined!
 * XXX can we replace currboard with currbid ? */
int CheckPostPerm2(const char **preason) {
    const char *garbage = NULL;
    if (!preason)
        preason = &garbage;

    return CheckModifyPerm(preason);
}

int
CheckPostPerm(void)
{
    return CheckPostPerm2(NULL);
}


// Why the current user may not post in board bid by its limits (NULL if
// they may), by the rules bof keeps for any user interface.
char* get_board_restriction_reason(int bid, size_t sz_msg, char *msg)
{
    bof_person_t me = mbbsd_person();
    bof_community_t c;
    boardheader_t *bp;

    assert(0<=bid-1 && bid-1<MAX_BOARD);
    bp = getbcache(bid);
    // By its place: no search by name, nor the ID, which it does not need.
    if (bof_bbs_get_community_at(bid, &c) != BOF_OK ||
        bof_bbs_post_restriction(&me, &c, NULL) == BOF_OK)
	return NULL;
    // In the words of the BBS, with the numbers.
    return get_restriction_reason(
        cuser.numlogindays, cuser.badpost,
        bp->post_limit_logins, bp->post_limit_badpost,
        sz_msg, msg);
}

int CheckPostRestriction(int bid) {
    char garbage[256];
    return get_board_restriction_reason(bid, sizeof(garbage), garbage) == NULL;
}


// Kept const to stay in .rodata / .data.rel.ro and avoid dirtying .data RSS.
#if IS_ENABLED(CONFIG_RATING)
#define BBS_COL_SCORE "  推"
#else
#define BBS_COL_SCORE "    "
#endif
static const VCOL bbs_coldefs[] = {
    {"", 1, 1, 100},
    {"  編號", 6, 6, 20},
    {BBS_COL_SCORE, 4, 4, 90},
    {"日 期", 6, 6, 70},
    {"作  者       ", 13, 13, 80},
    {"文  章  標  題", 16, TTLEN + 1, 100},
    {0},
};
static const VCOL bbs_coldefs_money[] = {
    {"", 1, 1, 100},
    {"  編號", 6, 6, 20},
    {BBS_COL_SCORE, 4, 4, 90},
    {"價 格", 6, 6, 70},
    {"作  者       ", 13, 13, 80},
    {"文  章  標  題", 16, TTLEN + 1, 100},
    {0},
};
// When the score column shows the number of comments.
static const VCOL bbs_coldefs_comments[] = {
    {"", 1, 1, 100},
    {"  編號", 6, 6, 20},
    {"    ", 4, 4, 90},
    {"日 期", 6, 6, 70},
    {"作  者       ", 13, 13, 80},
    {"文  章  標  題", 16, TTLEN + 1, 100},
    {0},
};
static const VCOL bbs_coldefs_money_comments[] = {
    {"", 1, 1, 100},
    {"  編號", 6, 6, 20},
    {"    ", 4, 4, 90},
    {"價 格", 6, 6, 70},
    {"作  者       ", 13, 13, 80},
    {"文  章  標  題", 16, TTLEN + 1, 100},
    {0},
};
#define BBS_COLS (ARRAY_SIZE(bbs_coldefs) - 1)

static void
readtitle(PSB_CTX *ctx)
{
    boardheader_t  *bp;
    boardheader_t   bh;
    const char     *brd_title;

    assert(0<=currbid-1 && currbid-1<MAX_BOARD);
    bp = getbcache(currbid);
    if (get_boardheader(&bh, currbid) <= 0)
        bh = *bp;

    if(bp->npolls != 2 && bp->npolls)
	brd_title = "本看板進行投票中";
    else
	brd_title = bh.desc;

    redraw_title(currBM, brd_title);
    move(vs_row_line(VS_COL_HEADER), 0);
    if (ctx) {
        ctx->cols = BBS_COLS;
        int by_comments = post_list_shows_comments();
        if (IS_LISTING_MONEY)
            ctx->vcols = by_comments ? bbs_coldefs_money_comments :
                                       bbs_coldefs_money;
        else
            ctx->vcols = by_comments ? bbs_coldefs_comments : bbs_coldefs;
        ctx->col_paddings = 1;
        if (bp->brdattr & BRD_COOLDOWN) {
            SNPRINTF(ctx->col_header_right, "[靜] ");
        } else {
            int nuser = SHM->bcache[currbid - 1].nuser;
            if (nuser < 1) nuser = 1;
            SNPRINTF(ctx->col_header_right, "人氣:%d ", nuser);
        }
    }
}

static int
is_tn_announce(const char *title)
{
    return strncmp(title, TN_ANNOUNCE, strlen(TN_ANNOUNCE)) == 0;
}

static int
is_tn_allowed(const char *title)
{
    // TN_ANNOUNCE is prohibited for non-BMs
    if (CBRD_IS_BM() || HasUserPerm(PERM_SYSOP) ||
	HasUserPerm(PERM_ACCOUNTS | PERM_BOARDS | PERM_BBSADM |
		    PERM_VIEWSYSOP| PERM_POLICE_MAN))
	return 1;

    // Note: 關於 subgroup op 的判定目前也是一團糟 - 小組長要從自己的分類
    // 進去才會有 CBRD_IS_GROUP_OP(). 不過反正小組長跟群組長的人沒那麼多，就開放他們
    // always 可以使用 TN_ANNOUNCE 吧。
    if (HasUserPerm(PERM_GROUP_LEAD) ||
	HasUserPerm(PERM_GROUP_OP))
	return 1;

    if (is_tn_announce(title))
	return 0;
    return 1;
}

static void
tn_safe_strip(char *title)
{
    // Strip repeatedly so a stacked prefix cannot leave one behind.
    while (!is_tn_allowed(title)) {
	assert(is_tn_announce(title));
	memmove(title, title + strlen(TN_ANNOUNCE),
		strlen(title) - strlen(TN_ANNOUNCE)+1);
    }
}

static void
readdoent(int num, fileheader_t *ent, PSB_CTX *ctx)
{
    int  type = ' ', title_type = SUBJECT_NORMAL;
    const char *title;
    char *mark, color, special = 0, isonline = 0, recom[8];
    char *typeattr = "";
    char isunread = 0, oisunread = 0;

    ent->title[sizeof(ent->title) - 1] = 0;
    mbs_sanitize(ent->title, sizeof(ent->title));

    // TODO maybe we should also check .filename because admin can't change that
    char iscorpse = IS_ENABLED(CONFIG_SAFE_ARTICLE_DELETE) &&
	(ent->owner[0] == '-') && (ent->owner[1] == 0);

    if (iscorpse) {
#ifdef COLORIZED_SAFEDEL
	char col_num[32];
	SNPRINTF(col_num, "%7d", num);
	char col_date[32];
	SNPRINTF(col_date, ANSI_COLOR(1;30) "%s" ANSI_RESET, ent->date);
	char col_author[64];
	SNPRINTF(col_author, ANSI_COLOR(1;30) "%s" ANSI_RESET, ent->owner);
	char col_title[512];
	SNPRINTF(col_title, ANSI_COLOR(1;30) "╳ %s" ANSI_RESET, ent->title);
	render_columns(ctx, "", col_num, "    ", col_date, col_author, col_title);
	return;
#else // COLORIZED_SAFEDEL
        oisunread = isunread = 0;
#endif // COLORIZED_SAFEDEL
    } else
    oisunread = isunread =
	brc_unread(currbid, ent->filename, ent->modified);

    // handle 'type'
    type = isunread ? '+' : ' ';
    if (isunread == 2) type = '~';

    if (ent->filemode & FILE_MARKED) // marks should be visible to everyone.
    {
	if(ent->filemode & FILE_SOLVED)
	    type = '!';
	else if (isunread == 0)
	    type = 'm';
	else if (isunread == 1)
	    type = 'M';
	else if (isunread == 2)
	    type = '=';
    }
    else if (ent->filemode & FILE_SOLVED)
    {
	type = (type == ' ') ? 's': 'S';
    }

    // tag should override everything
    if (((currstat & RMAIL) && TagBoard == 0) ||
	(!(currstat & RMAIL) && TagBoard == currbid))
	if (FindTaggedItem(ent))
	    type = 'D';

    // the only special case: ' ' with isunread == 2,
    // change to '+' with gray attribute.
    if (type == ' ' && oisunread == 2)
    {
	typeattr = ANSI_COLOR(1;30);
	type = '+';
    }

    title =  subject_ex(ent->title, &title_type);

    if (ent->filename[0] == 'L')
        title_type = SUBJECT_LOCKED;

    if (iscorpse)
	color = '0', mark = "□";
        // color = '0', mark = "╳";
    else
    if (ent->filemode & FILE_PETITION)
	color = '2', mark = "ˇ";
    else switch(title_type) {
        case SUBJECT_REPLY:
            color = '3', mark = "R:";
            break;
        case SUBJECT_FORWARD:
            color = '6', mark = "轉";
            break;
        case SUBJECT_LOCKED:
            color = '5', mark = "鎖";
            break;
        case SUBJECT_NORMAL:
        default:
            color = '1', mark = "□";
            break;
    }

    // TN_ANNOUNCE: [公告]
    if (title[0] == '[' && is_tn_announce(title))
	special = 1;

    isonline = query_online(ent->owner);

    // The score, or the number of comments (post_list_shows_comments()).
    int by_comments = post_list_shows_comments();
    int score = FHDR_SCORE(ent);
    if (title_type == SUBJECT_LOCKED)
        STRLCPY(recom, "0m--");
    else if (ent->filemode & FILE_SUSPICIOUS)
        STRLCPY(recom,"0m  ");
    else if (by_comments) {
        int n = (int)ent->comments;
        if (n >= MAX_DISPLAY_SCORE)
            sprintf(recom, "%cm爆", hot_comment_color(n));
        else if (n > 9)
            sprintf(recom, "3m%2d", n);
        else if (n > 0)
            sprintf(recom, "2m%2d", n);
        else
            STRLCPY(recom, "0m  ");
    }
    else if(score >= MAX_DISPLAY_SCORE)
	  strcpy(recom,"1m爆");
    else if(score>9)
	  sprintf(recom,"3m%2d",score);
    else if(score>0)
	  sprintf(recom,"2m%2d",score);
    else if(score <= -MAX_DISPLAY_SCORE)
	  sprintf(recom,"0mXX");
    else if(score<-10)
	  sprintf(recom,"0mX%d",-score);
    else STRLCPY(recom, "0m  ");

    /* start printing */
    char col_num[32];
    if ((ent->filemode & FILE_BOTTOM) && !(currmode & MODE_SELECT)) {
        SNPRINTF(col_num, " " ANSI_COLOR(1;33) "  ★ " ANSI_RESET);
    } else {
        SNPRINTF(col_num, "%6d", num);
    }

    char col_recom[32];
    SNPRINTF(col_recom, " %s%c" ESC_STR "[0;1;3%4.4s" ANSI_RESET,
             typeattr, type, recom);

    char col_date[32];
    if (IS_LISTING_MONEY) {
        int m = query_file_money(ent);
        if (m < 0)
            SNPRINTF(col_date, " ---- ");
        else
            SNPRINTF(col_date, "%5d ", m);
    } else {
        if (IS_ENABLED(CONFIG_COLORDATE)) {
            SNPRINTF(col_date, ANSI_COLOR(%d) "%-6.5s" ANSI_RESET,
                     (ent->date[3] + ent->date[4]) % 7 + 31, ent->date);
        } else {
            SNPRINTF(col_date, "%-6.5s", ent->date);
        }
    }

    char col_author[64];
    SNPRINTF(col_author, "%s%s%s%s",
             isonline ? ANSI_COLOR(1) : "",
	     (ent->filemode & FILE_SUSPICIOUS) ? ANSI_COLOR(1;30) : "",
             ent->owner,
             isonline || (ent->filemode & FILE_SUSPICIOUS)? ANSI_RESET : "");

    char col_title[512];
    if (strcmp(currtitle, title) == 0) {
        SNPRINTF(col_title, ANSI_COLOR(1;3%c) "%s %s" ANSI_RESET,
		(ent->filemode & FILE_SUSPICIOUS) ? '0' :
                 color, mark, title);
    } else {
        if (special) {
            int len_announce = strlen(TN_ANNOUNCE);
            title += len_announce;
            SNPRINTF(col_title, "%s " ANSI_COLOR(1) "%s" ANSI_RESET "%s",
                     mark, TN_ANNOUNCE, title);
        } else {
            SNPRINTF(col_title, "%s %s", mark, title);
        }
    }

    render_columns(ctx, "", col_num, col_recom, col_date, col_author, col_title);
}

int
whereami(void)
{
    boardheader_t  *bh, *p[WHEREAMI_LEVEL];
    char category[sizeof(bh->desc)] = "", *pcat;
    int             i, j;
    int bid = currbid;
    int total_boards;

    if (!bid)
	return 0;

    move(1, 0);
    clrtobot();
    assert(0<=bid-1 && bid-1<MAX_BOARD);
    bh = getbcache(bid);
    p[0] = bh;
    for (i = 0, total_boards = num_boards();
         i+1 < WHEREAMI_LEVEL && p[i]->parent>1 && p[i]->parent < total_boards;
         i++)
	p[i + 1] = getbcache(p[i]->parent);
    j = i;
    char bm_buf[BOARD_MODERATORS_FORMAT_SIZE];
    prints("我在哪?\n%-40.40s %.13s\n", p[j]->desc, board_format_moderators(p[j], bm_buf, sizeof(bm_buf)));
    for (j--; j >= 0; j--)
	prints("%*s %-13.13s %-37.37s %.13s\n", (i - j) * 2, "",
	       p[j]->brdname, p[j]->desc,
	       board_format_moderators(p[j], bm_buf, sizeof(bm_buf)));

    move(b_lines - 2, 0);
    STRLCPY(category, p[i]->desc);
    if ((pcat = strchr(category, ' ')) != NULL)
        *pcat = 0;
    prints("位置: ");
    for (j = i; j >= 0; j--)
        prints("%s%s ",
               (j == i) ? category: p[j]->brdname,
               j ? " >": "");

    pressanykey();
    return FULLUPDATE;
}


/* The board 's' chose in a board's list or its post reader. Read() enters it
 * once that list has closed, for a list of its own: entering it right there
 * would change the board under the list, set up for the old one (its board,
 * position, search), or under whatever else the reader was opened from. */
static char read_next[BRDNAME_SIZE];

/* 's' in a board's list or its post reader: chooses another board to read,
 * closing the list if it can be entered. */
static int
select_board_to_read(void)
{
    char            bname[BRDNAME_SIZE];

    setutmpmode(SELECT);
    move(0, 0);
    clrtoeol();
    // bname must be the array itself: CompleteBoard() takes sizeof(bname).
    CompleteBoard(MSG_SELECT_BOARD, bname);
    // As do_select(), quietly stay if it can't be entered.
    if (board_enterable(bname) < 0)
	return FULLUPDATE;
    STRLCPY(read_next, bname);
    return DOQUIT;
}

static int
do_select(void)
{
    char            bname[BRDNAME_SIZE];

    setutmpmode(SELECT);
    move(0, 0);
    clrtoeol();
    CompleteBoard(MSG_SELECT_BOARD, bname);

    if(enter_board(bname) < 0)
	return FULLUPDATE;

    move(1, 0);
    clrtoeol();
    return NEWDIRECT;
}

// Removes the other copy of a deleted post (see bof_bbs_remove_crosspost()):
// the original when sysops delete a copy in an aggregate board (e.g. for
// crossposting against the rules), or else the copy in ALLPOST.
static void
deleteCrossPost(const fileheader_t *fhdr, const char *bname)
{
    char origin[IDLEN + 1];
    bof_actor_t me = bof_me();
    bof_post_result_t res;

    if (!fhdr || !fhdr->filename[0])
        return;

    if (bof_bbs_is_aggregate(bname)) {
        int bid;
        boardheader_t *bp;

        if (!bof_bbs_crosspost_origin(fhdr, origin, sizeof(origin)) ||
            (bid = getbnum(origin)) <= 0 || !(bp = getbcache(bid)))
            return;
        AUTO_BDIR(dir, origin);
        bof_bbs_remove_crosspost_t req = {
            .community = origin, .bbs_dir = dir,
            .bbs_header = fhdr,
            .bbs_keep_record = IS_ENABLED(CONFIG_SAFE_ARTICLE_DELETE) &&
                               bp->nuser >= SAFE_ARTICLE_DELETE_NUSER,
            .reason = "Cross-Post(系統警察刪除)",
        };
        if (bof_bbs_remove_crosspost(&me, &req, &res) == BOF_OK)
            setbtotal(bid);
    } else if (!IS_ENABLED(CONFIG_LIVE_ALLPOST)) {
        // Only the file: the record goes when ALLPOST is cleared by cron.
        // With CONFIG_LIVE_ALLPOST there are no files.
        AUTO_BDIR(dir, BN_ALLPOST);
        bof_bbs_remove_crosspost_t req = {
            .community = BN_ALLPOST, .bbs_dir = dir,
            .bbs_header = fhdr, .bbs_content_only = 1,
        };
        bof_bbs_remove_crosspost(&me, &req, &res);
    }
}

void
delete_allpost(const char *userid)
{
    fileheader_t recs[64];
    bof_actor_t me = bof_me();
    bof_post_result_t res;

    if(!userid) return;

    // The posts of userid in ALLPOST, a page at a time through bof.
    AUTO_BDIR(bdir, BN_ALLPOST);
    bof_get_posts_t req = {
        .community = BN_ALLPOST, .bbs_dir = bdir, .bbs_start = 1,
        .limit = ARRAY_SIZE(recs),
    };
    bof_get_posts_response_t got = { .posts = recs };
    while (bof_get_posts(&req, &got) == BOF_OK && got.count > 0) {
        for (int i = 0; i < got.count; i++) {
            if (strcmp(recs[i].owner, userid))
                continue;
            deleteCrossPost(&recs[i], BN_ALLPOST);
            // Only the content; the record goes when ALLPOST is cleared
            // weekly. With CONFIG_LIVE_ALLPOST there are no files.
            if (IS_ENABLED(CONFIG_LIVE_ALLPOST))
                continue;
            bof_bbs_remove_crosspost_t rm = {
                .community = BN_ALLPOST, .bbs_dir = bdir,
                .bbs_header = &recs[i], .bbs_content_only = 1,
            };
            bof_bbs_remove_crosspost(&me, &rm, &res);
        }
        req.bbs_start += got.count;
    }
}

/* ----------------------------------------------------- */
/* 發表、回應、編輯、轉錄文章                            */
/* ----------------------------------------------------- */
static int
solveEdFlagByBoard(const char *bn, int flags)
{
    if (
#ifdef BN_BBSMOVIE
	    strcmp(bn, BN_BBSMOVIE) == 0 ||
#endif
#ifdef BN_TEST
	    strcmp(bn, BN_TEST) == 0 ||
#endif
	    0
	)
    {
	flags |= EDITFLAG_UPLOAD | EDITFLAG_ALLOWLARGE;
    }
    return flags;
}

void
do_reply_title(int row, const char *title, const char *prefix,
               char *result, int len) {
    char ans[4];
    char tmp_title[STRLEN];

    SNPRINTF(tmp_title, "%s %s", prefix ? prefix : "", subject(title));
    if (len > TTLEN)
        len = TTLEN;
    tmp_title[len - 1] = '\0';
    mbs_safe_trim(tmp_title);
    strlcpy(result, tmp_title, len);

    mvouts(row++, 0, "原標題: "); outs(result);
    getdata(row, 0, "採用原標題[Y/n]? ", ans, 3, LCECHO);
    if (ans[0] == 'n')
	getdata_str(row, 0, "新標題：", result, len, DOECHO, result);

}

void
log_crosspost_in_allpost(const char *brd, const fileheader_t *postfile) {
    char genbuf[PATHLEN];
    fileheader_t fh;
    // '…' appears for t_columns-33.
    int  len = 42-strlen(brd);
    const char *title = subject(postfile->title);
    int bid = getbnum(BN_ALLPOST), brd_id = getbnum(brd);
    if(bid <= 0 || bid > MAX_BOARD)
        return;
    if(brd_id <= 0 || brd_id > MAX_BOARD)
        return;

    // don't log when brd is a hidden board.
    if (!IS_OPENBRD(getbcache(brd_id)))
        return;

    memcpy(&fh, postfile, sizeof(fileheader_t));
    fh.filemode = FILE_LOCAL;
    fh.modified = now;
    STRLCPY(fh.owner, cuser.userid);
    strlcpy(genbuf, title, len + 1);
    if ((int)strlen(title) > len) {
        genbuf[len-2] = 0;
        mbs_safe_trim(genbuf);
        strcat(genbuf, "…");
    }
    SNPRINTF(fh.title, "%s %-*.*s(%s)", str_forward, len, len, genbuf, brd);

    if (PostAddRecord(BN_ALLPOST, &fh, NULL) != -1) {
	SHM->lastposttime[bid - 1] = now;
	touchbpostnum(bid, 1);
    }
}

void
dbcs_safe_trim_title(char *output, const char *title, int len) {
    if ((int)strlen(title) > len) {
        snprintf(output, len + 1, "%-*.*s", len - 2, len - 2, title);
        mbs_safe_trim(output);
        strlcat(output, "…", len + 1);
        while ((int)strlen(output) < len)
            strlcat(output, " ", len + 1);
    } else {
        snprintf(output, len + 1, "%-*.*s", len, len, title);
    }
}

// The copy of a new post in brd; from and url: its site signature (see
// bof_create_post_t.bbs_from).
void
do_crosspost(const char *brd, fileheader_t *postfile, const char *fpath,
             const char *from, const char *url)
{
    int             len = 42-strlen(currboard);
    fileheader_t    fh;
    int bid = getbnum(brd);
    const char *title, *prefix = "";
    int title_type = SUBJECT_NORMAL;

    if(bid <= 0 || bid > MAX_BOARD) return;
    title = subject_ex(postfile->title, &title_type);
    switch (title_type) {
        case SUBJECT_REPLY:
            prefix = str_reply;
            break;
        case SUBJECT_FORWARD:
            // is this a real case?
            prefix = str_forward;
            break;
    }

    memcpy(&fh, postfile, sizeof(fileheader_t));
    // The copy drops the modes that make multi something other than money,
    // e.g. the author of an anonymous post.
    if (postfile->filemode & INVALIDMONEY_MODES)
	fh.multi.money = 0;
    AUTO_BFILE(dest_file, brd, postfile->filename);

    if(!strcasecmp(brd, BN_UNANONYMOUS))
       STRLCPY(fh.owner, cuser.userid);

    SNPRINTF(fh.title, "%s%s", prefix, *prefix ? " " : "");
    dbcs_safe_trim_title(fh.title + strlen(fh.title), title, len);
    snprintf(fh.title + strlen(fh.title), sizeof(fh.title) - strlen(fh.title),
             "(%s)", currboard);
    if (dashs(dest_file) > 0) {
        log_filef("log/conflict.log",
                  "%s->%s %s: %s\n",
                  currboard, brd, fh.filename, fh.title);
    }

    fh.filemode = FILE_LOCAL;
    fh.modified = now;
    // The same file name in brd, with the content of fpath (none in a live
    // ALLPOST, which shows the original).
    if ((!IS_ENABLED(CONFIG_LIVE_ALLPOST) || strcmp(brd, BN_ALLPOST) != 0 ?
         PostAddRecordSig(brd, &fh, fpath, from, url) :
         PostAddRecord(brd, &fh, NULL)) != -1) {
	SHM->lastposttime[bid - 1] = now;
	touchbpostnum(bid, 1);
    }
}

int
check_title_change_fee(const fileheader_t *fhdr, const char *new_title)
{
    if (!fhdr || !is_file_owner(fhdr, &cuser))
        return 0;

    if (!new_title || !*new_title || strcmp(new_title, fhdr->title) == 0)
        return 0;

    if (site_is_free_board(currboard) || (currbrdattr & BRD_NOCREDIT))
        return 0;

    int entry_money = query_file_money(fhdr);
    if (entry_money <= 0)
        return 0;

    int max_pay = site_get_max_pay_by_title(new_title);
    if (max_pay >= 0 && max_pay < entry_money)
        return entry_money;

    return 0;
}


static int
calc_post_entropy(const char *fpath, int max)
{
    FILE *fp = fopen(fpath, "r");
    if (!fp)
        return 0;

    int entropy = 0;
    char buf[1024];
    int check_header = 1;

    while (fgets(buf, sizeof(buf), fp) && entropy < max) {
        chomp(buf);

        if (check_header) {
            if (strncmp(buf, STR_AUTHOR1, LEN_AUTHOR1) == 0 ||
                strncmp(buf, STR_AUTHOR2, LEN_AUTHOR2) == 0) {
                while (fgets(buf, sizeof(buf), fp)) {
                    chomp(buf);
                    const char *p = buf;
                    while (*p == ' ' || *p == '\t')
                        p++;
                    if (!*p)
                        break;
                }
                check_header = 0;
                continue;
            }
            check_header = 0;
        }

        for (const char *s = buf; *s; s++) {
            if (!isascii((unsigned char)*s) || isalnum((unsigned char)*s))
                entropy++;
        }
    }
    fclose(fp);

    if (entropy > max)
        entropy = max;
    return entropy;
}

// The money for a new post of board, from its content in fpath: the draft
// written aside (tmp/), as the post is created through bof after its money
// is known (entropy.svc reads the file at the path; it only logs it).
static int
calc_post_money(const char *userid, const char *board, const char *fpath)
{
    if (!fpath || !*fpath || !board || !*board)
        return 0;
    int entropy = -1, money = -1;

    if (IS_ENABLED(CONFIG_ENTROPY_SVC)) {
        AUTO_STR(payload,
                 "{\"action\":\"calc\",\"userid\":\"%s\",\"board\":\"%s\",\"path\":\"%s\"}\n",
                 userid ? userid : "", board ? board : "", fpath);
        char resp[1024];

        if (svc_request(GET_SVC_SOCKET(entropy), payload, resp, sizeof(resp)) > 0) {
            if (strstr(resp, "\"success\":true") != NULL) {
                char *p = strstr(resp, "\"entropy\":");
                if (p)
                    entropy = atoi(p + 10);
                p = strstr(resp, "\"money\":");
                if (p)
                    money = atoi(p + 8);
            }
        }
    }

    if (money >= 0)
        return money;
    if (entropy < 0)
        entropy = calc_post_entropy(fpath, ENTROPY_MAX);
    if (entropy < ENTROPY_MIN_THRESH)
        return 0;
    if (entropy > ENTROPY_MAX)
        entropy = ENTROPY_MAX;
    int m = (int)(entropy * ENTROPY_RATIO + 0.5f);
    return m < 1 ? 1 : m;
}

static int
do_post_article(int edflags)
{
    fileheader_t    postfile;
    char            fpath[PATHLEN];
    int i, j;
    int             ifuseanony;
    int             money = 0;
    char            genbuf[PATHLEN];
    const char	    *owner;
    char            anon_owner[IDLEN + 2];
    char            ctype[8][SZ_COLS(5)] = {"問題", "建議", "討論", "心得",
				   "閒聊", "請益", "情報",
				   "公告" // TN_ANNOUNCE
				  };
    boardheader_t  *bp;
    int             posttype=-1;
    char save_title[STRLEN];
    const char *reason = "無法發文";

    save_title[0] = '\0';

    ifuseanony = 0;
    assert(0<=currbid-1 && currbid-1<MAX_BOARD);
    bp = getbcache(currbid);

    if(!CheckPostPerm2(&reason)) {
	vmsgf("無法發文: %s", reason);
	return READ_REDRAW;
    }

    if (get_board_restriction_reason(currbid, sizeof(genbuf), genbuf))
    {
	vmsgf("未達看板發文限制: %s", genbuf);
	return FULLUPDATE;
    }
    clear();

#ifdef USE_POST_CAPTCHA_FOR_NOREG
#ifndef USE_REMOTE_CAPTCHA
#error "To use USE_POST_CAPTCHA_FOR_NOREG, you must also set USE_REMOTE_CAPTCHA"
#endif
    if (!HasUserPerm(PERM_LOGINOK)) {
	const char *errmsg = remote_captcha();
	if (errmsg) {
	    vmsg(errmsg);
	    return FULLUPDATE;
	}
	clear();
    }
#endif

    if (more(TEMP_BFILE(currboard, FN_POST_NOTE), NA) == -1) {
	more("etc/" FN_POST_NOTE, NA);
    }
    move(19, 0);
    prints("%s於【" ANSI_COLOR(33) " %s" ANSI_RESET " 】 "
	   ANSI_COLOR(32) "%s" ANSI_RESET " 看板\n",
	   "發表文章",
	   currboard, bp->desc);

    if (content_precheck(CONTENT_KIND_POST, NULL))
	return FULLUPDATE;

    if (quote_file[0])
        do_reply_title(20, currtitle, str_reply, save_title,
                       sizeof(save_title));
    else {
	char tmp_title[STRLEN]="";
	move(21,0);
	outs("種類：");
	FILE *fp_pt = fopen(TEMP_BFILE(bp->brdname, FN_POSTTYPE), "r");
	i = 0;
	if (fp_pt) {
	    char linebuf[128];
	    while (i < 8 && fgets(linebuf, sizeof(linebuf), fp_pt)) {
		chomp(linebuf);
		char *p = linebuf;
		while (*p == ' ' || *p == '	') p++;
		if (*p == '#' || *p == '\0') continue;
		char *end = p + strlen(p) - 1;
		while (end > p && (*end == ' ' || *end == '	')) {
		    *end = '\0';
		    end--;
		}
		if (*p == '\0') continue;
		strlcpy(ctype[i], p, sizeof(ctype[i]));
		mbs_safe_trim(ctype[i]);
		i++;
	    }
	    fclose(fp_pt);
	}
	if (i == 0) i = 8;
	for(j=0; j<i; j++)
	    prints("%d.%4.4s ", j+1, ctype[j]);

	do {
	    getdata(21, 6+7*i, TEMPFORMAT(32, "(1-%d或不選)", i), tmp_title, 3, LCECHO);
	    posttype = tmp_title[0] - '1';
	    if (posttype >= 0 && posttype < i)
	    {
		SNPRINTF(tmp_title, "[%s] ", ctype[posttype]);
	    } else {
		tmp_title[0] = '\0';
		posttype=-1;
	    }

	    if (!is_tn_allowed(tmp_title))
	    {
		// XXX the only case now is TN_ANNOUNCE.
		mvouts(22, 0, "抱歉，" TN_ANNOUNCE " 保留給板主使用。\n");
		continue;
	    }
	    break;
	} while (1);

	do {
            int w = DISP_TTLEN + (t_columns - 80);
            // -4: for prefixes
            if (w >= TTLEN - 4)
                w = TTLEN - 4;
	    getdata_buf(22, 0, "標題：", tmp_title, w, DOECHO);
	    strip_control_sequence(tmp_title, tmp_title);

	    if (!is_tn_allowed(tmp_title))
	    {
		// XXX the only case now is TN_ANNOUNCE.
		mvouts(21, 0, "抱歉，" TN_ANNOUNCE " 保留給板主使用。\n");
		tn_safe_strip(tmp_title);
		continue;
	    }
	    break;
	} while (1);

	STRLCPY(save_title, tmp_title);
    }
    if (save_title[0] == '\0')
	return FULLUPDATE;

    if (content_check(CONTENT_KIND_TITLE, NULL, 0, 0, NULL, save_title, NULL))
	return FULLUPDATE;

    setutmpmode(POSTING);

    /* The post is written aside, and created through bof (named then). */
    post_draft_path(fpath, sizeof(fpath));
    memset(&postfile, 0, sizeof(postfile));
    {
        int fd = OpenCreate(fpath, O_WRONLY | O_TRUNC);
        if (fd < 0) {
            vmsg("系統錯誤: 無法寫入檔案。");
            return FULLUPDATE;
        }
        close(fd);
    }
    if (posttype != -1) {
	AUTO_BNFILE(sample_path, bp->brdname, "postsample", posttype);
	if (dashf(sample_path))
	    Copy(sample_path, fpath);
    }

    edflags |= EDITFLAG_ALLOWTITLE | EDITFLAG_SITESIG_APART;
    edflags |= solveEdFlagByBoard(currboard, edflags);
    if (bp->brdattr & BRD_NOSELFDELPOST)
        edflags |= EDITFLAG_WARN_NOSELFDEL;

    // XXX 惡搞的 code。
    if (IS_ENABLED(CONFIG_ANGEL) && HasUserPerm(PERM_ANGEL) && (currbrdattr & BRD_ANGELANONYMOUS))
    {
	currbrdattr |= BRD_ANONYMOUS;
	currbrdattr |= BRD_DEFAULTANONYMOUS;
    };

    content_set_context(CONTENT_KIND_POST, NULL, 0, 0);
    int edit_ret = vedit2(fpath, YEA, save_title, edflags);
    content_set_context(0, NULL, 0, 0);
    if (edit_ret == EDIT_ABORTED) {
	unlink(fpath);
	pressanykey();
	return FULLUPDATE;
    }

    // check TN_ANNOUNCE again for non-BMs...
    tn_safe_strip(save_title);

    /* set owner to Anonymous for Anonymous board */
    /* Ptt and Jaky */
    if (IS_ENABLED(CONFIG_ANONYMOUS) &&
	(currbrdattr & BRD_ANONYMOUS) && strcmp(real_name, "r") != 0) {
	// real_name has no room for the ".", so build the owner separately.
	SNPRINTF(anon_owner, "%s.", real_name);
	owner = anon_owner;
	ifuseanony = 1;
    } else {
	owner = cuser.userid;
    }

    // ---- BEGIN OF MONEY VERIFICATION ----

    if (!ifuseanony &&
        HasBasicUserPerm(PERM_LOGINOK) &&
        !site_is_free_board(currboard) &&
        !(currbrdattr & BRD_NOCREDIT) &&
#ifdef USE_HIDDEN_BOARD_NOCREDIT
        !(currbrdattr & BRD_HIDE) &&
#endif
        does_board_have_bm(bp))
    {
        money = calc_post_money(cuser.userid, currboard, fpath);
        if (money > MAX_POST_MONEY)
            money = MAX_POST_MONEY;
        money = site_get_post_money(money);

        if (money > 0) {
            int post_cap = site_get_post_cap(StatGetDailyPost(), money);
            if (money > post_cap)
                money = post_cap;
        }

        int max_pay = site_get_max_pay_by_title(save_title);
        if (max_pay >= 0 && money > max_pay)
            money = max_pay;
    } else {
        money = 0;
    }

    // also drop for anonymos/bid posts
    if (ifuseanony) {
        postfile.filemode |= FILE_ANONYMOUS;
        postfile.multi.anon_uid = currutmp->uid;
    }
    else
    {
	/* general article */
	postfile.modified = dasht4(fpath);
	postfile.multi.money = money;
    }

    // ---- END OF MONEY VERIFICATION ----

    STRLCPY(postfile.owner, owner);
    STRLCPY(postfile.title, save_title);

    // Named now, so the list stays in the order of time (searches bisect
    // it by the time stamp), and before the content, which may have its
    // address.
    if (bof_bbs_name_post(currboard, &postfile) != BOF_OK) {
        unlink(fpath);
        vmsg("系統錯誤: 無法寫入檔案。");
        return FULLUPDATE;
    }

    // The site signature, given to bof apart from the content.
    char origin_from[STRLEN], url[STRLEN] = "";
    const char *from = NULL;
    if (IS_ENABLED(CONFIG_ORIGIN)) {
        post_origin_from(origin_from, sizeof(origin_from), ifuseanony);
        from = origin_from;
    }
#ifdef QUERY_ARTICLE_URL
    if (!IsBoardForWeb(bp) || !GetWebUrl(bp, &postfile, url, sizeof(url)))
        url[0] = '\0';
#endif

    if (PostAddRecordSig(currboard, &postfile, fpath, from,
                         *url ? url : NULL) == -1)
    {
        vmsg(bof_fail_msg("系統錯誤: 無法寫入檔案。"));
    }
    else
    {
	setbtotal(currbid);

	brc_addlist(postfile.filename, postfile.modified);

        if (IS_OPENBRD(bp)) {
	        if (cuser.numlogindays < NEWIDPOST_LIMIT_DAYS)
            		do_crosspost(BN_NEWIDPOST, &postfile, fpath, from,
                                     *url ? url : NULL);

		if (currbrdattr & BRD_HIDE)
                    do_crosspost(BN_ALLHIDPOST, &postfile, fpath, from,
                                 *url ? url : NULL);
                else {
                    do_crosspost(BN_ALLPOST, &postfile, fpath, from,
                                 *url ? url : NULL);
                }
	}
	outs("順利貼出佈告，");

	// Freeboard/BRD_NOCREDIT check was already done.
	if (!ifuseanony)
	{
            if (money > 0)
	    {
                pay(-money, "%s 看板發文稿酬: %s", currboard, postfile.title);
		pwcuIncNumPost();
		if (money >= DAILY_POST_MIN_MONEY)
		    StatIncDailyPost();
		prints("這是您的第 %d 篇有效文章，獲得稿酬 %d "
                        MONEYNAME "\n", cuser.numposts, money);
		prints("\n (若之後自行或被板主刪文"
                       "則此次獲得的有效文章數及稿酬可能會被回收)\n\n");
	    } else {
#ifdef USE_HIDDEN_BOARD_NOCREDIT
                if (currbrdattr & BRD_HIDE)
                    outs("由於本看板為隱板，為避免遭濫用，發文無任何獎勵。");
                else
#endif
		// no money, no record.
		outs("本篇文章不列入記錄，敬請包涵。");
	    }
	}
	else
	{
	    outs("不列入記錄，敬請包涵。");
	}
	clrtobot();

	/* 回應到原作者信箱 */
        if (edflags & EDITFLAG_KIND_SENDMAIL) {
	    char *str, *msg = NULL;

	    genbuf[0] = 0;
	    // XXX quote_user may contain invalid user, like '-' (deleted).
	    if (is_validuserid(quote_user))
	    {
		sethomepath(genbuf, quote_user);
		if (!dashd(genbuf))
		{
		    genbuf[0] = 0;
		    msg = ERR_UID;
		} else if(is_rejected(quote_user)) {
                    genbuf[0] = 0;
                    msg = "作者拒收";
                }
	    }

	    // now, genbuf[0] = "if user exists".
	    if (genbuf[0])
	    {
                msg = "回應至作者信箱";
                if (save_mailbox(cuser.userid, quote_user, save_title, NULL,
                                 fpath, 0, MAILSEND_FLAG_USER_CONTENT,
                                 NULL) != MAILSEND_OK)
		    msg = ERR_UID;
	    } else if ((str = strchr(quote_user, '.'))) {
                LOG_IF(LOG_CONF_INTERNETMAIL,
                       log_filef("log/internet_mail.log",
                                 "[%s (%s)] %s -> %s: %s\n",
                                 __FUNCTION__,
                                 currboard, cuser.userid, str + 1, save_title));
                msg = "回應至作者外部信箱";
		if ( bsmtp(fpath, save_title, str + 1, NULL) < 0)
		    msg = "作者無法收信";
	    } else {
		// unknown user id
                if (!msg)
                    msg = "作者無法收信";
	    }
	    outs(msg);
	}

	if (currbrdattr & BRD_ANONYMOUS)
            do_crosspost(BN_UNANONYMOUS, &postfile, fpath, from,
                         *url ? url : NULL);
    }
    // The draft: the post and its copies are in their boards now.
    unlink(fpath);
    pressanykey();
    return FULLUPDATE;
}

int new_post() {
    return do_post(EDITFLAG_KIND_NEWPOST);
}

int
do_post(int edflags)
{
    boardheader_t  *bp;
    STATINC(STAT_DOPOST);
    assert(0<=currbid-1 && currbid-1<MAX_BOARD);
    bp = getbcache(currbid);
    if (bp->brdattr & BRD_PETITION)
	return do_petition(0);
    else if (!(bp->brdattr & BRD_GROUPBOARD))
	return do_post_article(edflags);
    return 0;
}

int
do_post_petition(void)
{
    return do_petition(1);
}

static void
do_generalboardreply(/*const*/ fileheader_t * fhdr)
{
    char            genbuf[3];
    int edflags = EDITFLAG_KIND_REPLYPOST;

    assert(0<=currbid-1 && currbid-1<MAX_BOARD);

    if (!CheckPostRestriction(currbid) && !HasSendMailUserPerm())
	return;

    if (!CheckPostRestriction(currbid)) {
	getdata(b_lines - 1, 0,
		ANSI_COLOR(1;31) "▲ 無法回應至看板。 " ANSI_RESET
		"改回應至 (M)作者信箱 (Q)取消？[Q] ",
		genbuf, sizeof(genbuf), LCECHO);
	switch (genbuf[0]) {
	    case 'm':
		mail_reply(0, fhdr, 0);
		break;
	    default:
		break;
	}
    } else if (!HasSendMailUserPerm()) {
	getdata(b_lines - 1, 0, "▲ 回應至 (F)看板 (Q)取消？[F] ",
		genbuf, sizeof(genbuf), LCECHO);
	switch (genbuf[0]) {
	    case 'q':
		break;

	    default:
		STRLCPY(currtitle, fhdr->title);
		STRLCPY(quote_user, fhdr->owner);
		do_post(edflags);
	}
    } else {
	getdata(b_lines - 1, 0,
		"▲ 回應至 (F)看板 (M)作者信箱 (B)二者皆是 (Q)取消？[F] ",
		genbuf, sizeof(genbuf), LCECHO);
	switch (genbuf[0]) {
	    case 'm':
		mail_reply(0, fhdr, 0);
	    case 'q':
		break;

	    case 'b':
                // TODO(piaip) Check if fhdr has valid author.
                edflags |= EDITFLAG_KIND_SENDMAIL;
	    default:
		STRLCPY(currtitle, fhdr->title);
		STRLCPY(quote_user, fhdr->owner);
		do_post(edflags);
	}
    }
    *quote_file = 0;
}

int
b_call_in(int ent GCC_UNUSED, const fileheader_t * fhdr,
          const char *direct GCC_UNUSED)
{
    userinfo_t *u;

    u = search_ulist(searchuser(fhdr->owner, NULL));
    if (u) {
	int             fri_stat;
	fri_stat = friend_stat(currutmp, u);
	if (isvisible_stat(currutmp, u, fri_stat) && call_in(u, fri_stat))
	    return FULLUPDATE;
    }
    return DONOTHING;
}


static int
do_reply(/*const*/ fileheader_t * fhdr)
{
    boardheader_t  *bp;
    if (!fhdr || !fhdr->filename[0] || fhdr->owner[0] == '-')
	return DONOTHING;

    if (!CheckPostPerm() ) return DONOTHING;
    if (fhdr->filemode &FILE_SOLVED)
     {
       if(fhdr->filemode & FILE_MARKED)
         {
          vmsg("很抱歉, 此文章已結案並標記, 不得回應.");
          return FULLUPDATE;
         }
       if(vmsg("此篇文章已結案, 是否真的要回應?(y/N)")!='y')
          return FULLUPDATE;
     }

    assert(0<=currbid-1 && currbid-1<MAX_BOARD);
    bp = getbcache(currbid);
    if (bp->brdattr & BRD_NOREPLY) {
	// try to reply by mail.
	if (HasSendMailUserPerm() &&
	    vans("很抱歉, 本板不開放回覆文章，要改回信給作者嗎？ [y/N]: ") == 'y')
	    return mail_reply(0, fhdr, 0);
	else
	    return FULLUPDATE;
    }

    post_file_of(bp->brdname, fhdr, quote_file, sizeof(quote_file));
    if (bp->brdattr & BRD_PETITION || (fhdr->filemode & FILE_PETITION))
	do_petition_reply(fhdr);
    else
	do_generalboardreply(fhdr);
    *quote_file = 0;
    return FULLUPDATE;
}

static int
reply_post(int ent GCC_UNUSED, fileheader_t * fhdr,
           const char *direct GCC_UNUSED)
{
    return do_reply(fhdr);
}


int
edit_post(int ent, fileheader_t * fhdr, const char *direct)
{
    char            fpath[PATHLEN];
    char            genbuf[PATHLEN];
    boardheader_t  *bp = getbcache(currbid);
    int		    edflags = 0, is_race_condition = 0;
    char save_title[STRLEN];

    bof_post_version_t ver;

#ifdef EXP_EDITPOST_TEXTONLY
    // experimental: "text only" editing
    edflags |= EXP_EDITPOST_TEXTONLY;
#endif

    save_title[0] = '\0';
    assert(0<=currbid-1 && currbid-1<MAX_BOARD && bp);

    // special modes
    if( currmode & MODE_SELECT )
	return DONOTHING;

    // board check
    if (is_readonly_board(bp->brdname) ||
	(bp->brdattr & BRD_PETITION))
	return DONOTHING;

    // file check
    if (fhdr->filemode & FILE_PETITION)
	return DONOTHING;

    if (IS_ENABLED(CONFIG_SAFE_ARTICLE_DELETE) && fhdr->filename[0] == '.')
	return DONOTHING;

    // user and permission check
    // reason 1: BM may alter post restrictions to this board
    // reason 2: this account may be occupied by someone else.
    if (!HasUserPerm(PERM_BASIC) ||
	!CheckPostPerm() ||		// edit needs post perm
	!CheckPostRestriction(currbid)
	)
	return DONOTHING;

    // The file of the post as bof gives it ("" if it cannot).
    {
        bof_post_ref_t fref = bof_ref(direct, ent, fhdr);
        if (bof_bbs_get_post_file(&fref, genbuf, sizeof(genbuf)) != BOF_OK)
            genbuf[0] = '\0';
    }
    // Commenters edit their comments (EditComment), where the site allows
    // it (CONFIG_COMMENT_EDIT); authors choose. In lines of their own where
    // the backend keeps comments apart (nest.svc), in one line in files.
    // Where comments are kept as they are (BRD_COMMENT_READONLY), only the
    // author edits, and only the post: no need to look for comments.
    // Moderators manage comments elsewhere (Ctrl-E, V).
    const int comment_lines = IS_ENABLED(CONFIG_NEST);
    int my_comments = IS_ENABLED(CONFIG_COMMENT_EDIT) &&
                      !(bp->brdattr & BRD_COMMENT_READONLY) &&
                      psb_has_my_comments(currboard, direct, ent, fhdr);
    if (!is_file_owner(fhdr, &cuser)) {
        if (!my_comments)
            return DONOTHING;
        if (psb_comment_editor(currboard, direct, ent, fhdr,
                               comment_lines))
            brc_addlist(fhdr->filename, fhdr->modified);
        return FULLUPDATE;
    }
    if (my_comments) {
        int ans = vans("編輯: [1] 文章內文 [2] 我的" COMMENT_STR " [q] 取消: ");
        if (ans == '2') {
            if (psb_comment_editor(currboard, direct, ent, fhdr,
                                   comment_lines))
                brc_addlist(fhdr->filename, fhdr->modified);
            return FULLUPDATE;
        }
        if (ans != '1')
            return FULLUPDATE;
    }

    if (!genbuf[0] || !dashf(genbuf)) {
        vmsg("此檔已損毀，無法編輯。您可以試著刪除它。");
        return FULLUPDATE;
    }

    edflags = EDITFLAG_ALLOWTITLE;
    if (fhdr->filemode & FILE_ANONYMOUS)
        edflags |= EDITFLAG_ANONPOST;
    edflags = solveEdFlagByBoard(bp->brdname, edflags);

    if (content_precheck(CONTENT_KIND_POST, NULL))
	return FULLUPDATE;

    setutmpmode(REEDIT);

    // The content is edited aside (not in the board), and saved through bof.
    post_draft_path(fpath, sizeof(fpath));

    // copying takes long time, add some visual effect
    grayout(0, b_lines-2, GRAYOUT_DARK);
    move(b_lines-1, 0); clrtoeol();
    outs("正在載入檔案...");
    refresh();

    STRLCPY(save_title, fhdr->title);

    // The content to edit and its version, to save over it later.
    bof_post_ref_t ref = bof_ref(direct, ent, fhdr);
    if (bof_bbs_get_post_body(&ref, fpath, &ver) != BOF_OK) {
        vmsg("系統錯誤，無法準備編輯檔案。請至" BN_BUGREPORT "報告");
        unlink(fpath);
        return FULLUPDATE;
    }

    content_set_context(CONTENT_KIND_POST, NULL, CONTENT_F_REEDIT, 0);
    int edit_ret = vedit2(fpath, 0, save_title, edflags);
    content_set_context(0, NULL, 0, 0);
    if (edit_ret == EDIT_ABORTED) {
        unlink(fpath);
        return FULLUPDATE;
    }

    // check TN_ANNOUNCE for non-BMs if the title was changed in the editor,
    // and keep the original title if nothing is left.
    if (strcmp(save_title, fhdr->title) != 0) {
        tn_safe_strip(save_title);
        if (!save_title[0])
            STRLCPY(save_title, fhdr->title);
    }

    // Checked again when it is saved (a mask or another edit may come
    // during the prompts between); this spares the prompts when it is
    // already too late.
    outs("\n\n" ANSI_COLOR(1;30) "正在檢查檔案是否被修改過..." ANSI_RESET);
    refresh();
    if (!bof_bbs_post_version_matches(&ref, &ver))
        is_race_condition = 1;
    if (is_race_condition) {
        // save to ~/buf.0 (copied: tmp/ may be another file system)
        setuserfile(genbuf, "buf.0");
        if (Copy(fpath, genbuf) == 0)
            unlink(fpath);
        // alert uesr
        outs("\n\n" ANSI_COLOR(1;31) "檔案全被其他人修改過，無法寫入。\n"
             "新內容已存入您的暫存檔[0]。 請重新編輯。");
        pressanykey();
        return FULLUPDATE;
    }

    // OK to save file.
    int fee = check_title_change_fee(fhdr, save_title);
    if (fee > 0) {
        reload_money();
        if (cuser.money < fee) {
            vmsgf("您身上的" MONEYNAME "不夠，修改此標題需扣除全部稿費 %d " MONEYNAME "，標題維持不變。", fee);
            STRLCPY(save_title, fhdr->title);
            fee = 0;
        } else {
            char ans[3] = "";
            getdata(b_lines - 1, 0, TEMPFORMAT(STRLEN, "修改此標題需扣除全部稿費 %d " MONEYNAME "，確定(Y/N)?[n] ", fee), ans, 3, LCECHO);
            if (ans[0] != 'y') {
                STRLCPY(save_title, fhdr->title);
                fee = 0;
            }
        }
    }

    // Take the fee right before saving, and only if it is all there: taken
    // after it with pay(), which stops at zero, a second login spending the
    // money meanwhile would keep the post's pay. Short now, the title
    // stays, as when the check before the prompt fails. A kick can't split
    // the fee from the change, and a failed change gives it back.
    char orig_title[sizeof(fhdr->title)];
    int32_t orig_money = fhdr->multi.money;
    STRLCPY(orig_title, fhdr->title);
    sigset_t old_set;
    block_abort_signals(&old_set);
    int short_fee = 0;
    if (fee > 0 &&
        pay_if_enough(fee, "%s 看板修改此標題扣除稿費: %s", currboard, save_title) < 0) {
        short_fee = fee;
        STRLCPY(save_title, fhdr->title);
        fee = 0;
    }
    if (fee > 0)
        fhdr->multi.money = 0;
    int retitle = strcmp(save_title, fhdr->title) != 0;
    if (retitle) {
        STRLCPY(fhdr->title, save_title);
    }

    // substitute_ref_record(direct, fhdr, ent);
    bof_actor_t me = bof_me();
    int32_t money = fhdr->multi.money;
    // With nest.svc the edit line is kept in the site signature, apart
    // from the body, not written into it by the editor.
    char edit_mark[WRAPMARGIN];
    reedit_mark(edit_mark, sizeof(edit_mark),
                (fhdr->filemode & FILE_ANONYMOUS) ? fhdr->owner : NULL);
    bof_edit_post_t req = {
        .post = bof_ref(direct, ent, fhdr), .name = save_title,
        .bbs_money = &money,
        .bbs_body_path = fpath, .bbs_body_version = &ver,
        .bbs_edit_mark = BOF_FILES_ARE_CACHE ? edit_mark : NULL,
    };
    fileheader_t updated;
    bof_post_response_t res = { .bbs_header = &updated };
    int changed = bof_edit_post(&me, &req, &res) == BOF_OK;
    if (changed)
        post_record_changed(direct, ent, &updated);
    if (!changed && fee > 0) {
        pay(-fee, "%s 看板修改標題失敗，退還扣除的稿費: %s", currboard, save_title);
        fee = 0;
    }
    restore_abort_signals(&old_set);

    if (!res.bbs_body_saved) {
        // Not saved: the post was changed, deleted or replaced since the
        // check above. Keep the edit as for a race there.
        STRLCPY(fhdr->title, orig_title);
        fhdr->multi.money = orig_money;
        if (dashf(fpath)) {
            char bufpath[PATHLEN];
            setuserfile(bufpath, "buf.0");
            if (Copy(fpath, bufpath) == 0)
                unlink(fpath);
        }
        outs("\n\n" ANSI_COLOR(1;31));
        outs(bof_fail_msg("檔案全被其他人修改過，無法寫入。"));
        outs("\n新內容已存入您的暫存檔[0]。 請重新編輯。");
        pressanykey();
        return FULLUPDATE;
    }
    fhdr->modified = dasht4(genbuf);

    // The text is saved already; only the new title (and the modified
    // time) didn't make it into the .DIR.
    if (!changed && retitle)
        vmsg(bof_fail_msg("文章已儲存，但標題未能修改，請稍後再試。"));
    if (short_fee)
        vmsgf("您身上的" MONEYNAME "不夠，修改此標題需扣除全部稿費 %d " MONEYNAME
              "，標題維持不變。", short_fee);
    if (fee > 0)
        vmsgf("修改此標題分類，扣除全部稿費 %d " MONEYNAME "。", fee);

    // mark my self as "read this file".
    brc_addlist(fhdr->filename, fhdr->modified);

    return FULLUPDATE;
}

int
forward_post(int ent GCC_UNUSED, fileheader_t * fhdr, const char *direct) {
    if (fhdr->filename[0] == '.' || fhdr->filename[0] == 'L')
        return DONOTHING;

#ifdef QUERY_ARTICLE_URL
    if (currbid) {
        char buf[STRLEN];
        const boardheader_t *bp = getbcache(currbid);
        if (bp && IsBoardForWeb(bp) &&
            GetWebUrl(bp, fhdr, buf, sizeof(buf))) {
            move(b_lines - 4, 0); clrtobot();
            prints("\n" URL_DISPLAYNAME ": " ANSI_COLOR(1)
                   "%s" ANSI_RESET "\n", buf);
        }
    }
#endif
    forward_file(fhdr, direct);
    return FULLUPDATE;
}

#define UPDATE_USEREC   (currmode |= MODE_DIRTY)

// Asks activity.svc whether the current user may cross-post fname of board
// bid (0: a mail) to board xbid, and tells the user why not. Returns 1 if
// denied; pauses if the service asks.
int
crosspost_denied(int bid, const char *fname, int xbid)
{
    char msg[ACTIVITY_DENY_MSG_MAX];

    if (!activity_crosspost(cuser.userid, cuser.firstlogin, fromhost,
                            get_client_code(),
                            HasUserPerm(ACTIVITY_EXEMPT_PERMS), bid, fname,
                            xbid, msg, sizeof(msg)))
        return 0;
    if (*msg)
        activity_alert(msg, " 未轉錄 ");
    else
        vmsg("轉錄太頻繁，請稍後再試。");
    return 1;
}

// Whether a crosspost of fhdr to board xbid is not limited (nor counted)
// by nest.svc: by a moderator of the board, or of a post by the site staff.
static int
crosspost_exempt(int xbid, const fileheader_t *fhdr)
{
    userec_t xuser;

    if (is_board_moderator(xbid))
        return 1;
    if ((fhdr->filemode & FILE_ANONYMOUS) || !fhdr->owner[0])
        return 0;
    return getuser(fhdr->owner, &xuser) > 0 &&
        (xuser.userlevel & PERM_ADMIN);
}

// Asks bof whether src may be crossposted to xboard (one copy per board,
// and how many a day; a crosspost of a crosspost is one of the original)
// and tells the user why not. Returns 1 if not. Without the limits (the
// files backend) or an answer, it is allowed.
static int
crosspost_limited(const bof_post_ref_t *src, const char *xboard, int exempt)
{
    bof_actor_t me = mbbsd_user_actor();
    bof_check_crosspost_t req = {
        .post = *src, .community = xboard, .bbs_exempt = exempt,
    };
    bof_check_crosspost_response_t res = { 0 };

    switch (bof_check_crosspost(&me, &req, &res)) {
    case BOF_ERR_BBS_ALREADY_CROSSPOSTED:
	vmsg("這篇文章(或它的原文)已經轉錄到該看板過了，不能再轉錄。");
	return 1;
    case BOF_ERR_BBS_CROSSPOST_BACK_TO_ORIGIN:
	vmsg("這篇是從該看板轉錄來的，不能再轉回去。");
	return 1;
    case BOF_ERR_BBS_CROSSPOST_PERSON_LIMIT:
	vmsgf("同一篇文章 24 小時內最多轉錄到 %d 個看板。", res.bbs_limit);
	return 1;
    case BOF_ERR_BBS_CROSSPOST_POST_LIMIT:
	vmsgf("這篇文章 24 小時內已被轉錄 %d 次，請稍後再試。", res.bbs_limit);
	return 1;
    default:
	return 0;
    }
}

// Whether the board a cross-post goes to is still there under the name it
// was picked by: it may be deleted or renamed while the user sits at the
// prompts. Checks the name at bid, as getbnum() can miss a board while the
// list is re-sorted, and the directory, which admin.c removes or renames
// before it updates the cache (stampfile() would recreate it).
int
crosspost_target_ok(int bid, const char *bname)
{
    char path[PATHLEN];

    if (bid < 1 || bid > MAX_BOARD ||
        strcmp(getbcache(bid)->brdname, bname) != 0)
        return 0;
    setbpath(path, bname);
    return dashd(path);
}

static int
cross_post(int ent, fileheader_t * fhdr, const char *direct)
{
    char            xboard[20], fname[PATHLEN], xfpath[PATHLEN], xtitle[80];
    char            genbuf[200];
    fileheader_t    xfile;
    FILE           *xptr;
    int             xbid;
    boardheader_t  *bp;


    assert(0<=currbid-1 && currbid-1<MAX_BOARD);
    bp = getbcache(currbid);

    if (bp && (bp->brdattr & BRD_PETITION) )
	return DONOTHING;

    // if file is SAFE_DELETED, skip it.
    if (fhdr->owner[0] == '-')
	return DONOTHING;

    if (fhdr->filemode & FILE_SUSPICIOUS)
    {
        vmsg("本文目前受標記為待證實文章，依規定暫不開放轉錄。");
        return FULLUPDATE;
    }

    if (!site_can_crosspost(bp, fhdr))
        return FULLUPDATE;

    // The post to copy, from the file bof gives.
    bof_post_ref_t src = bof_ref(direct, ent, fhdr);
    if (bof_bbs_get_post_file(&src, fname, sizeof(fname)) != BOF_OK ||
        !dashf(fname))
    {
	vmsg("檔案已不存在。");
	return FULLUPDATE;
    }

    // XXX TODO 為避免違法使用者大量對申訴板轉文，限定每次發文量。
    if (HasUserPerm(PERM_VIOLATELAW))
    {
	static int violatecp = 0;
	if (violatecp++ >= MAX_CROSSNUM)
	    return DONOTHING;
    }

    if (!HasUserPerm(PERM_LOGINOK)) {
	vmsg("您無轉錄權限。");
	return FULLUPDATE;
    }

    // prompt user what he's going to do now.
    move(2, 0);
    if (is_board_moderator(currbid)) {
        clrtoeol();
        outs("準備進行文章轉錄。板主要置底文章請改按 "
                ANSI_COLOR(1;31) "_" ANSI_RESET " (壓住 "
                ANSI_COLOR(1;36) "Shift" ANSI_RESET " 再按 "
                ANSI_COLOR(1;36) "-" ANSI_RESET
                " )\n");
    }

    // anti-crosspost spammers
    //
    // some spammers try to cross-post to other boards without
    // restriction (see pakkei0712* events on 2007/12)
    // for (1) increase numpost (2) flood target board
    // (3) flood original post
    // You must have post permission on current board. With nest.svc the
    // post does not grow and every crosspost is kept: BRD_CPLOG is unused.
    //
    if( (bp->brdattr & BRD_CPLOG) && !BOF_FILES_ARE_CACHE &&
	(!CheckPostPerm() || !CheckPostRestriction(currbid)))
    {
	vmsg("由本板轉錄文章需有發文權限(可按 i 查看限制)");
	return FULLUPDATE;
    }

    site_on_crosspost_prompt();

    move(1, 0);

    CompleteBoard("轉錄本文章於看板：", xboard);
    if (*xboard == '\0')
	return FULLUPDATE;

    if (!haspostperm(xboard))
    {
	vmsg("看板不存在或該看板禁止您發表文章！");
	return FULLUPDATE;
    }

    /* 不要借用變數，記憶體沒那麼缺，人腦混亂的代價比較高 */
    xbid = getbnum(xboard);
    if (xbid <= 0) {
	vmsg("看板不存在，請稍候再試。");
	return FULLUPDATE;
    }

    if (xbid == currbid)
    {
	vmsg("同板不需轉錄。");
	return FULLUPDATE;
    }

    // nest.svc checks it, as one of the original if it is a copy, and
    // records it with the original.
    int exempt = crosspost_exempt(xbid, fhdr);
    if (crosspost_limited(&src, xboard, exempt))
	return FULLUPDATE;

    // check target postperm
    if (get_board_restriction_reason(xbid, sizeof(genbuf), genbuf))
    {
	vmsgf("未達看板發文限制: %s", genbuf);
	return FULLUPDATE;
    }

    do_reply_title(2, fhdr->title, str_forward, xtitle, sizeof(xtitle));
    // FIXME 這裡可能會有人偷偷生出保留標題(如[公告])
    // 不過算了，直接劣退這種人比較方便
    // 反正本來就只是想解決「不小心」或是「假裝不小心」用到的情形。
    // tn_safe_strip_board(xtitle, xboard);

    getdata(2, 0, "(S/L)發文 (Q)取消？[Q] ", genbuf, 3, LCECHO);

    if (genbuf[0] != 'l' && genbuf[0] != 's')
        return FULLUPDATE;

#ifdef CROSSPOST_VERIFY_CAPTCHA
    if (!verify_captcha("為了避免不當大量轉錄\n")) {
        vmsg("文章未轉錄，請重試。");
        return FULLUPDATE;
    }
#endif

    {
    // if (genbuf[0] == 'l' || genbuf[0] == 's') {
	int             currmode0 = currmode;
	const char     *save_currboard;

	if (!crosspost_target_ok(xbid, xboard)) {
	    vmsg("看板已不存在，文章未轉錄。");
	    return FULLUPDATE;
	}
	if (crosspost_denied(currbid, fhdr->filename, xbid))
	    return FULLUPDATE;
	// Again, as someone may have crossposted it meanwhile.
	if (crosspost_limited(&src, xboard, exempt))
	    return FULLUPDATE;
	// Written aside, created through bof.
	post_draft_path(xfpath, sizeof(xfpath));
	memset(&xfile, 0, sizeof(xfile));
        STRLCPY(xfile.owner, cuser.userid);
	STRLCPY(xfile.title, xtitle);
	if (genbuf[0] == 'l') {
	    xfile.filemode = FILE_LOCAL;
	}
	xptr = fopen(xfpath, "w");
	if (!xptr) {
	    unlink(xfpath);
	    vmsg("系統錯誤: 無法寫入檔案");
	    return FULLUPDATE;
	}

	// Drop the board modes while writing to the other board, but keep
	// MODE_STARTED: abort_bbs() skips u_exit() without it.
	currmode &= MODE_STARTED;

	save_currboard = currboard;
	currboard = xboard;
	write_header(xptr, xfile.title, false);
	currboard = save_currboard;

	if (!IS_OPENBRD(bp))
	{
	    /* invisible board */
	    fprintf(xptr, STR_POST_MARK "[本文轉錄自某隱形看板]\n\n");
	    b_suckinfile_invis(xptr, fname, currboard);
	} else {
	    /* public board */
	    // XXX we should add some string length checks here.
	    // maybe someday we will define the standard aidc length
	    // and helper functions to create aidc string with prefixes.
	    aidu_t aidu = 0;
	    char aidc[32] = {0};

	    aidu = fn2aidu((char *)fhdr->filename);
	    if (aidu > 0) {
		aidc[0] = ' '; aidc[1] = '#';
		aidu2aidc(aidc + strlen(aidc), aidu);
		// add trailing space
		strcat(aidc, " ");
	    }
	    fprintf(xptr, STR_POST_MARK "[本文轉錄自 %s 看板%s]\n\n", currboard, aidc);
	    b_suckinfile(xptr, fname);
	}

        addforwardsignature(xptr, NULL);
	fclose(xptr);

	// Check again, now that the file is written, so that the post does
	// not go into a board deleted or renamed meanwhile.
	if (!crosspost_target_ok(xbid, xboard)) {
	    unlink(xfpath);
	    currmode = currmode0;
	    vmsg("看板已不存在，文章未轉錄。");
	    return FULLUPDATE;
	}

	// Named now, as the note in ALLPOST has the name.
	if (bof_bbs_name_post(xboard, &xfile) != BOF_OK) {
	    unlink(xfpath);
	    currmode = currmode0;
	    vmsg("系統錯誤: 無法寫入檔案");
	    return FULLUPDATE;
	}

        // try to record in ALLPOST
        log_crosspost_in_allpost(xboard, &xfile);

	/* add cp log. bp is currboard now. nest.svc keeps every crosspost
	 * as a record (CrosspostAddRecord(), listed with Q) instead. */
	if((bp->brdattr & BRD_CPLOG) && !BOF_FILES_ARE_CACHE)
	{
	    char buf[PATHLEN], tail[STRLEN];
	    char bname[STRLEN] = "";
	    int maxlength = 51 +2 - 6;

	    bp = getbcache(xbid);
	    if (IS_OPENBRD(bp))
	    {
		sprintf(bname, "看板 %s", xboard);
	    } else {
		strcpy(bname, "某隱形看板");
	    }

	    maxlength -= (strlen(cuser.userid) + strlen(bname));

	    if (IS_ENABLED(CONFIG_GUESTRECOMMEND)) {
		SNPRINTF(tail, "%15s %s",
			FROMHOST, Cdate_md(&now));
	    } else {
		maxlength += (15 - 6);
		SNPRINTF(tail, " %s",
			Cdate_mdHM(&now));
	    }
	    SNPRINTF(buf, // ANSI_COLOR(32) <- system will add green
		    STR_POST_MARK ANSI_COLOR(1;32) "%s"
		    ANSI_COLOR(0;32) ":轉錄至"
		    "%s" ANSI_RESET "%*s%s\n" ,
		    cuser.userid, bname, maxlength, "",
		    tail);

            // use do_add_recommend to log forward info and also modify the file
            // record. A backend that keeps comments apart (nest.svc) keeps
            // what it says (no colors) as an arrow, not the line.
            char cplog_text[STRLEN];
            snprintf(cplog_text, sizeof(cplog_text), "轉錄至%s", bname);
            CommentAddRecord(currboard, direct, fhdr, ent, RECTYPE_ARROW,
                             cplog_text, buf);
	} else
	{
	    /* now point bp to new bord; xbid was checked above */
	    bp = getbcache(xbid);
	}

	CrosspostAddRecord(xboard, &xfile, xfpath, currboard, fhdr->filename,
			   exempt);
	unlink(xfpath);
	setbtotal(xbid);
	outs("文章轉錄完成。(轉錄不增加文章數，敬請包涵)\n\n");

        LOG_IF(LOG_CONF_CROSSPOST,
               log_filef("log/cross_post.log",
                         "%s %s #%u %s -> %s %s | %s\n",
                         cuser.userid, cuser.lasthost,
                         (unsigned) getpid(),
                         currboard, xboard, fhdr->filename, fhdr->title));

	site_on_crosspost(currboard, fhdr->filename, xboard, xfile.filename);

	// update crosspost record
	if (is_board_moderator(xbid)) {
#ifdef NOTIFY_BM_CP_IGNORE
	    // ignore BM for cross-posting.
	    outs(ANSI_COLOR(1;32)
                 "此篇為板主轉錄，不自動檢查CP(但請小心誤觸人工檢舉)\n"
		 ANSI_RESET);
#endif
	}

        clrtobot();
	pressanykey();
	currmode = currmode0;
    }

    return FULLUPDATE;
}

typedef struct {
    int ent;
    fileheader_t *fhdr;
    const char *direct;
    live_ctx_t live;
} read_post_ctx_t;

/* Lets live mode comment on the article being read. */
static int
read_post_comment(void *ctx)
{
    read_post_ctx_t *rp = (read_post_ctx_t *)ctx;
    return comment(rp->ent, rp->fhdr, rp->direct);
}

/*
 * Key bindings of the post reader. They leave the pager and read_post() does
 * the work (back to the list after it), as these change the post or the list.
 */
enum {
    RP_REPLY = RET_PRIVATE_MIN,
    RP_REPLYALL,
    RP_COMMENT,
    RP_SCORE,
    RP_QUERYINFO,
    RP_EDITPOST,
    RP_EDITTITLE,
    RP_SELECTBRD,
};

static int rp_leave(cmd_ctx_t *ctx, int r) { more_leave(ctx, r); return 0; }
static int rp_cmd_reply(cmd_ctx_t *ctx) { return rp_leave(ctx, RP_REPLY); }
static int rp_cmd_replyall(cmd_ctx_t *ctx) { return rp_leave(ctx, RP_REPLYALL); }
static int rp_cmd_comment(cmd_ctx_t *ctx) { return rp_leave(ctx, RP_COMMENT); }
static int rp_cmd_score(cmd_ctx_t *ctx) { return rp_leave(ctx, RP_SCORE); }
static int rp_cmd_selectbrd(cmd_ctx_t *ctx) { return rp_leave(ctx, RP_SELECTBRD); }
static int rp_cmd_selectaid(cmd_ctx_t *ctx) { return rp_leave(ctx, RET_READ_AID); }
static int rp_cmd_query(cmd_ctx_t *ctx) { return rp_leave(ctx, RP_QUERYINFO); }
static int rp_cmd_edittitle(cmd_ctx_t *ctx) { return rp_leave(ctx, RP_EDITTITLE); }
static int rp_cmd_edit(cmd_ctx_t *ctx) { return rp_leave(ctx, RP_EDITPOST); }

/* 'v': live mode (livepost.c), run by read_post() after leaving the pager. */
static int
rp_cmd_live(cmd_ctx_t *ctx)
{
    const read_post_ctx_t *rp = (const read_post_ctx_t *)more_caller_ctx(ctx);
    if (rp && rp->live.bid)
        more_leave_live(ctx);
    return 0;
}

static const cmd_t read_post_cmds[] = {
    { 'y', "回應", "回覆文章至看板或信箱", rp_cmd_replyall, 0, CMD_PRIO_HIGH },
    { 'Y', NULL, NULL, rp_cmd_replyall, 0, CMD_PRIO_NONE },
    { 'X', COMMENT_STR, "給予文章評論/評分", rp_cmd_comment, 0, CMD_PRIO_HIGH },
    { '%', IS_ENABLED(CONFIG_RATING) ? "評分" : NULL,
      IS_ENABLED(CONFIG_RATING) ? "評分文章(推/噓)" : NULL, rp_cmd_score, 0,
      IS_ENABLED(CONFIG_RATING) ? CMD_PRIO_NORM : CMD_PRIO_NONE },
    { 's', "切換看板", "搜尋並切換至其他看板", rp_cmd_selectbrd, PERM_BASIC, CMD_PRIO_LOW },
    { 'S', NULL, NULL, rp_cmd_selectbrd, PERM_BASIC, CMD_PRIO_NONE },
    { '#', "代碼搜尋", "以文章代碼(AID)搜尋文章", rp_cmd_selectaid, PERM_BASIC, CMD_PRIO_LOW },
    { 'r', "回信回文", "回覆給作者或回文", rp_cmd_reply, 0, CMD_PRIO_NORM },
    { 'R', NULL, NULL, rp_cmd_reply, 0, CMD_PRIO_NONE },
    { 'Q', "查詢資訊", "查詢文章代碼(AID)與檔案資訊", rp_cmd_query, 0, CMD_PRIO_LOW },
    { 'E', "修改文章", "編輯目前文章內容", rp_cmd_edit, 0, CMD_PRIO_LOW },
    { 'T', "修改標題", "修改目前文章標題", rp_cmd_edittitle, 0, CMD_PRIO_LOW },
    { 'v', "實況模式", "進入實況模式 (Live) 即時顯示新" COMMENT_STR, rp_cmd_live, 0, CMD_PRIO_NORM },
    { 'V', NULL, NULL, rp_cmd_live, 0, CMD_PRIO_NONE },
    { 0, NULL, NULL, NULL, 0, CMD_PRIO_NONE }
};

static const cmd_layer_t read_post_layers[] = {
    { read_post_cmds, NULL },
    { more_thread_nav_cmds, NULL },
    { more_list_nav_cmds, NULL },
    { more_reader_cmds, NULL },
    { NULL, NULL }
};

static int
read_post(int ent, fileheader_t * fhdr, const char *direct)
{
    char            genbuf[PATHLEN];
    int             more_result;
    int             live_bid = currbid;

    if (fhdr->owner[0] == '-' || fhdr->filename[0] == 'L' || !fhdr->filename[0])
	return READ_SKIP;

    STATINC(STAT_READPOST);
    setdirpath(genbuf, direct, fhdr->filename);
    // The board of the post read, if it is not the current one.
    char bnbuf[BRDNAME_SIZE] = "";

    if (IS_ENABLED(CONFIG_LIVE_ALLPOST)) do {
        char allpost_dir[PATHLEN];

        setbdir(allpost_dir, BN_ALLPOST);
        if (strcmp(direct, allpost_dir))
            break;
        const char *t = fhdr->title;
        if (!*t || t[strlen(t) - 1] != ')')
            break;
        const char *bn = strrchr(t, '(');
        if (!bn)
            break;
        bn++;
        size_t bn_len = strlen(bn);
        if (bn_len <= 1 || bn_len > BRDNAME_SIZE)
            break;
        strncpy(bnbuf, bn, bn_len - 1);
        setbfile(genbuf, bnbuf, fhdr->filename);
        // Comments go to (and are published for) the original board.
        live_bid = getbnum(bnbuf);

        if (IS_ENABLED(CONFIG_DEBUG))
            vmsgf("redirect: %s", genbuf);
    } while (0);

    // A post of a board is read from the file bof gives, up to date (a
    // backend may keep it as a cache of the post), in the board it is read
    // from; mails are files of their own.
    if (currstat != RMAIL) {
        bof_post_ref_t ref = bof_ref(direct, ent, fhdr);
        char refdir[PATHLEN];
        if (bnbuf[0]) {
            setbfile(refdir, bnbuf, FN_DIR);
            ref.community = bnbuf;
            ref.bbs_dir = refdir;
            ref.bbs_index = 0;
        }
        bof_bbs_get_post_file(&ref, genbuf, sizeof(genbuf));
    }

    if (fhdr->filemode & FILE_SUSPICIOUS)
    {
        more(FN_FILE_SUSPICIOUS_DESC, YEA);
        clear();
    }
    // Report the read; the activity service may ask to slow down.
    activity_read_post(cuser.userid, cuser.firstlogin, get_client_code(),
            HasUserPerm(ACTIVITY_EXEMPT_PERMS), currbid,
            fhdr->filename, activity_slow_alert);

    // Real read.
    read_post_ctx_t rp = { .ent = ent, .fhdr = fhdr, .direct = direct };
    if (live_bid > 0 &&
        strstr(genbuf, "boards/")) {
        rp.live.aid = fn2aidu(fhdr->filename);
        if (aidu_raw(rp.live.aid))
            rp.live.bid = (uint32_t)live_bid;
    }
    rp.live.start = rp.live.bid && live_check_repeat(rp.live.bid, rp.live.aid);
    const more_hooks_t hooks = { .layers = read_post_layers,
                                 .title = "文章閱讀",
                                 .live = &rp.live, .ctx = &rp };
    more_result = more_ex(genbuf, YEA, &hooks);
    if (more_result > FULLUPDATE || rp.live.entered)
        live_reset_repeat();    // left by a reader key, not to refresh
    if (rp.live.entered)
        more_result = live_run(&rp.live, genbuf, read_post_comment, &rp);

    {
	time4_t posttime = get_fhdr_stamp_ts(fhdr->filename);
	int64_t age = time4_diff(now, posttime);
	if (age < 12*3600)
	    STATINC(STAT_READPOST_12HR);
	else if (age < 1*DAY_SECONDS)
	    STATINC(STAT_READPOST_1DAY);
	else if (age < 3*DAY_SECONDS)
	    STATINC(STAT_READPOST_3DAY);
	else if (age < 7*DAY_SECONDS)
	    STATINC(STAT_READPOST_7DAY);
	else
	    STATINC(STAT_READPOST_OLD);
    }
    brc_addlist(fhdr->filename, fhdr->modified);
    STRLCPY(currtitle, subject(fhdr->title));

    switch(more_result)
    {
	case -1:
	    clear();
	    vmsg("此文章無內容");
	    return FULLUPDATE;
	case RP_REPLY:
	case RP_REPLYALL:
	    do_reply(fhdr);
            return FULLUPDATE;
	case RP_SCORE:
            if (IS_ENABLED(CONFIG_RATING)) {
                vote_post(ent, fhdr, direct);
                return FULLUPDATE;
            }
	    // Without ratings, a score is a comment that pushes or boos.
	case RP_COMMENT:
            comment(ent, fhdr, direct);
	    return FULLUPDATE;
	case RP_QUERYINFO:
	    view_postinfo(ent, fhdr, direct, b_lines-3);
	    return FULLUPDATE;
        case RP_EDITPOST:
            edit_post(ent, fhdr, direct);
            return FULLUPDATE;
        case RP_EDITTITLE:
            edit_title(ent, fhdr, direct);
            return FULLUPDATE;
        case RP_SELECTBRD:
            return select_board_to_read();
    }
    if(more_result)
	return more_result;
    return FULLUPDATE;
}

void
editLimits(unsigned char *plogins,
           unsigned char *pbadpost,
           const char *notice)
{
    char genbuf[STRLEN];
    int  temp, y;

    // load var
    unsigned char
	logins  = *plogins,
	badpost = *pbadpost;

    // query UI
    y = b_lines - 4;
    move(y++, 0); clrtobot();
    if (notice)
        outs(notice);
    sprintf(genbuf, "%u", logins*10);
    do {
	getdata_buf(y, 0,
                STR_LOGINDAYS "下限 (0~2550,以10為單位,個位數字將自動捨去)：",
                genbuf, 5, NUMECHO);
	temp = atoi(genbuf);
    } while (temp < 0 || temp > 2550);
    logins = (unsigned char)(temp / 10);
    move(++y, 0); clrtobot();
    temp = 255 - (unsigned int)badpost;
    sprintf(genbuf, "%u", temp);
    do {
	getdata_buf(y, 0,
		"退文篇數上限 (0~255)：", genbuf, 5, NUMECHO);
	temp = atoi(genbuf);
    } while (temp < 0 || temp > 255);
    badpost = (unsigned char)(255 - temp);
    vmsgf("editLimits: logins=%u, badpost=%u",
          (unsigned int)logins,
          (unsigned int)badpost);

    // save var
    *plogins  = logins;
    *pbadpost = badpost;
}

// Puts the changed limits in log, as editLimits() keeps them: the logins in
// tens and the bad posts as 255 - the limit.
static void
limits_modlog(bof_modlog_t *log, uint8_t ol, uint8_t nl, uint8_t ob, uint8_t nb)
{
    char a[16], b[16];
    // One change may fit on the first line.
    void (*change)(bof_modlog_t *, const char *, const char *, const char *) =
        (ol != nl && ob != nb) ? bof_modlog_add_change : bof_modlog_set_change;

    if (ol != nl) {
        snprintf(a, sizeof(a), "%d", ol * 10);
        snprintf(b, sizeof(b), "%d", nl * 10);
        change(log, "登入次數", a, b);
    }
    if (ob != nb) {
        snprintf(a, sizeof(a), "%d 篇", 255 - ob);
        snprintf(b, sizeof(b), "%d 篇", 255 - nb);
        change(log, "退文上限", a, b);
    }
}

int
do_limitedit(int ent GCC_UNUSED, fileheader_t * fhdr GCC_UNUSED, const char *direct GCC_UNUSED)
{
    char buf[STRLEN];
    boardheader_t  *bp = getbcache(currbid);

    assert(0<=currbid-1 && currbid-1<MAX_BOARD);
    if (!(CBRD_IS_BM() || HasUserPerm(PERM_BOARDS) || CBRD_IS_GROUP_LEAD()))
	return DONOTHING;

    strcpy(buf, "更改 ");
    if (HasUserPerm(PERM_BOARDS) || CBRD_IS_GROUP_LEAD())
	strcat(buf, "(A)本板發表限制 ");
    strcat(buf, "(B)本板連署限制 (Q)取消？[Q]");
    buf[0] = vans(buf);

    if ((HasUserPerm(PERM_BOARDS) || CBRD_IS_GROUP_LEAD()) && buf[0] == 'a') {

	uint8_t ol = bp->post_limit_logins, ob = bp->post_limit_badpost;
	editLimits(
		&bp->post_limit_logins,
		&bp->post_limit_badpost, NULL);
	if (ol != bp->post_limit_logins || ob != bp->post_limit_badpost) {
	    bof_modlog_t log;
	    bof_modlog_init(&log, "修改發文限制");
	    limits_modlog(&log, ol, bp->post_limit_logins, ob, bp->post_limit_badpost);
	    modlog(bp->brdname, NULL, &log);
	}

	assert(0<=currbid-1 && currbid-1<MAX_BOARD);
	save_board_header(currbid, bp);
	log_usies("SetBoard", bp->brdname);
	vmsg("修改完成！");
	return FULLUPDATE;

    } else if (buf[0] == 'b') {

	uint8_t ol = bp->petition_limit_logins, ob = bp->petition_limit_badpost;
	editLimits(
		&bp->petition_limit_logins,
		&bp->petition_limit_badpost,
		PETITION_LIMITS_NOTICE);
	if (ol != bp->petition_limit_logins || ob != bp->petition_limit_badpost) {
	    bof_modlog_t log;
	    bof_modlog_init(&log, "修改連署限制");
	    limits_modlog(&log, ol, bp->petition_limit_logins, ob, bp->petition_limit_badpost);
	    modlog(bp->brdname, NULL, &log);
	}

	assert(0<=currbid-1 && currbid-1<MAX_BOARD);
	save_board_header(currbid, bp);
	log_usies("SetBoard", bp->brdname);
	vmsg("修改完成！");
	return FULLUPDATE;

    }

    vmsg("取消修改");
    return FULLUPDATE;
}

/* ----------------------------------------------------- */
/* 採集精華區                                            */
/* ----------------------------------------------------- */
// The gem area of the board from path (its top, or a directory in it), on
// the entry at (-1: the first).
static int
board_gem(const char *title, const char *path, int at)
{
    AUTO_BDIR(backup_path, currboard);
    return a_menu_at(title, path, HasUserPerm(PERM_BOARDS) ? 2 :
		     (CBRD_IS_BM() ? 1 : 0),
		     currbid, // getbnum(currboard)?
		     backup_path, at);
}

static int
b_man(void)
{
    AUTO_APATH(apath, currboard);

    return board_gem(currboard, apath, -1);
}

static int
cite_post(int ent GCC_UNUSED, const fileheader_t * fhdr,
          const char *direct GCC_UNUSED)
{
    char            title[TTLEN + 1];

    STRLCPY(title, "◇ ");
    strlcpy(title + 3, fhdr->title, TTLEN - 3);
    title[TTLEN] = '\0';
    char path[PATHLEN];
    post_file_of(currboard, fhdr, path, sizeof(path));
    a_copyitem(path, title, 0, 1);
    b_man();
    return FULLUPDATE;
}

// Shows a post as in the list at line y, after label (may be NULL), for the
// moderation forms. Returns the line below it.
static int
show_post_line(int y, const char *label, int ent, const fileheader_t *fhdr)
{
    char line[ANSILINELEN];
    snprintf(line, sizeof(line), "%s%7d %5.5s %-*s %s", label ? label : "",
             ent, fhdr->date, IDLEN, fhdr->owner, fhdr->title);
    strip_control_sequence(line, line);
    line[stream_col_offset(t_columns - 1, line, NULL)] = '\0';
    mvouts(y, 0, line);
    return y + 1;
}

int
edit_title(int ent, fileheader_t * fhdr, const char *direct)
{
    fileheader_t    tmpfhdr;
    char            genbuf[PATHLEN] = "";
    int allow = 0;

    if (!fhdr)
	return DONOTHING;

    // should we allow edit-title here?
    if (currstat == RMAIL)
	allow = 0;
    else if (HasUserPerm(PERM_BOARDS))
	allow = 2;
    else if (strcmp(BN_ALLPOST, currboard) == 0)
        allow = 0;
    else if (CBRD_IS_BM())
	allow = 1;
    else if (is_file_owner(fhdr, &cuser)) {
	const char *reason = "無法發文";
	char msg[STRLEN];
	boardheader_t *bp;

	assert(0<=currbid-1 && currbid-1<MAX_BOARD);
	bp = getbcache(currbid);
	if ((bp->brdattr & BRD_PETITION) ||
	    (fhdr->filemode & FILE_PETITION) ||
	    fhdr->filename[0] == 'L')		// locked
	    return DONOTHING;

	// owners need the same permission as edit_post
	// reason 1: BM may alter post restrictions to this board
	// reason 2: this account may be occupied by someone else.
	if (!HasUserPerm(PERM_BASIC) ||
	    !CheckPostPerm2(&reason)) {
	    vmsgf("無法修改標題: %s", reason);
	    return FULLUPDATE;
	}
	if (get_board_restriction_reason(currbid, sizeof(msg), msg)) {
	    vmsgf("未達看板發文限制: %s", msg);
	    return FULLUPDATE;
	}
	allow = 1;
    }

    if (!allow)
	return DONOTHING;

    if (currmode & MODE_SELECT) {
        vmsg("請退出搜尋模式後再設定。");
        return READ_REDRAW;
    }
    memcpy(&tmpfhdr, fhdr, sizeof(tmpfhdr));

    if (fhdr && fhdr->title[0])
	strlcpy(genbuf, fhdr->title, TTLEN+1);

    if (getdata_buf(b_lines - 1, 0, "標題：", tmpfhdr.title, TTLEN, DOECHO)) {
	// check TN_ANNOUNCE again for non-BMs...
	tn_safe_strip(tmpfhdr.title);
    }

    if (allow >= 2) {
        char datebuf[6];
        getdata_buf(b_lines - 1, 0, "作者：", tmpfhdr.owner, IDLEN + 2, DOECHO);
        getdata_str(b_lines - 1, 0, "日期：", datebuf, 6, DOECHO, tmpfhdr.date);
        // Normalize date to %.5s
        SNPRINTF(tmpfhdr.date, "%5.5s", datebuf);
    }
    if (memcmp(&tmpfhdr, fhdr, sizeof(tmpfhdr)) == 0)
        return FULLUPDATE;

    int fee = check_title_change_fee(fhdr, tmpfhdr.title);
    if (fee > 0) {
        reload_money();
        if (cuser.money < fee) {
            vmsgf("您身上的" MONEYNAME "不夠，修改此標題需扣除全部稿費 %d " MONEYNAME, fee);
            return FULLUPDATE;
        }
    }

    // Moderators changing posts of others are recorded in the modlog, shown
    // in a full screen form.
    bof_modlog_t log;
    bool by_mod = currbid > 0 &&
                  (allow >= 2 || !is_file_owner(fhdr, &cuser));
    int y_confirm = b_lines - 1;
    if (by_mod) {
        // "修改文章標題 (date author)", with the new date and author too if
        // they changed, then the titles.
        const char *d0 = fhdr->date, *d1 = tmpfhdr.date;
        while (*d0 == ' ')
            d0++;
        while (*d1 == ' ')
            d1++;
        if (strcmp(fhdr->owner, tmpfhdr.owner) != 0 ||
            strncmp(fhdr->date, tmpfhdr.date, 5) != 0)
            bof_modlog_init(&log, "修改文章標題 (%.5s %s => %.5s %s)", d0,
                        fhdr->owner, d1, tmpfhdr.owner);
        else
            bof_modlog_init(&log, "修改文章標題 (%.5s %s)", d0, fhdr->owner);
        bof_modlog_add_change(&log, "標題", fhdr->title, tmpfhdr.title);

        int y = modlog_form(currboard, "修改文章標題");
        y = show_post_line(y, "原本: ", ent, fhdr);
        y = show_post_line(y, "改為: ", ent, &tmpfhdr) + 1;
        y_confirm = modlog_preview(y, currboard, NULL, &log) + 1;
    }

    if (fee > 0) {
        getdata(y_confirm, 0, TEMPFORMAT(STRLEN, "修改此標題需扣除全部稿費 %d " MONEYNAME "，確定(Y/N)?[n] ", fee), genbuf, 3, LCECHO);
    } else {
        getdata(y_confirm, 0, "確定(Y/N)?[n] ", genbuf, 3, LCECHO);
    }
    if (genbuf[0] != 'y')
        return FULLUPDATE;

    if (fee > 0)
        tmpfhdr.multi.money = 0;

    // Take the fee right before the .DIR change, and only if it is all
    // there (see edit_post()); a kick can't split the two, and a failed
    // change gives it back.
    sigset_t old_set;
    block_abort_signals(&old_set);
    int short_fee = 0, changed = 0;
    if (fee > 0 &&
        pay_if_enough(fee, "%s 看板修改此標題扣除稿費: %s", currboard, tmpfhdr.title) < 0) {
        short_fee = 1;
    } else {
        bof_actor_t me = bof_me();
        int32_t money = tmpfhdr.multi.money;
        bof_edit_post_t req = {
            .post = bof_ref(direct, ent, fhdr), .name = tmpfhdr.title,
            .bbs_owner = tmpfhdr.owner, .bbs_date = tmpfhdr.date,
            .bbs_money = &money, .bbs_modlog = by_mod ? &log : NULL,
        };
        fileheader_t updated;
        bof_post_response_t res = { .bbs_header = &updated };
        changed = bof_edit_post(&me, &req, &res) == BOF_OK;
        if (changed)
            post_record_changed(direct, ent, &updated);
        if (!changed && fee > 0)
            pay(-fee, "%s 看板修改標題失敗，退還扣除的稿費: %s", currboard, tmpfhdr.title);
    }
    restore_abort_signals(&old_set);
    if (short_fee) {
        vmsgf("您身上的" MONEYNAME "不夠，修改此標題需扣除全部稿費 %d " MONEYNAME, fee);
        return FULLUPDATE;
    }
    if (!changed) {
        vmsg(bof_fail_msg("抱歉，系統忙碌中，請稍後再試。"));
        return FULLUPDATE;
    }
    if (fee > 0)
        vmsgf("修改此標題分類，扣除全部稿費 %d " MONEYNAME "。", fee);
    // Sync caller.
    memcpy(fhdr, &tmpfhdr, sizeof(*fhdr));
    return FULLUPDATE;
}


static bool
has_voted_post(int ent, const fileheader_t *fhdr, const char *direct)
{
    if (!BOF_FILES_ARE_CACHE || (fhdr->upvote == 0 && fhdr->downvote == 0))
        return false;

    bof_actor_t me = bof_me();
    bof_post_like_t one, *votes = NULL;
    bof_list_post_likes_t req = { .post = bof_ref(direct, ent, fhdr), .limit = 1 };
    bof_list_post_likes_response_t res = { .post_likes = &one };
    if (bof_list_post_likes(&me, &req, &res) != BOF_OK || res.bbs_total <= 0)
        return false;

    int count = res.count;
    const bof_post_like_t *list = &one;
    if (res.bbs_total > 1) {
        votes = calloc(res.bbs_total, sizeof(*votes));
        if (!votes)
            return false;
        req.limit = res.bbs_total;
        res.post_likes = votes;
        res.count = 0;
        if (bof_list_post_likes(&me, &req, &res) != BOF_OK) {
            free(votes);
            return false;
        }
        count = res.count;
        list = votes;
    }

    bool voted = false;
    for (int i = 0; i < count; i++) {
        if (list[i].score != 0 &&
            strcasecmp(list[i].creator, cuser.userid) == 0) {
            voted = true;
            break;
        }
    }
    free(votes);
    return voted;
}

int
comment(int ent, fileheader_t * fhdr, const char *direct)
{
    // msg: with nest.svc, a comment of several lines (COMMENT_MAX_LINES).
    char            buf[PATHLEN], msg[STRLEN * COMMENT_MAX_LINES];
    const char	    *myid = cuser.userid;
    char	    aligncmt = 0;
    char	    mynick[IDLEN+1];
    static const char *ctype[RECTYPE_SIZE] = {
		       "推", "噓", "→",
		   };
    static const char *ctype_attr[RECTYPE_SIZE] = {
		       ANSI_COLOR(1;33),
		       ANSI_COLOR(1;31),
		       ANSI_COLOR(1;37),
		   };
    static const char *ctype_long[RECTYPE_SIZE] = {
		       "值得推薦",
		       "給它噓聲",
		       "只加→註解",
		   };
    int             type, maxlength, legacy_vote = 0;
    bool            already_voted = false;
    boardheader_t  *bp;
    static time4_t  lastcomment = 0;
    static char lastcomment_fname[FNSIZE] = "";
    int logIP = 0;
    int ymsg = b_lines -1;
    const char *reason = "權限不足";
    bool forced = false;

    if (!fhdr || !fhdr->filename[0])
	return DONOTHING;

    assert(0<=currbid-1 && currbid-1<MAX_BOARD);
    bp = getbcache(currbid);

    if (fhdr->filename[0] == 'L' ||
        ((fhdr->filemode & FILE_MARKED) && (fhdr->filemode & FILE_SOLVED))) {
	vmsg("抱歉, 禁止" COMMENT_STR);
	return FULLUPDATE;
    }
    // Moderators (and up) may still comment on a board closed to comments,
    // e.g. to reply with the result on a site board, without opening it
    // to everyone and closing it again.
    if (bp->brdattr & BRD_NO_COMMENTS) {
	if (!psb_check_perm(PERM_BM | PERM_GROUP_OP | PERM_GROUP_LEAD)) {
	    vmsg("抱歉, 禁止" COMMENT_STR);
	    return FULLUPDATE;
	}
	if (vans("此板目前禁止" COMMENT_STR "，要以管理身份強制" COMMENT_STR "嗎？ [y/N]: ") != 'y')
	    return FULLUPDATE;
	forced = true;
    }
    if (!CheckPostPerm2(&reason))
    {
	vmsgf("無法" COMMENT_STR ": %s", reason); //  "(可按大寫 I 查看限制)"
	return FULLUPDATE;
    }

    if (IS_ENABLED(CONFIG_SAFE_ARTICLE_DELETE) &&
	(fhdr->filename[0] == '.' || fhdr->owner[0] == '-')) {
	vmsg("本文已刪除");
	return FULLUPDATE;
    }

    if ((bp->brdattr & BRD_PETITION) || (fhdr->filemode & FILE_PETITION))
    {
	do_petition_reply(fhdr);
	return FULLUPDATE;
    }

    if (!IS_ENABLED(CONFIG_DEBUG) &&
        get_board_restriction_reason(currbid, sizeof(msg), msg))
    {
	vmsgf("未達看板發文限制: %s", msg);
	return FULLUPDATE;
    }

    aligncmt = (bp->brdattr & BRD_ALIGNEDCMT) ? 1 : 0;
    if(CBRD_IS_BM() || HasUserPerm(PERM_SYSOP))
    {
	/* I'm BM or SYSOP. */
    }
    else if (!IS_ENABLED(CONFIG_RATING) && (bp->brdattr & BRD_NO_FAST_COMMENT))
    {
	int64_t el = time4_diff(now, lastcomment);
	int d = (time4_is_valid(lastcomment) && el < bp->fastcomment_pause) ?
	    (int)(bp->fastcomment_pause - el) : 0;
	if (d > 0)
	{
	    vmsgf("本板禁止快速連續" COMMENT_STR "，請再等 %d 秒", d);
	    return FULLUPDATE;
	}
    }
    {
	// kcwu
	static unsigned char lastcomment_minute = 0;
	static unsigned short comment_in_minute = 0;
	unsigned char now_in_minute = (unsigned char)(now / 60);
	if(now_in_minute != lastcomment_minute) {
	    comment_in_minute = 0;
	    lastcomment_minute = now_in_minute;
	}
	comment_in_minute++;
	if(comment_in_minute>60) {
	    vmsg("系統禁止短時間內大量" COMMENT_STR);
	    return FULLUPDATE;
	}
    }
    {
	// kcwu
	char path[PATHLEN];
	bof_post_ref_t ref = bof_ref(direct, ent, fhdr);
	if (bof_bbs_get_post_file(&ref, path, sizeof(path)) != BOF_OK)
	    setdirpath(path, direct, fhdr->filename);
	off_t size = dashs(path);
	// nest.svc limits the lines of the comments itself, not the file,
	// whose article may be large (BBSmovie): bbs_post_too_large.
	if (!BOF_FILES_ARE_CACHE && size > 5*1024*1024) {
	    vmsg("檔案太大, 無法繼續" COMMENT_STR ", 請另撰文發表");
	    return FULLUPDATE;
	}

	if (size > 100*1024) {
	    int64_t el = time4_diff(now, lastcomment);
	    int d = (time4_is_valid(lastcomment) && el < 10) ?
		(int)(10 - el) : 0;
	    if (d > 0) {
		vmsgf("本文已過長, 禁止快速連續" COMMENT_STR ", 請再等 %d 秒", d);
		return FULLUPDATE;
	    }
	}
    }

    if (content_precheck(CONTENT_KIND_COMMENT, NULL))
	return FULLUPDATE;

    type = RECTYPE_GOOD;

    // why "recommend == 0" here?
    // some users are complaining that they like to fxck up system
    // with lots of recommend one-line text.
    // since we don't support recognizing update of recommends now,
    // they tend to use the counter to identify whether an arcitle
    // has new recommends or not.
    // so, make them happy here.
    if (IS_ENABLED(CONFIG_RATING)) {
	// With ratings (CONFIG_RATING), comments stay plain (RECTYPE_ARROW).
	// Under UF_LEGACY_RECOMMEND, ask 1/2/3 first and apply 1/2 via
	// VotePostRecord() after the comment is saved.
	type = RECTYPE_ARROW;
	if ((cuser.uflag & UF_LEGACY_RECOMMEND) &&
	    (bp->brdattr & BRD_SCORE)) {
	    if (has_voted_post(ent, fhdr, direct)) {
	        already_voted = true;
	        if (!IS_ENABLED(CONFIG_NEST)) {
	            move(ymsg--, 0); clrtoeol();
	            outs("已評分過，使用留言方式\n");
	        }
	    } else {
	        move(b_lines, 0); clrtoeol();
	        outs(ANSI_COLOR(1) "您覺得這篇文章 ");
	        outs(ANSI_COLOR(1;33) "1.值得推薦 ");
	        if (!(bp->brdattr & BRD_NO_DOWNVOTE))
	            outs(ANSI_COLOR(1;31) "2.給它噓聲 ");
	        outs(ANSI_COLOR(1;37) "3.只留言 ");
	        prints(ANSI_RESET "[%d]? ", RECTYPE_DEFAULT + 1);

	        int ch = vkey();
	        move(b_lines, 0); clrtoeol();
	        if (ch == Ctrl('C') || ch == KEY_ESC)
	            return FULLUPDATE;
	        if (ch == '2' && !(bp->brdattr & BRD_NO_DOWNVOTE))
	            legacy_vote = -1;
	        else if (ch == '3')
	            legacy_vote = 0;
	        else
	            legacy_vote = 1;
	    }
	}
    }
    // no matter it is first time or not
    else if (is_file_owner(fhdr, &cuser))
    {
	// owner recommend
	type = RECTYPE_ARROW;
	move(ymsg--, 0); clrtoeol();
	outs("作者本人, 使用 → 加註方式\n");
    }
    else if (!IS_ENABLED(CONFIG_DEBUG) && !CBRD_IS_BM() &&
	    time4_diff(now, lastcomment) < 90) {
	// too close
	type = RECTYPE_ARROW;
	move(ymsg--, 0); clrtoeol();
	outs("時間太近, 使用 → 加註方式\n");
    }

    else
    {
	int i;

	move(b_lines, 0); clrtoeol();
	outs(ANSI_COLOR(1)  "您覺得這篇文章 ");

	for (i = 0; i < RECTYPE_SIZE; i++)
	{
	    if (i == RECTYPE_BAD && (bp->brdattr & BRD_NO_DOWNVOTE))
		continue;
	    outs(ctype_attr[i]);
	    prints("%d.", i+1);
	    outs(ctype_long[i]);
	    outc(' ');
	}
	prints(ANSI_RESET "[%d]? ",
		RECTYPE_DEFAULT+1);

	type = vkey();

	if (!isascii(type) || !isdigit(type))
	{
	    type = RECTYPE_DEFAULT;
	} else {
	    type -= '1';
	    if (type < 0 || type > RECTYPE_MAX)
		type = RECTYPE_DEFAULT;
	}

	if( (bp->brdattr & BRD_NO_DOWNVOTE) && (type == RECTYPE_BAD))
	    type = RECTYPE_ARROW;
	assert(type >= 0 && type <= RECTYPE_MAX);

	move(b_lines, 0); clrtoeol();
    }

    // warn if article is outside post
    if (strchr(fhdr->owner, '.')  != NULL)
    {
	move(ymsg--, 0); clrtoeol();
	outs(ANSI_COLOR(1;31)
	    "◆這篇文章來自匿名板或外站轉信板，原作者可能無法看到" COMMENT_STR "。"
	    ANSI_RESET "\n");
    }

    // warn if in non-standard mode
    {
	const char *p = strrchr(direct, '/');
	if (!p || strcmp(p+1, FN_DIR) != 0)
	{
	    ymsg --;
	    move(ymsg--, 0); clrtoeol();
	    outs(ANSI_COLOR(1;33)
	    "◆您正在搜尋(標題、作者...)或其它特殊列表模式，"
	    COMMENT_STR "計數與修改記錄將會分開計算。"
	    ANSI_RESET "\n"
	    "  若想正常計數請先左鍵退回正常列表模式。\n");
	}
    }

    if(type >  RECTYPE_MAX || type < 0)
	type = RECTYPE_ARROW;

    if (bp->brdattr & BRD_COMMENT_SHOWIP)
	logIP = 1;

    if (IS_ENABLED(CONFIG_ANGEL) && HasUserPerm(PERM_ANGEL) && (bp->brdattr & BRD_ANGELANONYMOUS) &&
	vans("要使用小天使匿名" COMMENT_STR "嗎？ [Y/n]: ") != 'n')
    {
	// angel push
	mynick[0] = 0;
	angel_load_my_fullnick(mynick, sizeof(mynick));
	myid = mynick;
    }

    if (aligncmt)
    {
	// left align, voted by LydiaWu and LadyNotorious
	SNPRINTF(buf, "%-*s", IDLEN, myid);
	STRLCPY(mynick, buf);
	myid = mynick;
    }

    // The room left in the line of the comment (bof makes the line).
    maxlength = bof_bbs_comment_width(myid, logIP);
    if (IS_ENABLED(CONFIG_NEST)) {
	// nest.svc keeps a comment as what was typed, without a type (no
	// push, boo or arrow): the article shows it in its own format.
	sprintf(buf, "%s: ", myid);
    } else {
	sprintf(buf, "%s%s%s %s: ",
		ctype_attr[type], ctype[type], ANSI_RESET, myid);
    }

    move(b_lines, 0);
    clrtoeol();

    if (IS_ENABLED(CONFIG_NEST)) {
        // nest.svc keeps a comment of several lines, as one floor, laid out
        // as the article shows it: "userid: text", further lines under it.
        const comment_theme_t *thm = comment_get_theme(comment_pref_theme());
        char prefix[STRLEN];
        int idlen = strlen(myid);
        while (idlen > 0 && myid[idlen - 1] == ' ')
            idlen--;    // aligncmt pads it; the article does its own
        snprintf(prefix, sizeof(prefix), "%s%.*s:" ANSI_RESET,
                 thm->color_commenter, idlen, myid);
        msg[0] = '\0';
        vtextarea_opts_t opts = {
            .line_prompt = already_voted ?
                ANSI_COLOR(1;33) "已評分過，使用留言方式" ANSI_RESET "\n"
                ANSI_COLOR(1;36) "請輸入" COMMENT_STR ANSI_RESET " (Tab/Ctrl-I 改為多行)" :
                ANSI_COLOR(1;36) "請輸入" COMMENT_STR ANSI_RESET " (Tab/Ctrl-I 改為多行)",
            .prompt = already_voted ?
                ANSI_COLOR(1;33) "已評分過，使用留言方式" ANSI_RESET "\n"
                ANSI_COLOR(1;36) "請輸入" COMMENT_STR ANSI_RESET
                " (Enter換行, ^X送出, ^C取消)" :
                ANSI_COLOR(1;36) "請輸入" COMMENT_STR ANSI_RESET
                " (Enter換行, ^X送出, ^C取消)",
            .caption = " " COMMENT_STR " ",
            .line_prefix = prefix,
            .max_rows = COMMENT_MAX_LINES,
            .width = COMMENT_LINE_LEN,
            .paragraphs = true, // nest.svc wraps them as the area did
        };
        if (vtextarea(msg, sizeof(msg), &opts) <= 0 || !msg[0])
            return FULLUPDATE;  // (it asks to confirm itself)
    } else if (!getdata(b_lines, 0, buf, msg, maxlength, DOECHO))
	return FULLUPDATE;

    // make sure to do modification
    if (!IS_ENABLED(CONFIG_NEST))
    {
        // to hold ':wq', ':q!' 'ZZ'
	char ans[2];
	sprintf(buf+strlen(buf),
		ANSI_REVERSE "%-*s" ANSI_RESET " 確定[y/N]:",
		maxlength, msg);
	move(b_lines, 0);
	clrtoeol();
	if(!getdata(b_lines, 0, buf, ans, sizeof(ans), LCECHO))
            return FULLUPDATE;
        if (ans[0] == 'y' ||
            strncmp(ans, ":w", 2) == 0 ||
            strcmp(ans, "zz") == 0) {
            // success!
        } else
            return FULLUPDATE;
    }

    if (content_check(CONTENT_KIND_COMMENT, NULL, 0, 0, NULL, NULL, msg))
	return FULLUPDATE;

    STATINC(STAT_COMMENT);
    LOG_IF(LOG_CONF_PUSH, file_appendf("log/push",
                                    "%s %d %s %s %s\n", cuser.userid, (int)now,
                                    currboard, fhdr->filename, msg));
#ifdef USE_COMMENTD
    if (site_is_commentd_disabled()) {
	// do nothing
    } else
    if (CommentsAddRecord(bp->brdname, fhdr->filename, type, msg)) {
        vmsg("錯誤: 資料庫連線異常，無法寫入。請稍候再試。");
        return FULLUPDATE;
    }
#endif

    site_on_comment(bp, fhdr, type, myid, msg);

    bof_bbs_format_comment(buf, sizeof(buf),
                           type == RECTYPE_GOOD ? 1 :
                           type == RECTYPE_BAD ? -1 : 0,
                           myid, msg, logIP ? FROMHOST : NULL, now);

    if (CommentAddRecord(bp->brdname, direct, fhdr, ent, type, msg, buf) < 0)
        return DIRCHANGED;

    if (legacy_vote != 0)
        VotePostRecord(bp->brdname, direct, fhdr, ent, legacy_vote);

    if (forced) {
	bof_modlog_t log;
	bof_modlog_init(&log, "禁止" COMMENT_STR "時強制" COMMENT_STR);
	bof_modlog_add_post(&log, fhdr);
	bof_modlog_add(&log, COMMENT_STR, "%s %s", ctype[type], msg);
	modlog(bp->brdname, NULL, &log);
    }

    lastcomment = now;
    STRLCPY(lastcomment_fname, fhdr->filename);
    return FULLUPDATE;
}

// Ratings (CONFIG_RATING): pushes and boos apart from comments, one per
// person (Lemmy's CreatePostLike), on boards that rate posts (BRD_SCORE).
typedef struct {
    bof_post_like_t *votes;
    int count;
    int up_count;
    int down_count;
    int ent;
    fileheader_t fhdr;
    const char *direct;
} vote_view_ctx_t;

static int vote_post_prompt(int ent, fileheader_t *fhdr, const char *direct,
                            bool allow_details);

static int
vote_view_header(PSB_CTX *ctx)
{
    vote_view_ctx_t *cx = (vote_view_ctx_t *)ctx->cmd.priv;
    char sub[128];
    snprintf(sub, sizeof(sub), "推:%d 噓:%d 淨分:%+d (共 %d 筆)",
             cx->up_count, cx->down_count, cx->up_count - cx->down_count,
             ctx->cmd.total);
    vs_draw_hdr2("文章評分明細", sub);
    move(1, 0);
    prints(ANSI_COLOR(1;37) "  編號   評分時間             評分值     評分者        來源 IP" ANSI_RESET "\n");
    return 0;
}

static int
vote_view_renderer(int idx, PSB_CTX *ctx)
{
    vote_view_ctx_t *cx = (vote_view_ctx_t *)ctx->cmd.priv;
    const bof_post_like_t *v = &cx->votes[idx];

    char timestr[32] = "";
    if (v->published > 0) {
        time_t t = (time_t)v->published;
        struct tm *tm = localtime(&t);
        if (tm)
            strftime(timestr, sizeof(timestr), "%Y/%m/%d %H:%M:%S", tm);
    }

    const char *vtype = (v->score > 0) ? ANSI_COLOR(1;33) "推   (+1)" ANSI_RESET :
                        (v->score < 0) ? ANSI_COLOR(1;31) "噓   (-1)" ANSI_RESET :
                                        ANSI_COLOR(1;37) "取消 ( 0)" ANSI_RESET;

    // Deviation: Lemmy shows voters' IPs to admins only; here everyone sees
    // them, as votes come from comments, which show IPs. Web (bof actors
    // with a person) still hides them.
    prints("  [%3d]  %-19s  %s  " ANSI_COLOR(1;36) "%-12s" ANSI_RESET "  %s",
           idx + 1, timestr, vtype, v->creator,
           v->bbs_from[0] ? v->bbs_from : "-");
    return 0;
}

static int
vote_view_load(vote_view_ctx_t *cx)
{
    // Lemmy's ListPostLikes, through BoF: how many first, then all of them.
    bof_actor_t me = bof_me();
    bof_post_like_t one, *votes = NULL;
    bof_list_post_likes_t req = {
        .post = bof_ref(cx->direct, cx->ent, &cx->fhdr),
        .limit = 1,
    };
    bof_list_post_likes_response_t res = { .post_likes = &one };
    int count = 0;

    if (bof_list_post_likes(&me, &req, &res) != BOF_OK)
        return -1;
    if (res.bbs_total > 0 && (votes = calloc(res.bbs_total, sizeof(*votes)))) {
        req.limit = res.bbs_total;
        res.post_likes = votes;
        if (bof_list_post_likes(&me, &req, &res) == BOF_OK)
            count = res.count;
    }
    free(cx->votes);
    cx->votes = votes;
    cx->count = count;
    cx->up_count = 0;
    cx->down_count = 0;
    for (int i = 0; i < count; i++) {
        if (votes[i].score > 0)
            cx->up_count++;
        else if (votes[i].score < 0)
            cx->down_count++;
    }
    return count;
}

static int
vote_view_cmd_rate(cmd_ctx_t *ctx)
{
    vote_view_ctx_t *cx = (vote_view_ctx_t *)ctx->priv;
    vote_post_prompt(cx->ent, &cx->fhdr, cx->direct, false);
    if (vote_view_load(cx) >= 0) {
        ctx->total = cx->count;
        if (ctx->curr >= ctx->total)
            ctx->curr = ctx->total > 0 ? ctx->total - 1 : 0;
    }
    ctx->redraw = true;
    return 0;
}

static const cmd_t vote_view_cmds[] = {
    { '%', "評分", "對此文章評分(推/噓/取消)", vote_view_cmd_rate, 0, CMD_PRIO_HIGH },
    { 0, NULL, NULL, NULL, 0, CMD_PRIO_NONE },
};

static int
view_post_votes(int ent, const fileheader_t *fhdr, const char *direct)
{
    vote_view_ctx_t cx = {
        .ent = ent,
        .fhdr = *fhdr,
        .direct = direct,
    };
    int rc = vote_view_load(&cx);
    if (rc < 0) {
        vmsg("無法取得評分資料");
        return FULLUPDATE;
    }
    if (rc == 0) {
        free(cx.votes);
        vmsg("此文章尚無評分紀錄");
        return FULLUPDATE;
    }

    PSB_CTX ctx = {
        .cmd = {
            .total = cx.count,
            .priv = &cx,
            .caption = " 評分明細 ",
        },
        .header_lines = 2,
        .footer_lines = 1,
        .header = vote_view_header,
        .renderer = vote_view_renderer,
        .cmds = vote_view_cmds,
    };

    psb_main(&ctx);

    free(cx.votes);
    return FULLUPDATE;
}

static int
vote_post_prompt(int ent, fileheader_t * fhdr, const char *direct,
                 bool allow_details)
{
    boardheader_t *bp;
    int vote = 0;
    const char *reason = "權限不足";

    if (!fhdr || !fhdr->filename[0] || currstat == RMAIL || currbid <= 0)
	return DONOTHING;

    assert(0 <= currbid - 1 && currbid - 1 < MAX_BOARD);
    bp = getbcache(currbid);
    if (!bp)
	return DONOTHING;

    if (!(bp->brdattr & BRD_SCORE)) {
	vmsg("本板未開放評分");
	return FULLUPDATE;
    }
    if (fhdr->filename[0] == 'L' ||
        ((fhdr->filemode & FILE_MARKED) && (fhdr->filemode & FILE_SOLVED))) {
	vmsg("抱歉, 禁止評分");
	return FULLUPDATE;
    }
    if (IS_ENABLED(CONFIG_SAFE_ARTICLE_DELETE) &&
	(fhdr->filename[0] == '.' || fhdr->owner[0] == '-')) {
	vmsg("本文已刪除");
	return FULLUPDATE;
    }
    const char *mute_reason = muted_msg(currboard);
    if (mute_reason) {
	vmsgf("無法評分: %s", mute_reason);
	return FULLUPDATE;
    }
    if (!CheckPostPerm2(&reason)) {
	vmsgf("無法評分: %s", reason);
	return FULLUPDATE;
    }

    char msg[STRLEN];
    if (!IS_ENABLED(CONFIG_DEBUG) &&
        get_board_restriction_reason(currbid, sizeof(msg), msg)) {
	vmsgf("未達看板發文限制: %s", msg);
	return FULLUPDATE;
    }

    move(b_lines, 0);
    clrtoeol();
    outs(ANSI_COLOR(1) "您覺得這篇文章 ");
    outs(ANSI_COLOR(1;33) "1." ANSI_RESET "值得推薦(推) ");
    if (!(bp->brdattr & BRD_NO_DOWNVOTE)) {
	outs(ANSI_COLOR(1;31) "2." ANSI_RESET "不喜歡(噓) ");
    }
    outs(ANSI_COLOR(1;37) "0." ANSI_RESET "取消評分 ");
    if (allow_details)
	outs(ANSI_COLOR(1;36) "V." ANSI_RESET "評分明細 ");
    outs("[1]? ");

    int ch = vkey();
    if (allow_details && (ch == 'v' || ch == 'V' || ch == '3')) {
        return view_post_votes(ent, fhdr, direct);
    } else if (ch == '1' || ch == '\r' || ch == '\n' || ch == ' ') {
	vote = 1;
    } else if (ch == '2') {
	if (bp->brdattr & BRD_NO_DOWNVOTE) {
	    vmsg("本板不開放噓文");
	    return FULLUPDATE;
	}
	vote = -1;
    } else if (ch == '0') {
	vote = 0;
    } else {
	move(b_lines, 0);
	clrtoeol();
	return FULLUPDATE;
    }

    move(b_lines, 0);
    clrtoeol();
    int rc = VotePostRecord(bp->brdname, direct, fhdr, ent, vote);
    if (rc == -2) {
	// The storage keeps votes only with comments (the files of a board).
	vmsg("本站尚不支援單獨評分");
	return FULLUPDATE;
    }
    if (rc < 0) {
	vmsg(bof_fail_msg("評分失敗"));
	return FULLUPDATE;
    }

    if (rc == 1) {
	if (vote)
	    vmsg("已評分過，未重覆計分");
    } else if (vote == 1)
	vmsg("已推");
    else if (vote == -1)
	vmsg("已噓");
    else
	vmsg("已取消評分");

    return FULLUPDATE;
}

static int
vote_post(int ent, fileheader_t * fhdr, const char *direct)
{
    boardheader_t *bp;

    if (!fhdr || !fhdr->filename[0] || currstat == RMAIL || currbid <= 0)
	return DONOTHING;
    assert(0 <= currbid - 1 && currbid - 1 < MAX_BOARD);
    bp = getbcache(currbid);
    if (!bp)
	return DONOTHING;

    // Boards that do not rate posts (or users in legacy mode) comment instead.
    if (!(bp->brdattr & BRD_SCORE) || (cuser.uflag & UF_LEGACY_RECOMMEND))
        return comment(ent, fhdr, direct);

    return vote_post_prompt(ent, fhdr, direct, true);
}

// Why del_range() skips a record, or NULL to delete it.
static const char *
del_range_bypass(const fileheader_t *fh, const char *direct, int check_mark,
                 int is_board)
{
    /* FILE_BOTTOM aliases FILE_MULTI in mail. */
    if (is_board && (fh->filemode & FILE_BOTTOM))
        return "置底文章";
    if (check_mark && fh->filemode & FILE_MARKED)
        return "標記為 m 的項目";
    if (dashd(TEMP_DIRPATH(direct, fh->filename)))
        return "子目錄";
    return NULL;
}

// How many of the records del_range() deletes.
static int
del_range_count(const fileheader_t *recs, int num, const char *direct,
                int check_mark, int is_board)
{
    int n = 0;
    for (int i = 0; i < num; i++)
        if (!del_range_bypass(recs + i, direct, check_mark, is_board))
            n++;
    return n;
}

// What del_range() puts in the modlog, also previewed before confirming.
static void
del_range_modlog(bof_modlog_t *log, int num1, int num2, int count)
{
    bof_modlog_init(log, "範圍移除文章");
    bof_modlog_add(log, "範圍", "#%d - #%d (%d 篇)", num1, num2, count);
}

int
del_range(int ent GCC_UNUSED, const fileheader_t *fhdr GCC_UNUSED,
          const char *direct, const char *backup_direct,
          const char *modlog_board)
{
    // When modlog_board is set, a reason is asked and the deletion is put
    // in the modlog.
    char log_reason[MODLOG_REASON_LEN] = "";
    char            numstr[8];
    int             num1, num2, num, cdeleted = 0;
    fileheader_t *recs = NULL;
    int ret = 0;
    int check_mark = 1;

    /* 有三種情況會進這裡, 信件, 看板, 精華區 */
    // 檢查的方法是看 *direct:
    //  'b' = 看板 boards/%c/%s/*
    //  'm' = 精華區 man/.../* or man/boards/%c/%s/.../*
    //  'h' = 信箱 home/%c/%s/* 或信箱精華區 home/%c/%s/man/.../*
    int is_board = (*direct == 'b'),
        // is_home = (*direct == 'h'),
        is_man = (*direct == 'm');
    char mailbox[PATHLEN];
    int is_mailbox = currstat == RMAIL &&
        strcmp(direct, (sethomedir(mailbox, cuser.userid), mailbox)) == 0;

    int use_safe_delete = 0;

    if (IS_ENABLED(CONFIG_SAFE_ARTICLE_DELETE) && is_board) {
        boardheader_t  *bp = getbcache(currbid);
        if (bp->nuser >= SAFE_ARTICLE_DELETE_NUSER)
            use_safe_delete = 1;
    }

    /* rocker.011018: 串接模式下還是不允許刪除比較好 */
    if (currmode & MODE_SELECT) {
	vmsg("請先回到正常模式後再進行刪除...");
	return FULLUPDATE;
    }

    // let's do a full screen delete. Moderators remove posts of others.
    clear();
    vs_hdr(modlog_board ? "移除範圍" : "刪除範圍");

    getdata(2, 0, "起點: ", numstr, 7, DOECHO);
    num1 = atoi(numstr);
    if (num1 <= 0) {
        vmsg("起點有誤");
        return FULLUPDATE;
    }
    getdata(3, 0, "終點: ",numstr, 7, DOECHO);
    num2 = atoi(numstr);
    if (num2 < num1) {
        vmsg("終點有誤");
        return FULLUPDATE;
    }
    num = num2 - num1 + 1;
    if (num > 1000) {
        vmsg("請勿一次刪除超過 1000 篇。");
        return FULLUPDATE;
    }

    // verify the results
    // TODO kcwu suggested to check only first/end and compare
    // timestamp. that's a good idea and more efficient.
    recs = (fileheader_t*) malloc ( num * sizeof(fileheader_t));
    bof_get_posts_t greq = {
        .community = currboard, .bbs_dir = direct, .bbs_start = num1,
        .limit = num,
    };
    bof_get_posts_response_t gres = { .posts = recs };
    // BoF keeps the posts of boards; the mailbox and the announcement
    // areas are read as they are.
    if (!recs ||
        (is_board ? bof_get_posts(&greq, &gres) != BOF_OK ||
                        gres.count != num :
                    get_fileheaders(direct, recs, num1, num) != num)) {
        free(recs);
        vmsg("無法取得指定範圍的資訊，請退出後稍候再試");
        return FULLUPDATE;
    }
    mvprints(5, 0, "#%06d %-*s %s\n"
                   " . . .\n"
                   "#%06d %-*s %s\n",
                   num1, IDLEN, recs[0].owner, recs[0].title,
                   num2, IDLEN, recs[num-1].owner, recs[num-1].title);

    // HACK: warn if target is man.
    if (is_man) {
        outs("(範圍內的子目錄會被自動跳過，請另行用小 d 刪除)\n");
        // do not check mark in man
        check_mark = 0;
    }

    // The reason and what will be recorded first, then confirm below it.
    int y = 10;
    if (modlog_board) {
        if ((y = modlog_ask_reason(modlog_board, 9, log_reason,
                                   sizeof(log_reason))) < 0) {
            free(recs);
            return FULLUPDATE;
        }
        bof_modlog_t log;
        del_range_modlog(&log, num1, num2,
                         del_range_count(recs, num, direct, check_mark,
                                         is_board));
        y = modlog_preview(y, modlog_board, log_reason, &log) + 1;
    }
    getdata(y, 0, MSG_SURE_NY, numstr, 3, LCECHO);
    if (*numstr != 'y') {
        free(recs);
        return FULLUPDATE;
    }

    // ready to start.
    outmsg("處理中,請稍後...");
    refresh();
    ret = 0;
    LOG_IF((LOG_CONF_MASS_DELETE && (num >= 50)),
           log_filef("log/del_range.log",
                     "%s range %d->%d [%s]\n",
                     cuser.userid, num1, num2, direct));
    do {
        int id = num1, i;
        for (i = 0; ret == 0 && i < num; i++) {
            // first, check if the record is ready for being deleted.
            fileheader_t *fh = recs + i;
            const char *bypass = del_range_bypass(fh, direct, check_mark,
                                                  is_board);

            if (bypass) {
                id++;
                mvprints(b_lines-1, 0, "跳過%s: %s\n", bypass, fh->title);
                doupdate();
                continue;
            }

            // Posts of a board are removed through bof (archived in the
            // board, as backup_direct is direct for boards).
            if (is_board) {
                bof_actor_t me = bof_me();
                bof_remove_post_t req = {
                    .post = bof_ref(direct, id, fh), .removed = 1,
                    .bbs_keep_record = use_safe_delete,
                };
                bof_post_result_t res;
                if (bof_remove_post(&me, &req, &res) != BOF_OK) {
                    ret = -1;
                    break;
                }
                if (res.bbs_record_kept)
                    id++;
                if (!IS_DELETE_FILE_CONTENT_OK(res.bbs_content_result)) {
                    ret = -1;
                    break;
                }
                cdeleted++;
                continue;
            }

            // Mails are deleted through bof (to the trash of the mailbox).
            if (is_mailbox) {
                bof_actor_t me = bof_me();
                bof_private_message_ref_t ref = {
                    .bbs_mailbox = cuser.userid, .bbs_filename = fh->filename,
                    .bbs_index = id,
                };
                if (bof_delete_private_message(&me, &ref, 1) != BOF_OK) {
                    ret = -1;
                    break;
                }
                cdeleted++;
                continue;
            }

            if (delete_fileheader(direct, fh, id) == 0) {
                // no need to add id
            } else {
                ret = -1;
                break;
            }
            if (!IS_DELETE_FILE_CONTENT_OK(
                        delete_file_content(direct, fh,
                                            backup_direct, NULL, 0))) {
                ret = -1;
                break;
            }
            cdeleted++;
        }
    } while (0);

    // clean up
    free(recs);
    fixkeep(direct, num1);
    if (modlog_board && cdeleted > 0) {
        bof_modlog_t log;
        del_range_modlog(&log, num1, num2, cdeleted);
        modlog(modlog_board, log_reason, &log);
    }

    if (ret < 0) {
        clear();
        vs_hdr("部份刪除失敗");
        prints("\n\n已刪除了 %d 個檔案，但無法刪除其它檔案。\n", cdeleted);
        outs( "可能是同時有其它人也在進行刪除。請退出此目錄後再重試。\n\n"
              "若此錯誤持續發生，請等約一小時後再重試。\n\n"
              "若到時仍無法刪除，請到 " BN_BUGREPORT " 看板報告。\n");
        vmsg(bof_fail_msg("無法刪除。可能有其它人正在同時刪除。"));
    }

    return (ret < 0 || cdeleted > 0) ? DIRCHANGED : FULLUPDATE;
}

static int
del_range_post(int ent, fileheader_t * fhdr, char *direct)
{
    int ret = 0;
   if (!CBRD_IS_BM())
        return DONOTHING;

    if (currbid) {
        boardheader_t *bp = getbcache(currbid);
        assert(bp);
        if (is_readonly_board(bp->brdname))
            return DONOTHING;
    }

    ret = del_range(ent, fhdr, direct, direct,
                    currboard);
    if (ret == DIRCHANGED) {
        setbtotal(currbid);
        if (currbid > 0) {
            boardheader_t *bp = getbcache(currbid);
            syncnow();
            bp->SRexpire = time4_next(bp->SRexpire, now);
        }
    }
    return ret;
}

static bool
del_post_check_mode(const fileheader_t *fhdr, int mode, char key, const char *label)
{
    if (!(fhdr->filemode & mode))
        return false;
    if (is_board_moderator(currbid))
        vmsgf("文章被%s(%c)，請先解除", label, key);
    else
        vmsgf("文章被%s，無法刪除，請洽板主", label);
    return true;
}

// Mails a post removed by a moderator (at path) back to its author, with
// the reason. Returns 0 on success.
int
mail_removed_post(const char *author, const char *bname, const char *title,
                  const char *reason, const char *path)
{
    char subject[TTLEN + 1];

    if (!author || !*author)
        return -1;
    snprintf(subject, sizeof(subject), "移除文章: %s", title);
    mbs_safe_trim(subject);
    // The usual header (ctime4() ends with a new line), then the post.
    // With bad posts, tell that this is not one: those are mailed by
    // apply_badpost().
    syncnow();
    AUTO_STR(msg, "作者: [系統] 看板: %s\n標題: %s\n時間: %s\n"
             "你在 %s 的發文已被移除%s%s\n%s原文如下：\n\n", bname, subject,
             ctime4(&now), bname,
             reason && *reason ? "，原因：" : "。",
             reason && *reason ? reason : "",
             IS_ENABLED(CONFIG_ASSESS) ?
             "注意這並不是退文只是基於著作權將原信交還，"
             "您的發文資格並不受影響\n" : "");
    if (save_mailbox("[系統]", author, subject, msg, path, 0,
                     MAILSEND_FLAG_NONE, NULL) != MAILSEND_OK)
        return -1;
    sendalert(author, ALERT_NEW_MAIL);
    return 0;
}

// The usual reasons of removing posts, for boards without
// FN_REMOVE_REASONS.
static const char * const remove_reasons_default[] = {
    "廣告", "不當用辭", "人身攻擊", "違反板規", "清理看板",
};

// What del_post() puts in the modlog, also previewed before confirming.
static void
del_post_modlog(bof_modlog_t *log, int as_badpost, const fileheader_t *fh)
{
    bof_modlog_init(log, as_badpost ? "退回文章" : "移除文章");
    bof_modlog_add_post(log, fh);
}

// The title of a post removed by a moderator, kept in its place: as
// set_safedel_fhdr() makes it (b_quick_acl() takes the author from it), with
// the reason. Anonymous authors are not shown.
static void
removed_post_title(char *buf, size_t sz, const fileheader_t *fh, int is_anon,
                   const char *why)
{
    if (is_anon)
        snprintf(buf, sz, "%s%s%s", STR_SAFEREMOVE_TITLE, *why ? ": " : "",
                 why);
    else
        snprintf(buf, sz, "%s <%s>%s%s", STR_SAFEREMOVE_TITLE, fh->owner,
                 *why ? ": " : "", why);
    mbs_safe_trim(buf);
}

static int
del_post(int ent, fileheader_t * fhdr, char *direct)
{
    // The title kept in place of a post removed by a moderator (empty for
    // the default of set_safedel_fhdr()), and whether R changed it.
    char	    newtitle[TTLEN + 1] = "";
    bool            custom_title = false;
    char            genbuf[100], newpath[PATHLEN] = "";
    int             not_owned, is_anon, tusernum, del_ret = 0, as_badpost = 0;
    boardheader_t  *bp;

    assert(0<=currbid-1 && currbid-1<MAX_BOARD);
    bp = getbcache(currbid);

    if (is_readonly_board(bp->brdname))
	return DONOTHING;

    /* TODO recursive lookup */
    if (currmode & MODE_SELECT) {
        vmsg("請回到一般模式再刪除文章");
        return DONOTHING;
    }

    if (del_post_check_mode(fhdr, FILE_BOTTOM, '_', "置底") ||
        del_post_check_mode(fhdr, FILE_MARKED, 'm', "標記"))
        return DONOTHING;

    if (fhdr->owner[0] == '-')
        return DONOTHING;

    is_anon = (fhdr->filemode & FILE_ANONYMOUS);
    tusernum = get_post_author_uid(fhdr);

    not_owned = (tusernum == usernum ? 0: 1);
    if (!CBRD_IS_BM() &&
        (not_owned || !is_file_owner(fhdr, &cuser)))
            return DONOTHING;

    if ((bp->brdattr & BRD_PETITION) && !HasUserPerm(PERM_BOARDS))
	return DONOTHING;

    // user and permission check
    // reason 1: BM may alter post restrictions to this board
    // reason 2: this account may be occupied by someone else.
    if (!HasUserPerm(PERM_BASIC) ||
	!CheckPostPerm() ||
	!CheckPostRestriction(currbid)
	)
	return DONOTHING;

    if ((bp->brdattr & BRD_NOSELFDELPOST) && !CBRD_IS_BM()) {
        vmsg("抱歉，本看板目前禁止自刪文章。");
	return DONOTHING;
    }

    if (fhdr->filename[0]=='L') fhdr->filename[0]='M';

    // Ask in a full screen form, below the post to delete.
    show_post_line(modlog_form(currboard, not_owned ? "移除文章" : "刪除文章"),
                   NULL, ent, fhdr);

    // Moderators deleting posts of others must say why, for the modlog.
    int by_mod = not_owned;
    // Copied as deleting may change the header.
    char log_reason[MODLOG_REASON_LEN] = "";
    char log_title[TTLEN + 1];
    STRLCPY(log_title, fhdr->title);
    fileheader_t log_fh = *fhdr;
    bof_modlog_t log;
    int y = 4;

    // Ask about the bad post before deleting anything: moderators may
    // drop the connection at these prompts.
    // Not for self-owned posts or invalid authors.
    int bp_can = IS_ENABLED(CONFIG_ASSESS) && not_owned && tusernum > 0;
    // TODO use macro for the duration
    int bp_old = bp_can &&
        time4_diff(now, get_fhdr_stamp_ts(fhdr->filename)) > 7 * DAY_SECONDS;

    if (by_mod) {
        // The reason of removing it first, as removing is what is done
        // every time; marking it as a bad post is an extra, asked after.
        // The reason of a bad post is the reason of removing it.
        // Picked from the usual reasons the board keeps (like the removal
        // reasons of Reddit), or else remove_reasons_default.
        y = modlog_ask_reason_list(bp->brdname, y, log_reason,
                                   sizeof(log_reason),
                                   "請選取理由：(在選項上按e可修改預設值, 也可按o輸入一次性理由)" ,
                                   FN_REMOVE_REASONS, remove_reasons_default,
                                   ARRAY_SIZE(remove_reasons_default));
        if (y < 0)
            return FULLUPDATE;
        // bp_can implies by_mod (not owned).
        if (bp_can) {
            // Over how the reason will be recorded, shown again below.
            move(y, 0); clrtobot();
            if (bp_old) {
                outs(ANSI_COLOR(1;33) "退文設定: 文章超過一週 (跳過)"
                     ANSI_RESET);
            } else {
                getdata(y, 0, "同時惡退此文?(y/N/q取消)[N] ", genbuf, 3,
                        LCECHO);
                if (genbuf[0] == 'q')
                    return FULLUPDATE;
                as_badpost = (genbuf[0] == 'y');
                // The answer, in place of the question.
                move(y, 0); clrtoeol();
                outs(as_badpost ?
                     ANSI_COLOR(1;31) "退文設定: 惡退" ANSI_RESET :
                     ANSI_COLOR(1;32) "退文設定: 一般刪文，非退文" ANSI_RESET);
            }
            y += 2;
        }
        // What will be recorded, before confirming.
        del_post_modlog(&log, as_badpost, &log_fh);
        y = modlog_preview(y, bp->brdname, log_reason, &log) + 1;
        // The author gets the post by mail (by apply_badpost() for bad
        // posts), as it is not shown on the board anymore.
        mvouts(y, 0, tusernum > 0 ?
               ANSI_COLOR(1;32) "移除後，原文會寄到作者的信箱。" ANSI_RESET :
               ANSI_COLOR(1;33) "作者帳號已不存在，不會寄回。" ANSI_RESET);
        y += 2;
    }

    // Removing a post of someone else: show the title kept in its place,
    // with the reason. R edits it and removes the post without asking
    // again, as moderators may change the title any time.
    if (IS_ENABLED(CONFIG_SAFE_ARTICLE_DELETE) &&
        not_owned && fhdr->owner[0])
    {
	removed_post_title(newtitle, sizeof(newtitle), fhdr, is_anon,
			   log_reason);
	move(y, 0); clrtobot();
	if (bp->nuser >= SAFE_ARTICLE_DELETE_NUSER) {
	    outs("預計移除後的標題：\n  ");
	    outs(newtitle);
	} else {
	    outs("移除後不保留標題，按 R 可修改標題並保留。");
	}
	getdata(y + 2, 0, "請確定移除(Y/N/R修改標題)?[N]", genbuf, 3, LCECHO);
	if (genbuf[0] == 'r') {
	    char buf[TTLEN + 1];
	    getdata_str(y + 2, 0, "新標題: ", buf, sizeof(buf), DOECHO,
			newtitle);
	    trim(buf);
	    // Empty for the default title.
	    if (*buf)
		STRLCPY(newtitle, buf);
	    custom_title = true;
	    genbuf[0] = 'y';
	}
    } else
    {
	getdata(y, 0, MSG_DEL_NY, genbuf, 3, LCECHO);
    }

    if (genbuf[0] == 'y') {

        // Must have enough money.
        // 算錢前先把文章種類搞清楚
        int del_fee = fhdr->multi.money;
        // freebn/brd_bad: should be done before, but let's make it safer.
        // new rule: only articles with money need updating
        // numpost (to solve deleting cross-posts).
        // INVALIDMONEY_MODES (FILE_BID, FILE_ANONYMOUS, ...) 也都不用扣
        // also check VALID_POST_MONEY in case any error made bad money...
        if (del_fee < 0 ||
            site_is_free_board(currboard) ||
            (currbrdattr & BRD_NOCREDIT) ||
            (fhdr->filemode & INVALIDMONEY_MODES) ||
            del_fee > VALID_POST_MONEY ||
            0)
            del_fee = 0;

        if (!not_owned) {
            reload_money();
            if (cuser.money < del_fee) {
                vmsgf("您身上的" MONEYNAME "不夠，刪除此文要 %d "
                      MONEYNAME, del_fee);
                return FULLUPDATE;
            }
            // Only a first check: the fee is taken below, before the delete,
            // and only if it is still all there.
        }

	// Delete the post and settle its money in one go: a kick from another
	// login (SIGHUP) or a shutdown (SIGTERM) anywhere between the author's
	// fee, delete_fileheader() and the pay/numposts updates below would
	// leave them apart: a post gone with its money kept, or a fee taken for
	// a post still there. The copy for the author is made inside too, so a
	// kick can't leave it behind. (No tty read runs until the restore,
	// which block_abort_signals() requires.)
	sigset_t old_set;
	block_abort_signals(&old_set);

        // The author's fee first, and only if it is all there: taken after
        // the delete with pay(), which stops at zero, it would let a second
        // login spend the money meanwhile and keep the post's reward.
        if (!not_owned && del_fee > 0 &&
            pay_if_enough(del_fee, "%s 看板 文章自刪清潔費: %s",
                          currboard, fhdr->title) < 0) {
            restore_abort_signals(&old_set);
            vmsgf("您身上的" MONEYNAME "不夠，刪除此文要 %d "
                  MONEYNAME, del_fee);
            return FULLUPDATE;
        }

        // The post to mail to the author, copied before deleting adds who
        // removed it.
        char mailpath[PATHLEN] = "";
        if (by_mod && tusernum > 0 && !as_badpost) {
            int fd;
            setuserfile(mailpath, "removed_XXXXXX");
            if ((fd = mkstemp(mailpath)) < 0) {
                mailpath[0] = '\0';
            } else {
                close(fd);
                char src[PATHLEN];
                bof_post_ref_t ref = bof_ref(direct, ent, fhdr);
                if (bof_bbs_get_post_file(&ref, src, sizeof(src)) != BOF_OK ||
                    Copy(src, mailpath) < 0) {
                    unlink(mailpath);
                    mailpath[0] = '\0';
                }
            }
        }

	// Boards with many readers keep a record of the post in the list.
	int keep_record = IS_ENABLED(CONFIG_SAFE_ARTICLE_DELETE) &&
	    (custom_title || bp->nuser >= SAFE_ARTICLE_DELETE_NUSER);
	bof_actor_t actor = bof_me();
	bof_post_ref_t ref = {
	    .community = currboard, .bbs_dir = direct, .bbs_index = ent,
	    .bbs_header = fhdr,
	};
	bof_post_result_t res;
	bof_error_t err;
	if (not_owned) {
	    // bof puts it in the modlog: as a bad post if asked, but not if
	    // the content could not be archived (no bad post then).
	    bof_modlog_t log_plain;
	    if (by_mod) {
		del_post_modlog(&log, as_badpost, &log_fh);
		del_post_modlog(&log_plain, 0, &log_fh);
	    }
	    bof_remove_post_t req = {
		.post = ref, .removed = 1, .reason = log_reason,
		.bbs_keep_record = keep_record, .bbs_title = newtitle,
		.bbs_modlog = by_mod ? &log : NULL,
		.bbs_modlog_unarchived = by_mod ? &log_plain : NULL,
	    };
	    err = bof_remove_post(&actor, &req, &res);
	} else {
	    bof_delete_post_t req = {
		.post = ref, .deleted = 1,
		.bbs_keep_record = keep_record, .bbs_title = newtitle,
	    };
	    err = bof_delete_post(&actor, &req, &res);
	}
	if (err == BOF_OK) {
            // Right after the .DIR change.
	    setbtotal(currbid);

            del_ret = res.bbs_content_result;
            STRLCPY(newpath, res.bbs_archived_path);
            // delete the file reference in BN_ALLPOST, or delete all related
            // posts if we (SYSOP) are working in a special board like
            // BN_NEWIDPOST.
            deleteCrossPost(fhdr, bp->brdname);

            // Below the post shown on line 2, as the questions are done.
            move(4, 0); clrtobot();
            outs(not_owned ? "已移除文章。\n" : "已刪除文章。\n");

            // check delete_file_content for del_ret
            if (!IS_DELETE_FILE_CONTENT_OK(del_ret)) {
                outs("檔案可能已被它人刪除或發生錯誤，"
                     "若持續發生請向" BN_BUGREPORT "報告\n");
            }
            if (del_ret == DELETE_FILE_CONTENT_BACKUP_FAILED) {
                outs(" " ANSI_COLOR(1;31) "* 檔案備份失敗，請至 "
                     BN_BUGREPORT "報告" ANSI_RESET "\n");
            }
	    // badpost assignment, asked before deleting
	    if (!as_badpost) {
	    } else if (!IS_DELETE_FILE_CONTENT_OK(del_ret) || !*newpath) {
                // got error in file deletion (already deleted, also skip badpost)
                outs("退文設定: 已刪或刪除錯誤 (跳過)\n");
                as_badpost = 0;
	    } else {
		apply_badpost(getuserid(tusernum), fhdr, newpath, log_reason);
		outs("原文已隨退文通知寄到作者的信箱。\n");
	    }
            // Mail the post to the author, as it is not shown on the board
            // anymore. apply_badpost() mails bad posts already.
            if (by_mod && tusernum > 0 && !as_badpost && *newpath &&
                IS_DELETE_FILE_CONTENT_OK(del_ret)) {
                if (*mailpath &&
                    mail_removed_post(getuserid(tusernum), bp->brdname,
                                      log_title, log_reason, mailpath) == 0) {
                    outs("原文已寄到作者的信箱。\n");
                } else {
                    outs(ANSI_COLOR(1;31) "* 無法將原文寄到作者的信箱。"
                         ANSI_RESET "\n");
                }
            }

            if (del_fee <= 0)
            {
                // no need to change user record
            }
	    else if (not_owned)
	    {
		// not owner case
		if (tusernum)
		{
		    userec_t xuser;
		    assert(tusernum != usernum);
		    // TODO we're doing redundant i/o here... merge and refine someday
		    if (passwd_sync_query(tusernum, &xuser) == 0) {
			if (xuser.numposts > 0)
			    xuser.numposts--;
			passwd_sync_update(tusernum, &xuser);
		    }

                    pay_as_uid(tusernum, del_fee,
                            "%s 看板 文章「%s」被%s，扣除稿酬%s%s",
                            currboard, log_title,
                            as_badpost ? "退回" : "移除",
                            log_reason[0] ? "。原因: " : "", log_reason);
                    sendalert_uid(tusernum, ALERT_PWD_PERM);
		}
	    }
	    else
	    {
		// owner case
		pwcuDecNumPost();
		sendalert(cuser.userid, ALERT_PWD_PERM);
		prints("您的文章減為 %d 篇，支付清潔費 %d " MONEYNAME "\n",
                        cuser.numposts, del_fee);
	    }
            if (currbid > 0) {
                syncnow();
                bp->SRexpire = time4_next(bp->SRexpire, now);
            }
            if (*mailpath)
                unlink(mailpath);
            restore_abort_signals(&old_set);
            pressanykey();
	    return DIRCHANGED;
	} else { // delete_fileheader
            if (!not_owned && del_fee > 0)
                pay(-del_fee, "%s 看板 文章自刪失敗，退還清潔費: %s",
                    currboard, fhdr->title);
            if (*mailpath)
                unlink(mailpath);
            restore_abort_signals(&old_set);
            vmsg(bof_fail_msg(as_badpost ? "無法刪除檔案記錄，也未退文。請稍候再試。" :
                              "無法刪除檔案記錄。請稍候再試。"));
            return DIRCHANGED;
        }
    } // genbuf[0] == 'y'
    return FULLUPDATE;
}

int
bbs_remove_post(int ent, fileheader_t *fhdr, char *direct)
{
    return del_post(ent, fhdr, direct);
}

static int  // Ptt: 修石頭文
show_filename(int ent GCC_UNUSED, const fileheader_t * fhdr,
              const char *direct GCC_UNUSED)
{
    vmsgf("檔案名稱: %s ", fhdr->filename);
    return PART_REDRAW;
}

static int
lock_post(int ent, fileheader_t * fhdr, const char *direct)
{
    char genbuf[PATHLEN] = "";
    int i;
    bof_modlog_t log;
    boardheader_t *bp = NULL;

    if (currstat == RMAIL)
	return DONOTHING;

    // SYSOP/POLICE can lock, BM can unlock
    if (!CBRD_IS_BM() && !HasUserPerm(PERM_SYSOP | PERM_POLICE))
	return DONOTHING;

    bp = getbcache(currbid);
    assert(bp);
    /* The record as it is, for bof_lock_post (fhdr gets the new one). */
    fileheader_t orig = *fhdr;

    // In case idiots do this in ALLPOST...
    if (IS_ENABLED(CONFIG_LIVE_ALLPOST) &&
        strcmp(bp->brdname, BN_ALLPOST) == 0) {
        vmsgf("請至原看板鎖定。%s 會自動更新。", BN_ALLPOST);
        return FULLUPDATE;
    }

    if (fhdr->filename[0]=='M') {
	if (!HasUserPerm(PERM_SYSOP | PERM_POLICE)) {
            vmsg("站長或特殊管理人員才可進行鎖定。板主只能解除鎖定。");
	    return FULLUPDATE;
        }

	int y = show_post_line(modlog_form(currboard, "鎖定文章"), NULL, ent,
			       fhdr) + 1;
	y = modlog_police_ask_reason(currboard, y, genbuf, MODLOG_REASON_LEN);
	if (y < 0)
	    return FULLUPDATE;
	bof_modlog_add_post(bof_modlog_init(&log, "鎖定文章"), fhdr);
	log.reason_audit_only = 1;
	y = modlog_police_preview(y, currboard, genbuf, &log) + 1;
	char ans[3];
	getdata(y, 0, "要將文章鎖定嗎(y/N)?", ans, sizeof(ans), LCECHO);
	if (ans[0] != 'y')
	    return FULLUPDATE;

        char fn1[PATHLEN];
        post_file_of(currboard, fhdr, fn1, sizeof(fn1));

	for (i = 0; i < MAX_BMs; i++) {
            int uid = bp->moderators[i].unum;
            if (uid > 0 && uid <= MAX_USERS) {
                const char *mid = getuserid(uid);
                if (mid)
                    mail_send_file(mid, genbuf, fn1, "[鎖文通知]");
            }
        }

        post_policelog2(currboard, fhdr->title, "鎖文", genbuf, 1, fn1);

    } else if (fhdr->filename[0]=='L') {
	int y = show_post_line(modlog_form(currboard, "解除鎖定文章"), NULL,
			       ent, fhdr) + 1;
	bof_modlog_add_post(bof_modlog_init(&log, "解除鎖定文章"), fhdr);
	log.reason_audit_only = 1;
	y = modlog_police_preview(y, currboard, NULL, &log) + 1;
	char ans[3];
	getdata(y, 0, "要將文章鎖定解除嗎(y/N)?", ans, sizeof(ans), LCECHO);
	if (ans[0] != 'y')
	    return FULLUPDATE;
        post_policelog(currboard, fhdr->title, "鎖文", genbuf, 0);
    } else {
        vmsg("無法進行鎖定或解除。");
        return FULLUPDATE;
    }
    // bof renames the record (M <-> L) and the file (M <-> X), and puts
    // it in the modlog (as police, also recorded in BN_POLICELOG).
    bof_actor_t me = mbbsd_actor(currboard, true);
    bof_lock_post_t req = {
        .post = bof_ref(direct, ent, &orig),
        .locked = orig.filename[0] == 'M',
        .reason = genbuf,  // "" to unlock
        .bbs_modlog = &log,
    };
    bof_post_response_t res = { .bbs_header = fhdr };
    if (bof_lock_post(&me, &req, &res) != BOF_OK) {
        *fhdr = orig;
        vmsg(bof_fail_msg("無法進行鎖定或解除，請重新進入看板後再試一次。"));
        return FULLUPDATE;
    }
    syncnow();
    bp->SRexpire = time4_next(bp->SRexpire, now);
    return FULLUPDATE;
}

static int
change_post_mode(int ent, fileheader_t *fhdr, const char *direct,
                 int mode_mask)
{
    int ret = 0;

    if (!CBRD_IS_BM())
        return DONOTHING;

    do {
        bof_actor_t me = bof_me();
        bof_bbs_set_post_modes_t req = { .post = bof_ref(direct, ent, fhdr) };
        fileheader_t updated;
        bof_post_response_t res = { .bbs_header = &updated };
        int set = !(fhdr->filemode & mode_mask);

        if (set)
            req.enable = mode_mask;
        else
            req.disable = mode_mask;
        if (bof_bbs_set_post_modes(&me, &req, &res) != BOF_OK) {
            ret = -1;
            break;
        }
        post_record_changed(direct, ent, &updated);
        if (set)
            fhdr->filemode |= mode_mask;
        else
            fhdr->filemode &= ~mode_mask;
    } while (0);

    if (ret < 0) {
        vmsg("設定失敗，請重進看板後再試一次。");
        return FULLUPDATE;
    }

    // post_record_changed() expired the search cache.
    check_locked(fhdr);
    return PART_REDRAW;
}

static int
solve_post(int ent, fileheader_t * fhdr, const char *direct)
{
    return change_post_mode(ent, fhdr, direct, FILE_SOLVED);
}

static int
mark_post(int ent, fileheader_t * fhdr, const char *direct)
{
    return change_post_mode(ent, fhdr, direct, FILE_MARKED);
}

static int
comment_cancel(int ent, fileheader_t * fhdr, const char *direct)
{
    char yn[5];

    if (!CBRD_IS_BM())
	return DONOTHING;

    char log_reason[MODLOG_REASON_LEN] = "";
    bof_modlog_t log;
    bof_modlog_init(&log, "推薦值 (%d) 歸零", FHDR_SCORE(fhdr));
    bof_modlog_add_post(&log, fhdr);
    int y = show_post_line(modlog_form(currboard, "推薦值歸零"), NULL, ent,
                           fhdr) + 1;
    if ((y = modlog_ask_reason(currboard, y, log_reason,
                               sizeof(log_reason))) < 0)
        return FULLUPDATE;
    y = modlog_preview(y, currboard, log_reason, &log) + 1;
    getdata(y, 0, "確定要推薦歸零[y/N]? ", yn, 3, LCECHO);
    if (yn[0] != 'y')
	return FULLUPDATE;
    // bof notes it in the post and the modlog.
    bof_actor_t me = bof_me();
    bof_bbs_reset_post_score_t req = {
        .post = bof_ref(direct, ent, fhdr), .reason = log_reason,
        .bbs_modlog = &log,
    };
    bof_post_response_t res = { .bbs_header = fhdr };
    if (bof_bbs_reset_post_score(&me, &req, &res) != BOF_OK)
        return FULLUPDATE;
    if (currbid > 0) {
	boardheader_t *bp = getbcache(currbid);
	if (bp) {
	    syncnow();
	    bp->SRexpire = time4_next(bp->SRexpire, now);
	}
    }
    return FULLUPDATE;
}


static int
mark_suspicious(int ent, fileheader_t * fhdr, const char *direct)
{
    // A board affair: in the modlog of the board (it used to be posted to
    // Security, where only admins see it).
    bof_modlog_t log;
    bof_modlog_add_post(bof_modlog_init(&log,
            (fhdr->filemode & FILE_SUSPICIOUS) ? "解除待查證" : "標記待查證"),
            fhdr);
    modlog(currboard, NULL, &log);

   return change_post_mode(ent, fhdr, direct, FILE_SUSPICIOUS);
}

#define ANONID_KEY_LEN 16

// Reads the site key of the anonymous IDs, creating it on first use.
static bool
load_anonid_key(uint8_t key[ANONID_KEY_LEN])
{
    static bool logged;
    int fd = open(FN_ANONID_KEY, O_RDONLY), err, cerr = 0;
    ssize_t n = -1;

    if (fd < 0 && errno == ENOENT) {
	char tmp[] = FN_ANONID_KEY ".XXXXXX";

	// Synced aside and linked in, so readers (even after a crash) see all
	// of it or none. mkstemp() creates it with mode 0600.
	if ((fd = mkstemp(tmp)) < 0) {
	    cerr = errno;
	} else {
	    must_getrandom(key, ANONID_KEY_LEN);
	    errno = EIO;  // for a short write
	    if (write(fd, key, ANONID_KEY_LEN) != ANONID_KEY_LEN ||
		fsync(fd) != 0 ||
		// EEXIST: another session won
		(link(tmp, FN_ANONID_KEY) != 0 && errno != EEXIST))
		cerr = errno;
	    close(fd);
	    unlink(tmp);
	}
	fd = open(FN_ANONID_KEY, O_RDONLY);
    }
    if (fd >= 0) {
	n = read(fd, key, ANONID_KEY_LEN);
	err = errno;
	close(fd);
    } else {
	err = cerr ? cerr : errno;
    }
    if (n == ANONID_KEY_LEN)
	return true;
    // Not replaced here: a new key would change every ID.
    if (!logged) {
	logged = true;
	log_filef("log/anonid.log", "%s: %s\n", FN_ANONID_KEY,
		  n < 0 ? strerror(err) : "too short");
    }
    return false;
}

// The ID of an anonymous author in 'Q': every viewer sees the same ID for
// one author's posts on one board and day. Without the site key it can't
// be linked across boards or days, or traced to the author.
static bool
anon_display_id(const fileheader_t *fhdr, int bid, uint32_t *id)
{
    static uint8_t key[ANONID_KEY_LEN];
    static bool has_key;
    time4_t posted = get_fhdr_stamp_ts(fhdr->filename);
    struct tm tm;
    char msg[64];
    uint8_t mac[20];
    int len;

    if (!has_key && !(has_key = load_anonid_key(key)))
	return false;
    // The day it was posted, not the day it is read.
    localtime4_r(&posted, &tm);
    len = snprintf(msg, sizeof(msg), "%u %d %04d%02d%02d",
		   (unsigned)fhdr->multi.anon_uid, bid,
		   tm.tm_year + 1900, tm.tm_mon + 1, tm.tm_mday);
    hmac_sha1(key, sizeof(key), (const uint8_t *)msg, len, mac);
    *id = (uint32_t)mac[0] << 24 | (uint32_t)mac[1] << 16 |
	  (uint32_t)mac[2] << 8 | mac[3];
    return true;
}

// The crossposts of the post fhdr at ent of direct (bof_list_crossposts(),
// kept by nest.svc): how many there are in all (0 if none or not kept),
// with up to max of them in cps and how many in *count.
static int
list_crossposts(const char *direct, int ent, const fileheader_t *fhdr,
                bof_crosspost_t *cps, int max, int *count)
{
    bof_actor_t me = mbbsd_user_actor();
    bof_list_crossposts_t req = {
        .post = bof_ref(direct, ent, fhdr), .limit = max,
    };
    bof_list_crossposts_response_t res = { .crossposts = cps };

    if (count)
        *count = 0;
    if (bof_list_crossposts(&me, &req, &res) != BOF_OK)
        return 0;
    if (count)
        *count = res.count;
    return res.bbs_total;
}

// Shows the crossposts of the post fhdr (Q, then x): which boards it went
// to, by whom and when; a board the user may not read is not named.
static void
show_crossposts(const char *direct, int ent, const fileheader_t *fhdr)
{
    enum { MAX_SHOWN = 200 };
    bof_crosspost_t *cps = calloc(MAX_SHOWN, sizeof(*cps));
    int count = 0, total, first, i;
    // Below the title and the column names, above the message bar.
    int rows = b_lines - 2 > 0 ? b_lines - 2 : 1;
    char title[STRLEN], msg[STRLEN];

    if (!cps)
        return;
    total = list_crossposts(direct, ent, fhdr, cps, MAX_SHOWN, &count);
    for (first = 0; first < count; first += rows) {
        int last = first + rows < count ? first + rows : count;

        snprintf(title, sizeof(title), "轉錄記錄 (第 %d-%d 筆，共 %d 筆)",
                 first + 1, last, total);
        clear();
        vs_hdr(title);
        move(1, 0);
        prints(ANSI_COLOR(1) "  %-14s %-14s %s" ANSI_RESET "\n",
               "看板", "轉錄者", "時間");
        for (i = first; i < last; i++) {
            time4_t t = cps[i].published;
            move(2 + i - first, 0);
            prints("  %-14s %-14s %s\n",
                   cps[i].community[0] ? cps[i].community : "(某隱形看板)",
                   cps[i].creator, Cdatelite(&t));
        }
        // In the message bar, so a full page does not hide it.
        if (last < count) {
            if (vmsg("按任意鍵看下一頁，q 離開") == 'q')
                break;
        } else if (total > count) {
            snprintf(msg, sizeof(msg), "共 %d 筆，只列出前 %d 筆",
                     total, count);
            vmsg(msg);
        } else {
            pressanykey();
        }
    }
    free(cps);
}

static int
postinfo_cmd_help(cmd_ctx_t *ctx)
{
    screen_backup_t old_screen;
    scr_dump(&old_screen);
    int sel_key = cmd_show_help_layers(ctx->caption, ctx->active_layers);
    scr_restore(&old_screen);
    return sel_key > 0 && sel_key != ctx->key ? sel_key : 'h';
}

static int
view_postinfo(int ent, const fileheader_t * fhdr,
              const char *direct, int crs_ln)
{
    aidu_t aidu = 0;
    int l = crs_ln + 3;  /* line of cursor */
    int area_l = l + 1;
#ifdef QUERY_ARTICLE_URL
    int area_lines = 5;
#else
    int area_lines = 4;
#endif
    int crossposts = 0;

    if(!fhdr || fhdr->filename[0] == '.' || !fhdr->filename[0])
      return DONOTHING;

    // The crossposts kept apart (nest.svc).
    if (BOF_FILES_ARE_CACHE) {
        bof_crosspost_t one;
        crossposts = list_crossposts(direct, ent, fhdr, &one, 1, NULL);
    }

    if((area_l + area_lines > b_lines) ||  /* 下面放不下 */
       (l >= (b_lines  * 2 / 3)))  /* 略超過畫面 2/3 */
      area_l -= (area_lines + 1);

    grayout(0, MIN(l - 1, area_l)-1, GRAYOUT_DARK);
    grayout(MAX(l + 1 + 1, area_l + area_lines), b_lines-1, GRAYOUT_DARK);
    grayout(l, l, GRAYOUT_BOLD);

    /* 清除文章的前一行或後一行 */
    if(area_l > l)
      move(l - 1, 0);
    else
      move(l + 1, 0);
    clrtoeol();

    move(area_l-(area_l < l), 0);
    clrtoln(area_l -(area_l < l) + area_lines+1);
    outc(' '); outs(ANSI_CLRTOEND);
    move(area_l -(area_l < l) + area_lines, 0);
    outc(' '); outs(ANSI_CLRTOEND);
    move(area_l, 0);

    // TODO XXX support wide terminal someday.

    prints("┌─────────────────────────────────────┐\n");

    aidu = fn2aidu((char *)fhdr->filename);
    if(aidu > 0)
    {
      char aidc[10];
      int x;

      aidu2aidc(aidc, aidu);
      prints("│ " AID_DISPLAYNAME ": "
	  ANSI_COLOR(1) "#%s" ANSI_RESET " (%s) [%s] ",
	  aidc, currboard && currboard[0] ? currboard : "未知",
	  AID_HOSTNAME);
      x = 75 - vgetx();
      if (x > 1)
	  prints("%.*s ", x, fhdr->title);
      outs("\n");
    }
    else
    {
      prints("│\n");
    }

#ifdef QUERY_ARTICLE_URL
    if (currbid) {
	boardheader_t *bp = getbcache(currbid);
	char url[STRLEN];

	if (!bp) {
	    prints("│\n");
	} else if (!IsBoardForWeb(bp)) {
	    prints("│ 本看板目前不提供" URL_DISPLAYNAME " \n");
	} else if (!GetWebUrl(bp, fhdr, url, sizeof(url))) {
	    prints("│ 本文章不提供" URL_DISPLAYNAME " \n");
        } else {
	    prints("│ " URL_DISPLAYNAME ": " ANSI_COLOR(1) "%s" ANSI_RESET
		    "\n", url);
	}
    }
#endif

    if(fhdr->filemode & FILE_ANONYMOUS) {
	uint32_t id;

	/* When the file is anonymous posted, fhdr->multi.anon_uid is author.
	 * see do_post_article() */
	if (anon_display_id(fhdr, currbid, &id))
	    prints("│ 匿名管理編號: %u (同一人同一天在本板發文，號碼會一樣)", id);
	else
	    prints("│ 匿名管理編號: 無法取得");
    } else if (fhdr->filemode & FILE_PETITION) {
        const boardheader_t *brd = getbcache(currbid);
        uint32_t bp = brd ? brd->petition_limit_badpost : 0,
                 lgn = brd ? brd->petition_limit_logins : 0;
        prints("│ 投票限制(需先滿足發文限制): ");
        if (bp)
            prints("退文 %d 篇以下 ", 255 - bp);
        if (lgn)
            prints(STR_LOGINDAYS " %d " STR_LOGINDAYS_QTY "以上 ", lgn * 10);
        if (!bp && !lgn)
            prints("無 ");
    } else {
	int m = query_file_money(fhdr);

	if (IS_ENABLED(CONFIG_RATING)) {
	    int up = fhdr->upvote, down = fhdr->downvote;
	    if (up < 0 && down == 0) {
	        down = -up;
	        up = 0;
	    }
	    if (m < 0)
	        prints("│ 價值:無");
	    else
	        prints("│ 價值:%d " MONEYNAME, m);
	    prints("  " COMMENT_STR ":%u  推:%d  噓:%d", (unsigned)fhdr->comments,
	           up, down);
	    if (BOF_FILES_ARE_CACHE)
	        prints("  轉錄:%d", crossposts);
	} else if (m < 0) {
	    prints("│ 特殊文章，無價格記錄");
	} else {
	    prints("│ 這一篇文章值 %d " MONEYNAME, m);
	}
    }
    prints("\n");
    if (IS_ENABLED(CONFIG_RATING))
        prints("└─────────────────────────────────────┘\n");
    else
        prints("└──────────────────────── [再按 Q 切換價格列表]  ─┘\n");

    /* 印對話框的右邊界 */
    {
      int i;

      for(i = 1; i < area_lines - 1; i ++)
      {
        move(area_l + i , 76);
        prints("│");
      }
    }
    {
        int r;
        if (IS_ENABLED(CONFIG_RATING)) {
            cmd_t cmds[8];
            int n = 0;
            int show_money = (currlistmode == LISTMODE_MONEY);
            int by_comments = post_list_shows_comments();
            cmds[n++] = (cmd_t){ 'Q', show_money ? "日期列表" : "價格列表",
                                 "切換文章列表顯示價格或日期",
                                 NULL, 0, CMD_PRIO_HIGH };
            cmds[n++] = (cmd_t){ 'C', by_comments ? "推噓列表" : COMMENT_STR "數列表",
                                 "切換文章列表顯示" COMMENT_STR "數或推噓分數",
                                 NULL, 0, CMD_PRIO_HIGH };
            if (BOF_FILES_ARE_CACHE)
                cmds[n++] = (cmd_t){ 'V', "推噓明細", "查看本文章的評分明細",
                                     NULL, 0, CMD_PRIO_HIGH };
            if (crossposts > 0)
                cmds[n++] = (cmd_t){ 'X', "轉錄記錄", "查看本文章的轉錄記錄",
                                     NULL, 0, CMD_PRIO_HIGH };
            cmds[n++] = (cmd_t){ 'h', "說明", "顯示操作說明",
                                 postinfo_cmd_help, 0, CMD_PRIO_USAGE };
            cmds[n++] = (cmd_t){ '?', NULL, NULL,
                                 postinfo_cmd_help, 0, CMD_PRIO_NONE };
            cmds[n++] = (cmd_t){ KEY_LEFT, "離開", "關閉文章資訊",
                                 NULL, 0, CMD_PRIO_QUIT };
            cmds[n] = (cmd_t){ 0 };
            do {
                r = cmd_footer_select_cmd("文章資訊", cmds, NULL);
            } while (r == 'h');
        } else {
            r = pressanykey();
        }
        if (r == 'X' && crossposts > 0) {
            show_crossposts(direct, ent, fhdr);
            return FULLUPDATE;
        }
        if (IS_ENABLED(CONFIG_RATING) && BOF_FILES_ARE_CACHE && r == 'V') {
            return view_post_votes(ent, fhdr, direct);
        }
        /* TODO: 多加一個 LISTMODE_AID？ */
	/* QQ: toggle money/date list; QC: toggle score/comments list */
	if (r == 'Q') {
	    currlistmode = (currlistmode == LISTMODE_MONEY) ?
		LISTMODE_DATE : LISTMODE_MONEY;
	    vmsg((currlistmode == LISTMODE_MONEY) ?
		    "開啟文章價格列表模式" : "停止列出文章價格");
	} else if (IS_ENABLED(CONFIG_RATING) && r == 'C') {
	    if (post_list_shows_comments()) {
	        currscorelistmode = SCORE_LISTMODE_SCORE;
	        vmsg("文章列表改為顯示推噓分數 (推 - 噓)");
	    } else {
	        currscorelistmode = SCORE_LISTMODE_COMMENTS;
	        vmsg("文章列表改為顯示" COMMENT_STR "數");
	    }
	}
     }

    return FULLUPDATE;
}

static int
view_posthistory(int ent, const fileheader_t * fhdr, const char *direct)
{
    const char *err_no_history = "此篇文章暫無編輯歷史記錄。"
                                 "要進資源回收筒請再按一次 ~";
    int maxrev = 0;

    // TODO allow author?
    if (!(CBRD_IS_BM() || CBRD_IS_GROUP_OP()))
        return DONOTHING;

    if (!fhdr || !fhdr->filename[0]) {
        if (vmsg(err_no_history) == '~')
            psb_recycle_bin(currboard, direct, currboard);
        return FULLUPDATE;
    }

    // Tombstones (FN_SAFEDEL) keep no history; the post is in the recycle
    // bin.
    if (fhdr->filename[0] == '.') {
        if (vmsg(err_no_history) == '~')
            psb_recycle_bin(currboard, direct, currboard);
        return FULLUPDATE;
    }

    // The versions bof keeps (the time capsule of the files).
    bof_post_ref_t ref = bof_ref(direct, ent, fhdr);
    if (bof_bbs_get_post_revisions(&ref, &maxrev) != BOF_OK)
        maxrev = 0;
    if (maxrev < 1) {
        if (vmsg(err_no_history) == '~')
            psb_recycle_bin(currboard, direct, currboard);
        return FULLUPDATE;
    }

    if (psb_view_edit_history(currboard, direct, fhdr, maxrev, 1))
        psb_recycle_bin(currboard, direct, currboard);
    return FULLUPDATE;
}

/* ----------------------------------------------------- */
/* 看板進板畫面、文摘、精華區                              */
/* ----------------------------------------------------- */
int
b_note_edit_bname(int bid)
{
    char            ans[3];
    int             aborted;
    boardheader_t  *fh = getbcache(bid);
    assert(0<=bid-1 && bid-1<MAX_BOARD);
    aborted = veditfile(TEMP_BFILE(fh->brdname, fn_notes));
    if (aborted == -1) {
	clear();
	outs(MSG_CANCEL);
	pressanykey();
    } else {
       // alert user our new b_note policy.
       clear();
       vs_hdr("進板畫面顯示設定");
       outs("\n"
       "\t請決定是否要在使用者首次進入看板時顯示剛儲存的進板畫面。\n\n"
       "\t請注意若使用者連續重複進出同一個看板時，進板畫面只會顯示一次。\n"
       "\t此為系統設定，並非設定錯誤。\n\n"
       "\t(使用者隨時可按 b 或經由進出不同看板來重新顯示進板畫面)\n");

       // 設定日期的效果其實很早就不會動了,所以拔掉
       getdata(10, 0, TEMPFORMAT(STRLEN, "要在首次進入看板時顯示進板畫面嗎？ (y/n) [%c]: ",
	       fh->bupdate ? 'Y' : 'N'), ans, 3, LCECHO);

       switch(ans[0])
       {
           case 'y':
               // assign a large, max date.
               fh->bupdate = INT_MAX -1;
               break;
           case 'n':
               fh->bupdate = 0;
               break;
           default:
	       // do nothing
               break;
       }
       // expire BM's lastbid to help him verify settings.
       bnote_lastbid = -1;

       assert(0<=bid-1 && bid-1<MAX_BOARD);
       save_board_header(bid, fh);
    }
    return 0;
}

static int
b_notes(void)
{
    int mr = more(TEMP_BFILE(currboard, fn_notes), NA);

    if (mr == -1)
    {
	clear();
	move(4, 20);
	outs("本看板尚無進板畫面。");
    }
    if(mr != READ_NEXT)
	    pressanykey();
    return FULLUPDATE;
}

// Whether board_prune_tags() removes a post.
static int
tag_prune_removes(const fileheader_t *fh)
{
    if (fh->filemode & (FILE_MARKED | FILE_BOTTOM))
        return 0;
    return FindTaggedItem(fh) != NULL;
}

// Moderators mail removed posts back to their authors, up to this many.
#define TAG_PRUNE_MAIL_MAX (20)

// The tagged posts to remove from a board, for mailing them back and the
// audit record.
typedef struct {
    struct {
        fileheader_t fh;
        int recno;
    } *items;
    int n, max, recno;
} tag_prune_list_t;

// What removing the tagged posts puts in the modlog, also previewed before
// confirming. Returns log.
static bof_modlog_t *
tag_prune_modlog(bof_modlog_t *log, int n)
{
    bof_modlog_init(log, "移除標記文章 (%d 篇)", n);
    return log;
}

static int
_iter_collect_tagged(void *ptr, void *opt) {
    const fileheader_t *fh = (const fileheader_t *)ptr;
    tag_prune_list_t *l = (tag_prune_list_t *)opt;

    l->recno++;
    if (!tag_prune_removes(fh) || l->n >= l->max)
        return 0;
    l->items[l->n].fh = *fh;
    l->items[l->n].recno = l->recno;
    l->n++;
    return 0;
}

static int
tag_selected(const fileheader_t *fh, int index GCC_UNUSED, void *ctx GCC_UNUSED)
{
    return FindTaggedItem(fh) != NULL;
}

// The tagged posts of the board removed by its moderators.
static int
board_prune_tags(void)
{
    boardheader_t *bp;
    char direct[PATHLEN];

    if (currbid <= 0 || IsEmptyTagList() || !CBRD_IS_BM())
        return DONOTHING;
    bp = getbcache(currbid);
    if (is_readonly_board(bp->brdname))
        return DONOTHING;
    setbdir(direct, bp->brdname);

    // Which posts, to mail them back and for the audit record.
    tag_prune_list_t list = { NULL, 0, TagCount(), 0 };
    list.items = calloc(list.max, sizeof(*list.items));
    if (!list.items) {
        vmsg("系統忙碌中，請稍後再試。");
        return FULLUPDATE;
    }
    apply_fileheader(direct, _iter_collect_tagged, &list);
    int ntagged = list.n;
    int mail_back = list.n <= TAG_PRUNE_MAIL_MAX;

    // Moderators must say why, for the modlog, in a full screen form.
    char log_reason[MODLOG_REASON_LEN] = "";
    int y = modlog_form(bp->brdname, "移除標記文章");
    mvprints(y, 0, "共標記 %d 篇文章。", ntagged);
    if (mail_back)
        mvouts(y + 1, 0, ANSI_COLOR(1;32) "移除後，原文會寄回各作者的信箱"
               "(您自己的或作者帳號已不存在的除外)。" ANSI_RESET);
    else
        mvprints(y + 1, 0, ANSI_COLOR(1;33) "超過 %d 篇，不會寄回原文。"
                 ANSI_RESET, TAG_PRUNE_MAIL_MAX);
    if ((y = modlog_ask_reason(bp->brdname, y + 3, log_reason,
                               sizeof(log_reason))) < 0) {
        free(list.items);
        return FULLUPDATE;
    }
    bof_modlog_t log;
    y = modlog_preview(y, bp->brdname, log_reason,
                       tag_prune_modlog(&log, ntagged)) + 1;
    char ans[3];
    getdata(y, 0, "移除所有標記的文章[N]?", ans, sizeof(ans), LCECHO);
    if (ans[0] != 'y') {
        free(list.items);
        return FULLUPDATE;
    }

    // Mail them back before the files are deleted.
    int mailed = 0;
    for (int i = 0; mail_back && i < list.n; i++) {
        int uid = get_post_author_uid(&list.items[i].fh);
        if (uid <= 0 || uid == usernum)
            continue;
        if (mail_removed_post(getuserid(uid), bp->brdname,
                              list.items[i].fh.title, log_reason,
                              TEMP_BFILE(bp->brdname,
                                         list.items[i].fh.filename)) == 0)
            mailed++;
    }

    outmsg("處理中,請稍後...");
    refresh();

    // Archived and removed by bof, leaving tombstones on boards with many
    // readers, and put in the modlog; which ones in the audit record only.
    int nremoved = ntagged;
    char *posts = list.n > 0 ? malloc((size_t)list.n * ANSILINELEN) : NULL;
    tag_prune_modlog(&log, ntagged);
    if (posts) {
        char *p = posts;
        *p = '\0';
        for (int i = 0; i < list.n; i++) {
            char post[ANSILINELEN - 16];
            bof_modlog_format_post(post, sizeof(post), &list.items[i].fh);
            p += snprintf(p, ANSILINELEN, "  文章: %s\n", post);
        }
        log.audit_fields = posts;
    }
    bof_actor_t me = mbbsd_actor(bp->brdname, false);
    bof_remove_posts_t req = {
        .community = bp->brdname, .bbs_dir = direct,
        .bbs_selected = tag_selected,
        .bbs_keep_modes = FILE_MARKED | FILE_BOTTOM,
        .bbs_keep_record = IS_ENABLED(CONFIG_SAFE_ARTICLE_DELETE) &&
                           bp->nuser >= SAFE_ARTICLE_DELETE_NUSER,
        .reason = log_reason, .bbs_modlog = &log,
    };
    if (bof_remove_posts(&me, &req, &nremoved) != BOF_OK)
        nremoved = -1;
    free(posts);

    ClearTagList();
    free(list.items);
    if (nremoved < 0)
        vmsg(bof_fail_msg("移除失敗，請重新進入看板後再試一次。"));
    else if (mailed)
        vmsgf("已移除 %d 篇文章，並寄回 %d 封原文。", nremoved, mailed);
    setbtotal(currbid);
    syncnow();
    bp->SRexpire = time4_next(bp->SRexpire, now);
    search_svc_invalidate(currdirect, currbid);
    return NEWDIRECT;
}

// The list of a board: its posts through bof (read.c reads it as any list).
static int
board_read_count(const char *direct GCC_UNUSED, bool fresh)
{
    if (fresh)
        setbtotal(currbid);
    return getbtotal(currbid);
}

static int
board_read_load(const char *direct, int start, int n, int total,
                const int32_t *featured, int nfeatured, fileheader_t *buf)
{
    bof_get_posts_t req = {
        .community = currboard, .bbs_dir = direct, .bbs_start = start,
        .limit = n, .bbs_total = total,
        .bbs_featured = featured, .bbs_nfeatured = nfeatured,
    };
    bof_get_posts_response_t res = { .posts = buf };
    return bof_get_posts(&req, &res) == BOF_OK ? res.count : 0;
}

static int
board_read_get(const char *direct, int recno, fileheader_t *fh, int *pfd)
{
    bof_get_post_t req = {
        .community = currboard, .bbs_dir = direct, .bbs_index = recno,
        .bbs_fd = pfd,
    };
    // Not zeroed: called for each record of a list scanned one by one, and
    // bof sets all of it.
    bof_get_post_response_t res;
    res.bbs_header = fh;
    return bof_get_post(&req, &res) == BOF_OK;
}

static int
board_read_bottoms(int32_t *recs)
{
    return resolve_board_bottoms(currbid, recs, save_board_header);
}

const read_source_t board_read_source = {
    .caption = "文章列表",
    .select_caption = "系列文章",
    .caps = READ_CAP_SCORE | READ_CAP_AID,
    .count = board_read_count,
    .load = board_read_load,
    .get = board_read_get,
    .bottoms = board_read_bottoms,
    .prune_tags = board_prune_tags,
};

// Tab: the board digest, a directory of the gem area of the board.
static int
enter_digest(void)
{
    int r = gem_digest_exists(currboard);
    if (r <= 0) {
	vmsg(r < 0 ? "無法讀取看板文摘，請稍後再試。" :
	     CBRD_IS_BM() ? "本看板還沒有文摘，可用 g 收入文章。" :
	     "本看板還沒有文摘。");
	return FULLUPDATE;
    }
    AUTO_APATH(apath, currboard);
    AUTO_STR(path, "%s/" GEM_DIGEST_DIR, apath);
    return board_gem(GEM_DIGEST_TITLE, path, -1);
}

// Reads the entry name of the board digest (e.g. found by its AID), in the
// digest; -1 if it is not there.
int
enter_digest_at(const char *name)
{
    int at = gem_digest_find(currboard, name);
    if (at < 0)
	return -1;
    AUTO_APATH(apath, currboard);
    AUTO_STR(path, "%s/" GEM_DIGEST_DIR, apath);
    vk_ungetc(KEY_ENTER);
    board_gem(GEM_DIGEST_TITLE, path, at);
    return 0;
}


// Features (pins) the post old_fhdr at position ent of direct, or not,
// through bof. The list of pinned posts of the board is pin_post()'s.
static int
pin_post_feature(const char *direct, int ent, const fileheader_t *old_fhdr,
                 int featured)
{
    bof_actor_t me = bof_me();
    bof_feature_post_t req = {
        .post = bof_ref(direct, ent, old_fhdr), .featured = featured,
    };
    fileheader_t updated;
    bof_post_response_t res = { .bbs_header = &updated };

    if (bof_feature_post(&me, &req, &res) != BOF_OK)
        return -1;
    post_record_changed(direct, ent, &updated);
    return 0;
}

static int
pin_post(int ent, fileheader_t *old_fhdr, const char *direct)
{
    if (!CBRD_IS_BM() || old_fhdr->filename[0] == 'L')
        return DONOTHING;

    assert(0 <= currbid - 1 && currbid - 1 < MAX_BOARD);
    boardheader_t *bp = getbcache(currbid);
    resolve_board_bottoms(currbid, NULL, save_board_header);

    aidu_t target_raw = aidu_raw(fn2aidu(old_fhdr->filename));
    if (target_raw == 0)
        return DONOTHING;
    int slot_idx = -1;
    int num = 0;

    for (int i = 0; i < MAX_BOTTOM_POSTS; i++) {
        if (aidu_raw(bp->bottom[i]) == 0)
            continue;
        num++;
        if (aidu_raw(bp->bottom[i]) == target_raw) {
            slot_idx = i;
        }
    }

    if (slot_idx < 0) {
        move(b_lines - 1, 0);
        clrtoeol();
        outs(ANSI_COLOR(1;33) "提醒您置底與原文目前互為連結，刪掉原文也會導致置底消失。" ANSI_RESET);
    }
    if (vans(slot_idx >= 0 ? "取消置底公告?(y/N)" : "加入置底公告?(y/N)") != 'y')
        return FULLUPDATE;

    slot_idx = -1;
    num = 0;
    for (int i = 0; i < MAX_BOTTOM_POSTS; i++) {
        if (aidu_raw(bp->bottom[i]) == 0)
            continue;
        num++;
        if (aidu_raw(bp->bottom[i]) == target_raw)
            slot_idx = i;
    }

    if (slot_idx < 0) {
        if (num >= MAX_BOTTOM_POSTS) {
            vmsg("不得超過 5 篇重要公告 請精簡!");
            return FULLUPDATE;
        }
        if (pin_post_feature(direct, ent, old_fhdr, 1) < 0) {
            vmsg(bof_fail_msg("置底設定失敗，請重新進入看板後再試一次。"));
            return FULLUPDATE;
        }
        old_fhdr->filemode |= (FILE_BOTTOM | FILE_MARKED);
        bp->bottom[num] = aidu_with_idx(target_raw, ent);
    } else {
        if (pin_post_feature(direct, ent, old_fhdr, 0) < 0) {
            vmsg(bof_fail_msg("置底設定失敗，請重新進入看板後再試一次。"));
            return FULLUPDATE;
        }
        old_fhdr->filemode &= ~FILE_BOTTOM;
        for (int i = slot_idx; i + 1 < MAX_BOTTOM_POSTS; i++)
            bp->bottom[i] = bp->bottom[i + 1];
        bp->bottom[MAX_BOTTOM_POSTS - 1] = 0;
    }

    save_board_header(currbid, bp);
    setbottomtotal(currbid);
    syncnow();
    bp->SRexpire = time4_next(bp->SRexpire, now);
    return DIRCHANGED;
}

// Collects a copy of the post into the board digest (gem_digest_add()).
static int
good_post(int ent GCC_UNUSED, fileheader_t * fhdr,
          const char *direct GCC_UNUSED)
{
    if (!CBRD_IS_BM())
	return DONOTHING;
    if (vans("收入看板文摘?(Y/n)") == 'n')
	return READ_REDRAW;

    char fpath[PATHLEN];
    post_file_of(currboard, fhdr, fpath, sizeof(fpath));
    switch (gem_digest_add(currboard, fhdr, fpath, cuser.userid)) {
    case 0:
	vmsg("已收入看板文摘 (Tab)。");
	break;
    case 1:
	vmsg("這篇文章已在看板文摘裡。");
	break;
    default:
	vmsg("收入看板文摘失敗，請稍後再試。");
	break;
    }
    return FULLUPDATE;
}

static int
b_mark_read_unread(int ent GCC_UNUSED, const fileheader_t * fhdr,
                   const char *direct GCC_UNUSED) {
    char ans[3];
    time4_t curr;
    move(b_lines-4, 0); clrtobot();
    outs("\n設定已讀未讀記錄 (注意: 文章設為已讀後不會再出現修改記號 '~')\n");
    getdata(b_lines-1, 0,
            "設定所有文章 (U)未讀 (V)已讀 (W)前已讀後未讀 (Q)取消？[Q] ",
            ans, sizeof(ans), LCECHO);

    switch(*ans) {
        case 'u':
            brc_toggle_all_read(currbid, 0);
            break;
        case 'v':
            brc_toggle_all_read(currbid, 1);
            break;
        case 'w':
            // XXX dirty hack: file name timestamp in [2]
            curr = get_fhdr_stamp_ts(fhdr->filename);
            if (time4_gt(curr, 1) && time4_le(curr, now)) {
                brc_toggle_read(currbid, curr);
            } else {
                vmsg("請改用其它文章設定當參考點");
            }
            break;
        default:
            break;
    }
    return FULLUPDATE;
}

#if !IS_ENABLED(CONFIG_COMMENT_EDIT)
static int
mask_post_content(int ent, fileheader_t * fhdr,
                  const char *direct) {
    char pattern[STRLEN];
    char reason[MODLOG_REASON_LEN];
    char buf[ANSILINELEN];
    char ans[3];
    FILE *fp;
    int i, found = 0;
    boardheader_t *bp;

    if (currstat == RMAIL)
	return DONOTHING;

    bp = getbcache(currbid);
    assert(bp);

    if (!(bp->brdattr & BRD_BM_MASK_CONTENT)) {
        vmsg("要開啟此項功能請洽群組長。");
        return FULLUPDATE;
    }

    int y = show_post_line(modlog_form(currboard, "刪除特定文字"), NULL, ent,
                           fhdr) + 1;
    mvouts(y + 1, 0, "請輸入要刪除的文字 (出現時會整行被[違規內容]取代, 最少兩個字元)\n");
    if (!getdata(y, 0, "刪除文字: ", pattern, TTLEN, DOECHO) || strlen(pattern) < 2)
        return FULLUPDATE;

    // try to render and build, from the file bof gives.
    char fpath[PATHLEN];
    bof_post_ref_t src = bof_ref(direct, ent, fhdr);
    fp = bof_bbs_get_post_file(&src, fpath, sizeof(fpath)) == BOF_OK ?
         fopen(fpath, "rt") : NULL;
    if (!fp) {
        vmsg("文章已被刪除或鎖定。");
        return FULLUPDATE;
    }
    move(y + 1, 0); clrtobot();
    mvouts(y + 1, 0, ANSI_COLOR(1;31) "將刪除下列文字:" ANSI_RESET "\n");
    i = y + 2;
    while (fgets(buf, sizeof(buf), fp)) {
        strip_control_sequence(buf, buf);
        if (mbs_strstr(buf, pattern)) {
            found++;
            mvouts(i, 0, ANSI_RESET);
            outs(buf);
            outs(ANSI_RESET);
            if (++i >= b_lines) {
                if (tolower(vmsg("按 q 放棄，或是任意鍵繼續: ")) == 'q') {
                    found = 0;
                    break;
                }
                i = y + 2;
                move(i, 0);
                clrtobot();
            }
        }
    }
    fclose(fp);

    if (!found) {
        vmsg("未修改檔案。");
        return FULLUPDATE;
    }
    if (tolower(vmsg("按 q 放棄，或是任意鍵繼續: ")) == 'q') {
        vmsg("未修改檔案。");
        return FULLUPDATE;
    }

    // The reason, what will be recorded and the confirmation.
    y = show_post_line(modlog_form(currboard, "刪除特定文字"), NULL, ent,
                       fhdr);
    mvprints(y, 0, "刪除文字: %s (共 %d 行)", pattern, found);
    // The reason is also put in the post.
    y = modlog_ask_reason(currboard, y + 1, reason, sizeof(reason));
    if (y < 0)
        return FULLUPDATE;
    bof_modlog_t log;
    bof_modlog_add_post(bof_modlog_init(&log, "刪除文章特定文字"), fhdr);
    // What was removed, for the audit record.
    bof_modlog_add_audit(&log, "樣式", "%s", pattern);
    y = modlog_preview(y, currboard, reason, &log) + 1;

    // The post may change before the answer: bof masks what it has then.
    getdata(y, 0, "確定要刪除這些內容嗎? [y/N]: ", ans, sizeof(ans), LCECHO);
    if (*ans != 'y') {
        vmsg("未修改檔案。");
        return FULLUPDATE;
    }

    bof_actor_t me = bof_me();
    bof_bbs_mask_post_t req = {
        .post = bof_ref(direct, ent, fhdr), .pattern = pattern,
        .reason = reason, .bbs_modlog = &log,
    };
    switch (bof_bbs_mask_post(&me, &req, NULL)) {
    case BOF_OK:
        break;
    case BOF_ERR_NOT_FOUND:
        vmsg("未修改檔案。");
        return FULLUPDATE;
    default:
        vmsg("系統錯誤，無法修改。");
        return FULLUPDATE;
    }

    // 理論上要改 fhdr->modified, 不過在目前一團亂的同步機制下，多作多錯。
    vmsg("違規文字已刪除。");
    return FULLUPDATE;
}
#endif

static int
manage_post(int ent, fileheader_t * fhdr, const char *direct) {
    int ans;
    char prompt[STRLEN];

    snprintf(prompt, sizeof(prompt), "[Y]推數歸零 [E]鎖定/解除%s%s%s:",
             IS_ENABLED(CONFIG_COMMENT_EDIT) ? "" : " [M]刪特定文字",
             IS_ENABLED(CONFIG_SUSPICIOUS_MARK) ? " [S]標記待證" : "",
#ifdef USE_COMMENTD
             " [V]" COMMENT_STR "管理");
#else
             IS_ENABLED(CONFIG_COMMENT_MODERATION) ?
             " [V]" COMMENT_STR "管理" : "");
#endif

    if (currstat == RMAIL)
        return DONOTHING;

    if (!CBRD_IS_BM()) {
        if (HasUserPerm(PERM_POLICE))
            return lock_post(ent, fhdr, direct);
        else
            return DONOTHING;
    }

    ans = vmsg(prompt);
    if (!isascii(ans))
        return FULLUPDATE;

    switch(tolower(ans)) {
        case 'y':
            comment_cancel(ent, fhdr, direct);
            break;

        case 'e':
            lock_post(ent, fhdr, direct);
            break;

#if !IS_ENABLED(CONFIG_COMMENT_EDIT)
        case 'm':
            mask_post_content(ent, fhdr, direct);
            break;
#endif

        case 's':
            if (IS_ENABLED(CONFIG_SUSPICIOUS_MARK))
                mark_suspicious(ent, fhdr, direct);
            break;

        case 'v':
#ifndef USE_COMMENTD
            if (!IS_ENABLED(CONFIG_COMMENT_MODERATION))
                break;
#endif
            if (currbrdattr & (BRD_ANGELANONYMOUS | BRD_ANONYMOUS)) {
                vmsg("抱歉，暫時不支援匿名板。");
            } else if (IS_ENABLED(CONFIG_COMMENT_MODERATION)) {
                psb_comment_manager(currboard, direct, ent, fhdr);
            } else {
#ifdef USE_COMMENTD
                // The list of commentd, as before.
                psb_commentd_manager(currboard, fhdr);
#endif
            }
            break;
    }
    return FULLUPDATE;
}

// Reports the post, or a comment of it, to the moderators of the board
// (CreatePostReport, CreateCommentReport).
static int
report_post(int ent, fileheader_t *fhdr, const char *direct)
{
    // The comments to report, each a report of its own with the same
    // reason (as Lemmy has a report per comment); no more than may be
    // made at once.
    bof_comment_t picked[BOF_REPORT_RATE_MAX];
    int npicked = 0;
    // The reason, with its kind before it, fits bof_report_t.reason.
    char reason[sizeof(((bof_report_t *)0)->reason) - 16];
    char full[sizeof(((bof_report_t *)0)->reason)];
    const char *kind;
    // The lines of the post marked, and what they say.
    char lines[sizeof(((bof_report_t *)0)->original_post_body)] = "";
    int site_rule = 0, y = 2, from = 0, to = 0;

    if (currstat == RMAIL || !HasUserPerm(PERM_LOGINOK) ||
        fhdr->filename[0] == '.' || !fhdr->filename[0])
        return DONOTHING;

    int ans = vans("檢舉: (1)這篇文章 (2)文章中的" COMMENT_STR " [q]取消: ");
    if (ans == '2') {
        if (!(npicked = psb_pick_comments(currboard, direct, ent, fhdr, picked,
                                          ARRAY_SIZE(picked))))
            return FULLUPDATE;
    } else if (ans == '1') {
        // The body as bof gives it, so the lines are counted as the
        // moderators see them.
        char body[PATHLEN];
        bof_post_version_t ver;
        bof_post_ref_t ref = bof_ref(direct, ent, fhdr);
        int ok;
        scratch_path(body, sizeof(body), "report.pick");
        if (bof_bbs_get_post_body(&ref, body, &ver) != BOF_OK) {
            vmsg("無法讀取文章。");
            return FULLUPDATE;
        }
        ok = psb_pick_lines(fhdr->title, body, &from, &to, lines,
                            sizeof(lines));
        unlink(body);
        if (!ok)
            return FULLUPDATE;
    } else {
        return FULLUPDATE;
    }

    clear();
    vs_hdr2(npicked ? "檢舉" COMMENT_STR : "檢舉文章", currboard);
    mvprints(y++, 0, "文章: %.*s", t_columns - 8, fhdr->title);
    if (from > 0)
        mvprints(y++, 0, "標出: 第 %d～%d 行", from, to);
    for (int i = 0; i < npicked; i++) {
        char line[sizeof(picked[i].content)];
        psb_comment_line(line, sizeof(line), picked[i].content);
        mvprints(y++, 0, COMMENT_STR " #%d %s: %.*s", picked[i].bbs_floor,
                 picked[i].creator, t_columns > 30 ? t_columns - 30 : 0, line);
    }
    mvouts(y + 1, 0, "檢舉會送給本看板的板主，板主不會看到檢舉人是誰；\n"
           "違反站規的檢舉則只送給站方。請勿濫用。");
    // The kinds as Lemmy's clients offer them (Breaks Community Rules,
    // Spam or Abuse, a custom reason), kept as the same words so that the
    // reports of a post are counted by kind; the site's rules are
    // violates_instance_rules.
    ans = vans("類別: (1)違反板規 (2)違反站規 (3)廣告或騷擾 (4)其他 [q]取消: ");
    switch (ans) {
    case '1': kind = REPORT_KIND_RULES; break;
    case '2': kind = REPORT_KIND_SITE; site_rule = 1; break;
    case '3': kind = REPORT_KIND_SPAM; break;
    case '4': kind = NULL; break;
    default: return FULLUPDATE;
    }
    reason[0] = '\0';
    vtextarea_opts_t opts = {
        .line_prompt = kind ?
            ANSI_COLOR(1;36) "補充說明" ANSI_RESET " (可不填，直接 Enter 送出；Tab/Ctrl-I 改為多行)" :
            ANSI_COLOR(1;36) "請輸入檢舉理由" ANSI_RESET " (Tab/Ctrl-I 改為多行)",
        .prompt = ANSI_COLOR(1;36) "請輸入檢舉理由" ANSI_RESET
            " (Enter換行, ^X送出, ^C取消)",
        .caption = " 檢舉理由 ",
        .max_rows = 6,
    };
    // A kind needs no more (an empty one cannot be told from giving up:
    // the confirmation below is where to give up).
    if ((vtextarea(reason, sizeof(reason), &opts) <= 0 || !*reason) && !kind)
        return FULLUPDATE;
    // Kept as one line, as the lists show it.
    for (char *p = reason; *p; p++)
        if (*p == '\n')
            *p = ' ';
    if (!kind)
        strlcpy(full, reason, sizeof(full));
    else if (*reason)
        snprintf(full, sizeof(full), "%s: %s", kind, reason);
    else
        strlcpy(full, kind, sizeof(full));
    if (vans("確定要送出檢舉嗎？[y/N] ") != 'y')
        return FULLUPDATE;

    bof_actor_t me = bof_me();
    int sent = 0, already = 0;
    bof_error_t err = BOF_OK;
    for (int i = 0; i < (npicked ? npicked : 1); i++) {
        bof_create_report_t req = {
            .post = bof_ref(direct, ent, fhdr),
            .bbs_floor = npicked ? picked[i].bbs_floor : 0,
            .bbs_comment_text = npicked ? picked[i].content : NULL,
            .reason = full, .violates_instance_rules = site_rule,
            .bbs_line_from = from, .bbs_line_to = to, .bbs_lines = lines,
        };
        bof_error_t e = bof_create_report(&me, &req, NULL);
        if (e == BOF_OK)
            sent++;
        else if (e == BOF_ERR_BBS_ALREADY_REPORTED)
            already++;
        else
            err = e;
    }
    if (err == BOF_ERR_RATE_LIMITED)
        vmsgf("已送出 %d 件；檢舉太頻繁，其餘請稍後再試。", sent);
    else if (err == BOF_ERR_COULDNT_FIND_POST)
        vmsg("文章已不存在。");
    else if (err != BOF_OK)
        vmsgf("已送出 %d 件；其餘檢舉失敗，請稍後再試。", sent);
    else if (already && !sent)
        vmsg("您已檢舉過，板主尚未處理。");
    else if (already)
        vmsgf("已送出 %d 件 (%d 件您已檢舉過)，謝謝。", sent, already);
    else
        vmsg("檢舉已送出，謝謝。");
    return FULLUPDATE;
}

/* ----------------------------------------------------- */
/* 看板功能表                                            */
/* ----------------------------------------------------- */
DEFINE_READ_ITEM_CMD(bbs_cmd_show_filename, show_filename)
DEFINE_READ_ITEM_CMD(bbs_cmd_manage_post, manage_post)
DEFINE_READ_NOITEM_CMD(bbs_cmd_hold_lottery, hold_lottery)
DEFINE_READ_NOITEM_CMD(bbs_cmd_enter_digest, enter_digest)
DEFINE_READ_NOITEM_CMD(bbs_cmd_new_post, new_post)
DEFINE_READ_NOITEM_CMD(bbs_cmd_post_petition, do_post_petition)
DEFINE_READ_NOITEM_CMD(bbs_cmd_whereami, whereami)
DEFINE_READ_ITEM_CMD(bbs_cmd_cross_post, cross_post)
DEFINE_READ_ITEM_CMD(bbs_cmd_comment, comment)
DEFINE_READ_ITEM_CMD(bbs_cmd_vote_post, vote_post)
DEFINE_READ_ITEM_CMD(bbs_cmd_limitedit, do_limitedit)
DEFINE_READ_ITEM_CMD(bbs_cmd_del_range, del_range_post)
DEFINE_READ_ITEM_CMD(bbs_cmd_edit_post, edit_post)
DEFINE_READ_ITEM_CMD(bbs_cmd_forward_post, forward_post)
DEFINE_READ_NOITEM_CMD(bbs_cmd_config, b_config)
DEFINE_READ_ITEM_CMD(bbs_cmd_solve_post, solve_post)
DEFINE_READ_ITEM_CMD(bbs_cmd_view_postinfo, view_postinfo)
DEFINE_READ_NOITEM_CMD(bbs_cmd_poll_results, b_poll_results)
DEFINE_READ_ITEM_CMD(bbs_cmd_edit_title, edit_title)
DEFINE_READ_ITEM_CMD(bbs_cmd_quick_acl, b_quick_acl)
DEFINE_READ_NOITEM_CMD(bbs_cmd_poll, b_poll)
DEFINE_READ_ITEM_CMD(bbs_cmd_pin_post, pin_post)
DEFINE_READ_NOITEM_CMD(bbs_cmd_notes, b_notes)
DEFINE_READ_ITEM_CMD(bbs_cmd_cite_post, cite_post)
DEFINE_READ_ITEM_CMD(bbs_cmd_del_post, del_post)
DEFINE_READ_NOITEM_CMD(bbs_cmd_join_gamble, join_gamble)
DEFINE_READ_ITEM_CMD(bbs_cmd_good_post, good_post)
DEFINE_READ_ITEM_CMD(bbs_cmd_mark_post, mark_post)
DEFINE_READ_ITEM_CMD(bbs_cmd_read_post, read_post)
DEFINE_READ_NOITEM_CMD(bbs_cmd_select_board, select_board_to_read)
DEFINE_READ_ITEM_CMD(bbs_cmd_mark_read, b_mark_read_unread)
DEFINE_READ_ITEM_CMD(bbs_cmd_call_in, b_call_in)
DEFINE_READ_ITEM_CMD(bbs_cmd_reply_post, reply_post)
DEFINE_READ_NOITEM_CMD(bbs_cmd_man, b_man)
DEFINE_READ_ITEM_CMD(bbs_cmd_view_history, view_posthistory)
DEFINE_READ_ITEM_CMD(bbs_cmd_report_post, report_post)

const cmd_t read_comms[] = {
    { KEY_RIGHT, "閱讀", "閱讀選取的文章", bbs_cmd_read_post, 0, CMD_PRIO_NORM, true },
    { KEY_ENTER, NULL, NULL, bbs_cmd_read_post, 0, CMD_PRIO_NONE, true },
    { 'r', NULL, NULL, bbs_cmd_read_post, 0, CMD_PRIO_NONE, true },
    { 'l', NULL, NULL, bbs_cmd_read_post, 0, CMD_PRIO_NONE, true },
    { 'z', "精華區", "進入看板精華區", bbs_cmd_man, 0, CMD_PRIO_NORM },
    { KEY_TAB, "文摘", "進入看板文摘", bbs_cmd_enter_digest, 0, CMD_PRIO_NORM },
    { 's', "選擇看板", "搜尋並切換至其他看板", bbs_cmd_select_board, 0, CMD_PRIO_NORM },
    { 'b', "進板", "查看進板畫面與備忘錄", bbs_cmd_notes, 0, CMD_PRIO_NORM },
    { 'B', NULL, NULL, bbs_cmd_notes, 0, CMD_PRIO_NONE },
    { 'i', "看板設定", "查詢或修改看板設定", bbs_cmd_config, 0, CMD_PRIO_NORM },
    { 'I', NULL, NULL, bbs_cmd_config, 0, CMD_PRIO_NONE },
    { Ctrl('X'), "轉錄", "轉錄文章至其他看板", bbs_cmd_cross_post, 0, CMD_PRIO_NORM, true },
    { Ctrl('P'), "發表", "發表新文章", bbs_cmd_new_post, 0, CMD_PRIO_HIGH },
    { 'y', "回應", "回覆文章或參與連署", bbs_cmd_reply_post, 0, CMD_PRIO_HIGH, true },
    { 'Y', NULL, NULL, bbs_cmd_reply_post, 0, CMD_PRIO_NONE, true },
    { 'X', COMMENT_STR, "推薦或評論文章", bbs_cmd_comment, 0, CMD_PRIO_HIGH, true },
    { '%', IS_ENABLED(CONFIG_RATING) ? "評分" : NULL,
      IS_ENABLED(CONFIG_RATING) ? "評分文章(推/噓)" : NULL,
      IS_ENABLED(CONFIG_RATING) ? bbs_cmd_vote_post : bbs_cmd_comment, 0,
      IS_ENABLED(CONFIG_RATING) ? CMD_PRIO_HIGH : CMD_PRIO_NONE, true },
    { 'd', "刪除", "刪除選取的文章", bbs_cmd_del_post, 0, CMD_PRIO_HIGH, true },
    { 'E', "編輯", "編輯文章內容", bbs_cmd_edit_post, 0, CMD_PRIO_LOW, true },
    { 'v', "已讀/未讀", "切換文章已讀或未讀狀態", bbs_cmd_mark_read, 0, CMD_PRIO_LOW, true },
    { 'w', "丟水球", "丟水球給文章作者", bbs_cmd_call_in, PERM_LOGINOK, CMD_PRIO_LOW, true },
    { 'W', NULL, NULL, bbs_cmd_call_in, PERM_LOGINOK, CMD_PRIO_NONE, true },
    { Ctrl('Y'), NULL, "查詢目前位置", bbs_cmd_whereami, 0, CMD_PRIO_NONE },
    { Ctrl('W'), NULL, NULL, bbs_cmd_whereami, 0, CMD_PRIO_NONE },
    { 'F', NULL, "轉寄文章至信箱", bbs_cmd_forward_post, PERM_FORWARD, CMD_PRIO_NONE, true },
    { Ctrl('V'), NULL, "發起活動連署", bbs_cmd_post_petition, 0, CMD_PRIO_NONE },
    { 'V', NULL, "參與看板投票", bbs_cmd_poll, 0, CMD_PRIO_NONE },
    { 'R', NULL, "查看投票結果", bbs_cmd_poll_results, 0, CMD_PRIO_NONE },
    { 'f', NULL, "參與看板樂透投注", bbs_cmd_join_gamble, PERM_LOGINOK, CMD_PRIO_NONE },
    { 'Q', NULL, "查詢文章詳細資訊", bbs_cmd_view_postinfo, 0, CMD_PRIO_NONE, true },
    { Ctrl('O'), NULL, IS_ENABLED(CONFIG_REPORT_CONTENT) ? "檢舉文章或" COMMENT_STR "給板主" : NULL,
      IS_ENABLED(CONFIG_REPORT_CONTENT) ? bbs_cmd_report_post : NULL,
      PERM_LOGINOK, CMD_PRIO_NONE, true },
    { '~', NULL, "查看文章修改記錄", bbs_cmd_view_history, PERM_BM | PERM_GROUP_OP | PERM_GROUP_LEAD, CMD_PRIO_NONE, true },
    { 'C', NULL, "設定發表/連署門檻限制", bbs_cmd_limitedit, PERM_BM | PERM_BOARDS | PERM_GROUP_LEAD, CMD_PRIO_NONE, true },
    { Ctrl('G'), NULL, "管理樂透", bbs_cmd_hold_lottery, PERM_BM, CMD_PRIO_NONE },
    { 'U', NULL, "快速禁言處分", bbs_cmd_quick_acl, PERM_BM, CMD_PRIO_NONE, true },
    { 'm', NULL, "標記/取消 m 保留文章", bbs_cmd_mark_post, PERM_BM, CMD_PRIO_NONE, true },
    { 'c', NULL, "收入文章至精華區", bbs_cmd_cite_post, 0, CMD_PRIO_NONE, true },
    { 'g', NULL, "收入文章至看板文摘", bbs_cmd_good_post, PERM_BM, CMD_PRIO_NONE, true },
    { '_', NULL, "設定置底文章", bbs_cmd_pin_post, PERM_BM, CMD_PRIO_NONE, true },
    { 'L', NULL, "設定文章結案標記", bbs_cmd_solve_post, PERM_BM, CMD_PRIO_NONE, true },
    { 'D', NULL, "刪除大範圍文章", bbs_cmd_del_range, PERM_BM, CMD_PRIO_NONE, true },
    { 'T', NULL, "修改文章標題", bbs_cmd_edit_title, 0, CMD_PRIO_NONE, true },
    { Ctrl('E'), NULL, "管理文章", bbs_cmd_manage_post, PERM_BM | PERM_POLICE, CMD_PRIO_NONE, true },
    { Ctrl('A'), NULL, "顯示文章檔名", bbs_cmd_show_filename, PERM_SYSOP, CMD_PRIO_NONE, true },
    { 0, NULL, NULL, NULL, 0, CMD_PRIO_NONE }
};

/* Says why enter_board() failed. */
static void
say_enter_failed(int enter_ret)
{
    if (enter_ret == -2)
	vmsg("您沒有進入此看板的權限！");
    else if (enter_ret == -3)
	vmsg("無法建立或進入看板目錄！");
}

int
Read(void)
{
    int             mode0 = currutmp->mode;
    int             stat0 = currstat, tmpbid = currutmp->brc_id;

    const char *bname = currboard[0] ? currboard : DEFAULT_BOARD;
    int enter_ret = enter_board(bname);
    if (enter_ret < 0) {
	say_enter_failed(enter_ret);
        return 0;
    }

    for (;;) {
	setutmpmode(READING);
	read_next[0] = 0;

	if (currbid != bnote_lastbid &&
	    board_note_time && *board_note_time) {
	    int mr;

	    mr = more(TEMP_BFILE(currboard, fn_notes), NA);
	    if(mr == -1)
		*board_note_time=0;
	    else if (mr != READ_NEXT)
		pressanykey();
	}
	// Moderators are told of open reports once they enter the board.
	if (IS_ENABLED(CONFIG_REPORT_CONTENT) &&
	    currbid != bnote_lastbid && CBRD_IS_BM()) {
	    int nreports = board_open_reports(currboard);
	    if (nreports > 0)
		vmsgf("本看板有 %d 件未處理的檢舉，可在看板設定 (i) 處理。",
		      nreports);
	}
	bnote_lastbid = currbid;
	i_read(READING, currdirect, readtitle, readdoent, read_comms,
	       &board_read_source);
	currmode &= ~MODE_POSTCHECKED;
	brc_update();
	// 's' chose another board: read it in a list of its own, or the old
	// one again if it can't be entered. If a ZA switch was chosen at its
	// prompt (Ctrl-U), go there once the board is entered.
	if (!read_next[0])
	    break;
	char next[BRDNAME_SIZE], old[BRDNAME_SIZE];
	STRLCPY(next, read_next);
	STRLCPY(old, currboard);
	if ((enter_ret = enter_board(next)) < 0) {
	    say_enter_failed(enter_ret);
	    if (enter_board(old) < 0)
		break;
	}
	if (ZA_Waiting())
	    break;
    }
    read_next[0] = 0;
    setutmpbid(tmpbid);
    currutmp->mode = mode0;
    currstat = stat0;
    return 0;
}

int
ReadSelect(void)
{
    int             mode0 = currutmp->mode;
    int             stat0 = currstat;
    int		    changed = 0;

    currstat = SELECT;
    if (do_select() == NEWDIRECT)
    {
	Read();
	changed = 1;
    }
    // need to set utmpbid here...
    // because Read() just restores settings.
    // and 's' directly calls here.
    // so if we don't reset then utmpbid will be out-of-sync.
    // fix someday...
    setutmpbid(0);
    currutmp->mode = mode0;
    currstat = stat0;
    return changed;
}
