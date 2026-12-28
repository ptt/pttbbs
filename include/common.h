#ifndef INCLUDE_COMMON_H
#define INCLUDE_COMMON_H

// Load local configurations because we will use that to decide default
// configurations now.
#include "config.h"
#include "site_common.h"

#define DEFAULT_BOARD   str_sysop

#define LOTTERY_MIN_PRICE   10      // the price range of a lottery
#define LOTTERY_MAX_PRICE   10000
#define GEM_DIGEST_TITLE "◆ [文摘]"

// Titles of safe-deleted posts: deleted by the author, or removed by
// moderators (like Lemmy). site/service/nest/importer knows them too.
#ifndef STR_SAFEDEL_TITLE
#define STR_SAFEDEL_TITLE   "(本文已被刪除)"
#endif
#ifndef STR_SAFEREMOVE_TITLE
#define STR_SAFEREMOVE_TITLE "(本文已被移除)"
#endif
// The kinds of reports (as Lemmy's clients offer them), the reason's words
// before ": ", or the whole reason.
#define REPORT_KIND_RULES   "違反板規"
#define REPORT_KIND_SITE    "違反站規"
#define REPORT_KIND_SPAM    "廣告或騷擾"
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
#define MSG_WRITEFILE   "無法寫入檔案。"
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
#define ERR_2FA         "兩步驟驗證 (2FA) 失敗。"
#define ERR_FILENAME    "檔名不正確！"

#define TN_ANNOUNCE	"[公告]"

#define STR_AUTHOR1     "作者:"
#define STR_AUTHOR2     "發信人:"
#define STR_POST1       "看板:"
#define STR_POST2       "站內:"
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

/* LONG MESSAGES */
#define MSG_ACCESS_DOWN "系統暫時無法使用，請稍後再試。"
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

#define QCAST           int (*)(const void *, const void *)
#define chartoupper(c)  ((c >= 'a' && c <= 'z') ? c+'A'-'a' : c)

#define LEN_AUTHOR1     5
#define LEN_AUTHOR2     7

/* the title of article will be truncate to PROPER_TITLE_LEN */
#define PROPER_TITLE_LEN	42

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
#define EDITFLAG_MARKDOWN	(0x00002000) // the body is Markdown
#define EDITFLAG_ALLOWFORMAT	(0x00004000) // ^G may switch BBS/Markdown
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
/* Macros                                                */
/* ----------------------------------------------------- */

/* Directories of the gem area of BN_NOTE whose files are the films of the
 * moving board, in order: the menus (N_SYSADBANNER of them, see menu.c),
 * the ordered songs, then ads and news. A site may lack some (skipped). */
#ifndef ORDERSONG_DIR
#define ORDERSONG_DIR   "SONGO"
#endif
#ifndef NOTE_FILM_DIRS
#define NOTE_FILM_DIRS  { "SYS", ORDERSONG_DIR, "AD", "NEWS" }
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
