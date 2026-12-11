#ifndef INCLUDE_COMMON_H
#define INCLUDE_COMMON_H

// Load local configurations because we will use that to decide default
// configurations now.
#include "config.h"

#define STR_GUEST	"guest"	    // guest account
#define STR_REGNEW	"new"	    // 用來建新帳號的名稱
#ifdef USE_VERIFYDB_ACCOUNT_RECOVERY
# define STR_RECOVER	"/recover"  // recover function
#endif

#define DEFAULT_BOARD   str_sysop

#ifndef GET_SVC_SOCKET
#define GET_SVC_SOCKET(name) (BBSHOME "/run/" #name ".svc.sock")
#endif

// BBS Configuration Files
#define FN_CONF_EDITABLE	"etc/editable"	    // 站務可編輯的系統檔案列表
#define FN_CONF_RESERVED_ID	"etc/reserved.id"   // 保留系統用無法註冊的 ID
#define FN_CONF_BINDPORTS	"etc/bindports.conf"   // 預設要提供連線服務的 port 列表
#define FN_CONF_BANIP           BBSHOME "/etc/banip.conf"    // 禁止連線的 IP 列表

// BBS Data File Names
#define FN_PASSWD       BBSHOME "/.PASSWDS"      /* User records */
#define FN_USSONG       "ussong"        /* 點歌統計 */
#define FN_POST_NOTE    "post.note"     /* po文章備忘錄 */
#define FN_POST_BID     "post.bid"
#define FN_MONEY        "etc/money"
#define FN_OVERRIDES    "overrides"
#define FN_REJECT       "reject"
#define FN_WATER        "water"         // 舊水桶
#define FN_MUTED        "muted"        // 禁言/水桶名單
#define FN_MUTED_HISTORY "muted.history"  // 看板禁言歷史 (由 modlog.audit 產生)
#define FN_MUTED_ANNOUNCE "muted.announce"  // 禁言公告
#define FN_MODLOG "modlog"  // 管理紀錄 (板主可編輯)
#define FN_MODLOG_AUDIT "modlog.audit"  // 管理稽核紀錄 (板主不可修改)
#define FN_REMOVE_REASONS "remove.reasons"  // 板主自訂的常用移除理由，一行一個
#define FN_MUTE_REASONS "mute.reasons"  // 板主自訂的常用禁言理由，一行一個
#define FN_REPORTS "reports"  // reports to the moderators (bof)
#define FN_SITE_REPORTS "etc/reports"  // reports against the site rules (bof)
#define FN_LOCKED_POST "etc/locked_post"  // body of locked posts, if any (bof)
#define FN_USER_MUTED_HISTORY "muted.history"  // 使用者禁言歷史記錄
#define FN_BADPOST_HISTORY "badpost.history"  // 劣文歷史記錄
#define FN_POLL_VOTERS  "can_vote"
#define FN_VISABLE      "visable"	// 不知道是誰拼錯的，將錯就錯吧...
#define FN_ALOHAED      "alohaed"       // 上站要通知我的名單 (編輯用)
#define FN_USIES        "usies"         /* BBS log */
#define FN_ACCOUNT_EVENTS "log/account_events.log" /* accounts made and deleted, posted to Security daily */
#define FN_DIR		".DIR"
#define GEM_DIGEST_DIR  "DIGEST"        /* 看板文摘: a directory of the gem area */
#define GEM_DIGEST_TITLE "◆ [文摘]"
#define FN_BOARD        ".BRD"          /* board list */
#define FN_BOARD_LINKS  ".BRD.links"    /* board links: group_bid target_bid created_at */
#define FN_BOARD_LINKS_LOCK ".BRD.links.lock"
#define FN_USEBOARD     "usboard"       /* 看板統計 */
#define FN_TOPSONG      "etc/topsong"

/* tmp/ is memory (mount a tmpfs there), lost on a reboot: the scratch of
 * processes, tmp/<pid>/ (common/bbs/scratch.c), cleared as the BBS starts,
 * and what services want fast, DIR_SVC_TMP/<service>/ (svc_tmp_path()).
 * What is kept after an account or a board is removed goes to purged/
 * (rotatelog snapshots it), caches to cache/. */
#define DIR_SCRATCH       "tmp"
#define DIR_SVC_TMP       "tmp/svc"
#define DIR_PURGED_HOME   "purged/home"
#define DIR_PURGED_BOARDS "purged/boards"
#define DIR_PURGED_SONGS  "purged/songs"
#define FN_BANIP_CACHE    "cache/banip.cache"
#define FN_OVERRIDES    "overrides"
#define FN_TICKET       "ticket"
#define FN_TICKET_END   "ticket.end"
#define FN_TICKET_SETUP "ticket.setup"   /* a new lottery being set up */
#define FN_TICKET_SETUP_LOCK "ticket.setup.lock" /* held while setting one up */
#define FN_TICKET_LOCK  "ticket.end.lock"
#define FN_TICKET_ITEMS "ticket.items"
#define FN_TICKET_RECORD "ticket.data"
#define FN_TICKET_USER    "ticket.user"  
#define FN_TICKET_OUTCOME "ticket.outcome"
#define FN_TICKET_BRDLIST "boardlist"
#define LOTTERY_MIN_PRICE   10      // the price range of a lottery
#define LOTTERY_MAX_PRICE   10000
#define FN_MAIL_ACCOUNT_SYSOP "etc/mail_account_sysop"  // 帳號站長信箱列表
#define FN_MAIL_ACCOUNT_SYSOP_DESC "etc/mail_account_sysop_desc"  // 帳號站長信箱說明
#define FN_CONTENT_ALERT "etc/content/alert"  // Notes in content alerts (content.svc)
#define FN_ACTIVITY_ALERT "etc/activity_alert" // Notes in activity alerts (activity.svc)
#define FN_POSTTYPE	"posttype"
#define FN_ANONID_KEY "etc/anonid.key"  // Site key of the anonymous IDs in 'Q' (created on first use)
#define FN_FILE_SUSPICIOUS_DESC "etc/file_suspicious_desc"  // 待查證文章標記說明
#define FN_MAIL_NEWUSER_NOTICE "etc/mail_newuser_notice" // 新帳號寄出的信件開頭的提醒
#define FN_USERMEMO	"memo.txt"	// 使用者個人記事本
#define FN_BADLOGIN	"logins.bad"	// in BBSHOME & user directory
#ifndef SZ_BADLOGIN_HISTORY
#define SZ_BADLOGIN_HISTORY (32000)	// max size of logins.bad.history
#endif
#define FN_RECENTLOGIN	"logins.recent"	// in user directory
#define FN_USERSECURITY	"user.security"	// in user directory
#define FN_FORWARD      ".forward"      /* auto forward */
#define FN_MAIL_QUOTA_EXEMPT ".mail_quota_exempt" /* groupbuy host whitelist */
#ifndef SZ_RECENTLOGIN
#define SZ_RECENTLOGIN	(16000)		// size of max recent log before rotation
#endif
#define FN_RECENTPAY    "money.recent"
#ifndef SZ_RECENTPAY
#define SZ_RECENTPAY    (16000)
#endif

// 自訂刪除文章時出現的標題與檔案
#ifndef FN_SAFEDEL
#define FN_SAFEDEL	".deleted"
#endif // FN_SAFEDEL
// Titles of safe-deleted posts: deleted by the author, or removed by
// moderators (like Lemmy). service/nest/importer knows them too.
#ifndef STR_SAFEDEL_TITLE
#define STR_SAFEDEL_TITLE   "(本文已被刪除)"
#endif
#ifndef STR_SAFEREMOVE_TITLE
#define STR_SAFEREMOVE_TITLE "(本文已被移除)"
#endif
// The label of the reason appended to a deleted post (bof keeps its sources
// ASCII, so its Big5 text is here).
#define STR_DELETE_REASON   "刪除原因"
// The marks of comments (push, boo, arrow) in the files of posts, and what
// is left of a removed comment (by, of whom, reason) and noted in the
// revision of the post kept before it (when, by, reason, of whom, comment).
#define STR_COMMENT_PUSH    "推"
#define STR_COMMENT_BOO     "噓"
#define STR_COMMENT_ARROW   "→"
#define STR_COMMENT_REMOVED_BY   " 移除 "
#define STR_COMMENT_REMOVED_BY_OLD " 刪除 "  /* in notes written before */
#define STR_COMMENT_REMOVED_OF   " 的推文: "
#define STR_COMMENT_REMOVED_LINE \
    "(%s" STR_COMMENT_REMOVED_BY "%s" STR_COMMENT_REMOVED_OF "%s)"
#define STR_COMMENT_REMOVED_NOTE "移除推文: %s %s理由: %s\n推文內容: %s: %s\n"
// Noted in the revision kept when a comment is edited (when, by, of whom,
// what it said).
#define STR_COMMENT_EDITED_NOTE "修改推文: %s %s\n原推文: %s: %s\n"
// What replaces a masked line of a post, the note appended (by, when,
// reason) and the pattern noted in the revision kept.
#define STR_MASKED_LINE     "[部份違規文字已刪除]"
#define STR_MASK_NOTE       "%s 於 %s 刪除部份違規文字,原因: %s\n"
#define STR_MASK_PATTERN    "違規文字樣式: %s\n"
// The note at the end of a post whose score was reset (by, when).
#define STR_SCORE_RESET_NOTE "%s 於 %s 將推薦值歸零\n"
// The texts of modlog records: the quotes around what a record is about,
// and the labels of a post, who did it and the reason; and the note in the
// audit record of an edit of the public modlog. Fields are indented by
// MODLOG_INDENT.
#define MODLOG_INDENT       "  "
#define STR_MODLOG_LQUOTE   "「"
#define STR_MODLOG_RQUOTE   "」"
#define STR_MODLOG_POST     "文章"
#define STR_MODLOG_BY       "執行"
#define STR_MODLOG_WHY      "理由"
#define STR_MODLOG_EDITED   "編輯管理紀錄"
// The kinds of reports (as Lemmy's clients offer them), the reason's words
// before ": ", or the whole reason.
#define REPORT_KIND_RULES   "違反板規"
#define REPORT_KIND_SITE    "違反站規"
#define REPORT_KIND_SPAM    "廣告或騷擾"
#define FN_EDITHISTORY  ".history"

/* Deleted posts leave a record (tombstone) on boards with at least this
 * many readers (0: always): it saves rewriting .DIR, keeps cursors from
 * jumping and shows why the post went. */
#ifndef SAFE_ARTICLE_DELETE_NUSER
#define SAFE_ARTICLE_DELETE_NUSER (50)
#endif

#define MSG_DEL_CANCEL  "取消刪除"
#define MSG_BIG_BOY     "我是大帥哥! ^o^Y"
#define MSG_BIG_GIRL    "世紀大美女 *^-^*"
#define MSG_LITTLE_BOY  "我是底迪啦... =)"
#define MSG_LITTLE_GIRL "最可愛的美眉! :>"
#define MSG_MAN         "麥當勞叔叔 (^O^)"
#define MSG_WOMAN       "叫我小阿姨!! /:>"
#define MSG_PLANT       "植物也有性別喔.."
#define MSG_MIME        "礦物總沒性別了吧"

#define MSG_CLOAKED     "已進入隱形模式(不列於使用者名單上)"
#define MSG_UNCLOAK     "已離開隱形模式(公開於使用者名單上)"

#define MSG_WORKING     "處理中，請稍候..."

#define MSG_CANCEL      "取消。"
#define MSG_USR_LEFT    "使用者已經離開了"
#define MSG_NOBODY      "目前無人上線"
#define MSG_IPC_ERR     "系統連線服務異常，請稍候再試。"

#define MSG_DEL_OK      "刪除完畢"
#define MSG_DEL_CANCEL  "取消刪除"
#define MSG_DEL_ERROR   "刪除錯誤"
#define MSG_DEL_NY      "請確定刪除(Y/N)?[N] "
#define MSG_GROUP_GONE  "此群組已不存在。"

#define MSG_FWD_OK      "文章轉寄完成!"
#define MSG_FWD_ERR1    "轉寄錯誤: 系統錯誤 system error"
#define MSG_FWD_ERR2    "轉寄錯誤: 位址錯誤 address error"
#define MSG_MAILBOX_FULL "信箱已滿"
#define MSG_FWD_ERR4    "轉寄錯誤: 對方" MSG_MAILBOX_FULL

#define MSG_SURE_NY     "請您確定(Y/N)？[N] "
#define MSG_SURE_YN     "請您確定(Y/N)？[Y] "

#define MSG_BID         "請輸入看板名稱: "
#define MSG_UID         "請輸入使用者代號: "
#define MSG_PASSWD      "請輸入您的密碼: "

#define MSG_BIG_BOY     "我是大帥哥! ^o^Y"
#define MSG_BIG_GIRL    "世紀大美女 *^-^*"
#define MSG_LITTLE_BOY  "我是底迪啦... =)"
#define MSG_LITTLE_GIRL "最可愛的美眉! :>"
#define MSG_MAN         "麥當勞叔叔 (^O^)"
#define MSG_WOMAN       "叫我小阿姨!! /:>"
#define MSG_PLANT       "植物也有性別喔.."
#define MSG_MIME        "礦物總沒性別了吧"

#define ERR_BOARD_OPEN  ".BOARD 開啟錯誤"
#define ERR_BOARD_UPDATE        ".BOARD 更新有誤"
#define ERR_PASSWD_OPEN ".PASSWDS 開啟錯誤"

#define ERR_BID         "你搞錯了啦！沒有這個板喔！"
#define ERR_UID         "這裡沒有這個人啦！"
#define ERR_PASSWD      "密碼不對或無此帳號。請檢查大小寫及有無輸入錯誤。"
#define ERR_2FA         "2FA 兩階段驗證失敗。"
#define ERR_FILENAME    "檔名不正確！"

#define TN_ANNOUNCE	"[公告]"

#define STR_AUTHOR1     "作者:"
#define STR_AUTHOR2     "發信人:"
#define STR_POST1       "看板:"
#define STR_POST2       "站內:"
#define STR_HIDDEN_POST_BODY "※ 本文已被鎖定，無法檢視內容。"
// The lines of the header of a post and its origin line (bof writes them
// as the editor does).
#define STR_POST_TITLE  "標題:"
#define STR_POST_TIME   "時間:"
#define STR_POST_ORIGIN "發信站:"
#define STR_POST_FROM   "來自:"

#define STR_LOGINDAYS	"登入次數"
#define STR_LOGINDAYS_QTY "次"

/* AIDS */
#define AID_DISPLAYNAME	"文章代碼(AID)"
/* end of AIDS */

/* QUERY_ARTICLE_URL */
#define URL_DISPLAYNAME "文章網址"
/* end of QUERY_ARTICLE_URL */

/* Post mark and reference mark (※) */
#define STR_REF_MARK        "※"
#define STR_REFMARK         STR_REF_MARK
#define STR_POST_MARK       "※ "
#ifndef POST_END_MARK
#define POST_END_MARK       STR_POST_MARK
#endif

#define LEN_REF_MARK        (sizeof(STR_REF_MARK) - 1)
#define LEN_POST_MARK       (sizeof(STR_POST_MARK) - 1)

static inline int
is_ref_mark(const char *s)
{
    return s && (*(const unsigned char *)s == (unsigned char)STR_REF_MARK[0]) &&
           (strncmp(s, STR_REF_MARK, LEN_REF_MARK) == 0);
}

static inline int
is_post_mark(const char *s)
{
    return s && (*(const unsigned char *)s == (unsigned char)STR_POST_MARK[0]) &&
           (strncmp(s, STR_POST_MARK, LEN_POST_MARK) == 0);
}

#define IS_REF_MARK(s)      is_ref_mark((const char *)(s))
#define IS_POST_MARK(s)     is_post_mark((const char *)(s))

/* Opens every comment line nest.svc writes (see mbbsd/comments.c): ASCII
 * RS, which cannot be typed, so no text is taken for a comment. */
#define COMMENT_LINE_MARK   '\x1e'

/* LONG MESSAGES */
#define MSG_SELECT_BOARD ANSI_COLOR(7) "【 選擇看板 】" ANSI_RESET "\n" \
			"請輸入看板名稱(按空白鍵自動搜尋): "

#define MSG_SEPARATOR \
"───────────────────────────────────────"

/* Flags to getdata input function */
#define NOECHO       0
#define DOECHO       1
#define LCECHO       2
#define NUMECHO	     4
#define GCARRY	     8	// (from M3) do not empty input buffer. 
#define PASSECHO    0x10 

#define YEA  1		       /* Booleans  (Yep, for true and false) */
#define NA   0

#define EQUSTR 0	/* for strcmp */

/* 好友關係 */
#define IRH 1   /* I reject him (effective: pure reject, excludes ISH). */
#define HRM 2   /* He rejects me (effective: pure reject, excludes HSM). */
#define IBH 4   /* I am board friend of him.	*/
#define IFH 8   /* I friend him (He is one of my friends). */
#define HFM 16  /* He friends me (I am one of his friends). */
#define ISH 32  /* I super-friend him (in both my friend & reject lists). */
#define HSM 64  /* He super-friends me (in both his friend & reject lists). */
#define ST_FRIEND  (IBH | IFH | HFM)
#define ST_SUPER   (ISH | HSM)
#define ST_REJECT  (IRH | HRM)

static inline int
friend_normalize_stat(int stat)
{
    if ((stat & (IFH | IRH)) == (IFH | IRH) || (stat & ISH))
        stat = (stat & ~IRH) | IFH | ISH;
    if ((stat & (HFM | HRM)) == (HFM | HRM) || (stat & HSM))
        stat = (stat & ~HRM) | HFM | HSM;
    return stat;
}

static inline int
friend_raw_stat(int stat)
{
    if ((stat & (IFH | IRH)) == (IFH | IRH) || (stat & ISH))
        stat |= IFH | IRH | ISH;
    if ((stat & (HFM | HRM)) == (HFM | HRM) || (stat & HSM))
        stat |= HFM | HRM | HSM;
    return stat;
}

#define FRIEND_ONLINE_SLOT_BITS 18
#define FRIEND_ONLINE_UID_BITS  6
#define FRIEND_ONLINE_STAT_BITS 8
#define FRIEND_ONLINE_SLOT_MASK ((1U << FRIEND_ONLINE_SLOT_BITS) - 1U)
#define FRIEND_ONLINE_UID_MASK  ((1U << FRIEND_ONLINE_UID_BITS) - 1U)
#define FRIEND_ONLINE_STAT_MASK ((1U << FRIEND_ONLINE_STAT_BITS) - 1U)
#define FRIEND_ONLINE_UID_TAG(uid) \
    (((uid) > 0) ? ((((unsigned int)(uid) % FRIEND_ONLINE_UID_MASK) + 1U)) : 0U)
#define FRIEND_ONLINE_PACK(stat, uid, slot) \
    ((((unsigned int)friend_raw_stat(stat) & FRIEND_ONLINE_STAT_MASK) << (FRIEND_ONLINE_SLOT_BITS + FRIEND_ONLINE_UID_BITS)) | \
     ((FRIEND_ONLINE_UID_TAG(uid) & FRIEND_ONLINE_UID_MASK) << FRIEND_ONLINE_SLOT_BITS) | \
     ((unsigned int)(slot) & FRIEND_ONLINE_SLOT_MASK))
#define FRIEND_ONLINE_SLOT(val) ((int)((unsigned int)(val) & FRIEND_ONLINE_SLOT_MASK))
#define FRIEND_ONLINE_RAW_STAT(val) ((int)((unsigned int)(val) >> (FRIEND_ONLINE_SLOT_BITS + FRIEND_ONLINE_UID_BITS)))
#define FRIEND_ONLINE_STAT(val) friend_normalize_stat(FRIEND_ONLINE_RAW_STAT(val))
#define FRIEND_ONLINE_EXTRACT_TAG(val) (((unsigned int)(val) >> FRIEND_ONLINE_SLOT_BITS) & FRIEND_ONLINE_UID_MASK)
#define FRIEND_ONLINE_VALID_UID(val, uid) \
    (FRIEND_ONLINE_EXTRACT_TAG(val) == 0 || \
     FRIEND_ONLINE_EXTRACT_TAG(val) == FRIEND_ONLINE_UID_TAG(uid))
#if defined(__STDC_VERSION__) && __STDC_VERSION__ >= 201112L
_Static_assert(FRIEND_ONLINE_SLOT_BITS + FRIEND_ONLINE_UID_BITS + FRIEND_ONLINE_STAT_BITS == 32,
               "friend_online bitfields must sum to 32 bits");
_Static_assert((ST_FRIEND | ST_SUPER | ST_REJECT) <= FRIEND_ONLINE_STAT_MASK,
               "friend status flags exceed FRIEND_ONLINE_STAT_BITS capacity");
#ifdef USHM_SIZE
_Static_assert(USHM_SIZE <= (1 << FRIEND_ONLINE_SLOT_BITS),
               "USHM_SIZE exceeds FRIEND_ONLINE_SLOT_BITS capacity");
#endif
#endif

#define QCAST           int (*)(const void *, const void *)
#define chartoupper(c)  ((c >= 'a' && c <= 'z') ? c+'A'-'a' : c)

#define LEN_AUTHOR1     5
#define LEN_AUTHOR2     7

/* the title of article will be truncate to PROPER_TITLE_LEN */
#define PROPER_TITLE_LEN	42


/* ----------------------------------------------------- */
/* 水球模式 邊界定義                                     */
/* ----------------------------------------------------- */
#define WB_OFO_USER_TOP		1
#define WB_OFO_USER_NUM		5
#define WB_OFO_USER_BOTTOM	(WB_OFO_USER_TOP + WB_OFO_USER_NUM - 1)
#define WB_OFO_USER_LEFT	28
#define WB_OFO_MSG_TOP		7
#define WB_OFO_MSG_BOTTOM	14
#define WB_OFO_MSG_LEFT		4

/* ----------------------------------------------------- */
/* 標題類形                                              */
/* ----------------------------------------------------- */
#define SUBJECT_NORMAL      0
#define SUBJECT_REPLY       1
#define SUBJECT_FORWARD     2
#define SUBJECT_LOCKED      3

/* ----------------------------------------------------- */
/* 群組名單模式   Ptt                                    */
/* ----------------------------------------------------- */
#define FRIEND_OVERRIDE 0
#define FRIEND_REJECT   1
#define FRIEND_ALOHA    2
#define FRIEND_MAX      3

#define LOCK_THIS   1    // lock這線不能重複玩
#define LOCK_MULTI  2    // lock所有線不能重複玩   

#define MAX_MODES	(127)
#define MAX_DISPLAY_SCORE (100)  /* score / comments shown as 爆 at this */

#define STR_CURSOR      ">"
#define STR_CURSOR2     "●"
#define STR_UNCUR       " "
#define STR_UNCUR2      "  "

#define NOTREPLYING     -1
#define REPLYING        0
#define RECVINREPLYING  1

/* ----------------------------------------------------- */
/* 編輯器選項                                            */
/* ----------------------------------------------------- */
#define EDITFLAG_TEXTONLY   (0x00000001)
#define EDITFLAG_UPLOAD	    (0x00000002)
#define EDITFLAG_ALLOWLARGE (0x00000004)
#define EDITFLAG_ALLOWTITLE (0x00000008)
// #define EDITFLAG_ANONYMOUS  (0x00000010)
#define EDITFLAG_KIND_NEWPOST	(0x00000010)
#define EDITFLAG_KIND_REPLYPOST	(0x00000020)
#define EDITFLAG_KIND_SENDMAIL	(0x00000040)
#define EDITFLAG_KIND_MAILLIST	(0x00000080)
#define EDITFLAG_WARN_NOSELFDEL	(0x00000100)
// #define EDITFLAG_ALLOW_LOCAL    (0x00000200)
#define EDITFLAG_UNLIMITED	(0x00000400) // no limit of lines (e.g. modlog)
#define EDITFLAG_ANONPOST	(0x00000800) // editing an anonymous post
#define EDITFLAG_SITESIG_APART	(0x00001000) // no origin line: given to bof
#define EDIT_ABORTED	-1

/* ----------------------------------------------------- */
/* 聊天室常數 (xchatd)                                   */
/* ----------------------------------------------------- */
#define EXIT_LOGOUT     0
#define EXIT_LOSTCONN   -1
#define EXIT_CLIERROR   -2
#define EXIT_TIMEDOUT   -3
#define EXIT_KICK       -4

#define CHAT_LOGIN_OK       "OK"
#define CHAT_LOGIN_EXISTS   "EX"
#define CHAT_LOGIN_INVALID  "IN"
#define CHAT_LOGIN_BOGUS    "BG"

/* ----------------------------------------------------- */
/* Grayout Levels                                        */
/* ----------------------------------------------------- */
#define GRAYOUT_LOCATOR (-4)
#define GRAYOUT_STANDOUT (-3)
#define GRAYOUT_COLORBOLD (-2)
#define GRAYOUT_BOLD (-1)
#define GRAYOUT_DARK (0)
#define GRAYOUT_NORM (1)
#define GRAYOUT_COLORNORM (+2)
#define GRAYOUT_STANDEND (+3)
#define GRAYOUT_LOCEND (+4)
#define ATTR_LOCATOR GRAYOUT_LOCATOR

/* Typeahead */
#define TYPEAHEAD_NONE	(-1)
#define TYPEAHEAD_STDIN	(0)

/* ----------------------------------------------------- */
/* Constants                                             */
/* ----------------------------------------------------- */
#define DAY_SECONDS	    (86400)
#define MONTH_SECONDS	    (DAY_SECONDS*30)
#define MILLISECONDS	    (1000)  // milliseconds of one second

#ifndef SHM_HUGETLB
#define SHM_HUGETLB	04000	/* segment is mapped via hugetlb */
#endif

/* ----------------------------------------------------- */
/* Macros                                                */
/* ----------------------------------------------------- */

#if __GNUC__ < 2 || (__GNUC__ == 2 && __GNUC_MINOR__ < 96)
    #define __builtin_expect(exp,c) (exp)
#endif

#define likely(x)       __builtin_expect(!!(x), 1)
#define unlikely(x)     __builtin_expect(!!(x), 0)

#ifndef MIN
#define	MIN(a,b)	(((a)<(b))?(a):(b))
#endif
#ifndef MAX
#define	MAX(a,b)	(((a)>(b))?(a):(b))
#endif

#define ARRAY_SIZE(x)	(sizeof(x) / sizeof(x[0]))

/* Directories of the gem area of BN_NOTE whose files are the films of the
 * moving board, in order: the menus (N_SYSADBANNER of them, see menu.c),
 * the ordered songs, then ads and news. A site may lack some (skipped). */
#ifndef ORDERSONG_DIR
#define ORDERSONG_DIR   "SONGO"
#endif
#ifndef NOTE_FILM_DIRS
#define NOTE_FILM_DIRS  { "SYS", ORDERSONG_DIR, "AD", "NEWS" }
#endif
#ifndef MACROSTRLEN
#define MACROSTRLEN(x)	(sizeof(x) - 1)
#endif
#ifndef MEMBER_SIZE
#define MEMBER_SIZE(type, member) sizeof(((type *)0)->member)
#endif

#include <stddef.h>
#ifndef container_of
#define container_of(ptr, type, member) \
    ((type *)((char *)(ptr) - offsetof(type, member)))
#endif

#include <stdio.h>
#include <stdarg.h>
#include "cmsys.h" // GCC_CHECK_FORMAT

GCC_CHECK_FORMAT(3,4)
static inline const char* _temp_format_helper(
        char *buf, size_t sz, const char *fmt, ...) {
    va_list ap;
    va_start(ap, fmt);
    vsnprintf(buf, sz, fmt, ap);
    va_end(ap);
    return buf;
}

// C99 required. Temporarily allocate a string that will be released on leaving
// the caller's scope {}.
#define TEMPFORMAT(n, fmt, ...) \
    _temp_format_helper((char[SZ_COLS(n)]){0}, SZ_COLS(n), (fmt), ##__VA_ARGS__)

#define toSTR(x)	__toSTR(x)
#define __toSTR(x)	#x
#define char_lower(c)  ((c >= 'A' && c <= 'Z') ? c|32 : c)

#define LOG_IF(x, y)    { if ((x)) { y; } else {} }

#endif // INCLUDE_COMMON_H
