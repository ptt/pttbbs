#ifndef INCLUDE_CONFIG_H
#define INCLUDE_CONFIG_H

#include <syslog.h>
#include "../pttbbs.conf"

/////////////////////////////////////////////////////////////////////////////
// Configuration Helper: IS_ENABLED()
//
// 仿 Linux Kernel 的 IS_ENABLED 巨集，可以 if (IS_ENABLED(CONFIG_XXX))
// 進行編譯期條件判斷，讓編譯器執行 Dead Code Elimination,
// 同時保留語法與型別檢查，避免 #ifdef 造成的不可預期性。
//
// 行為規則：
//   - 未定義 (Undefined)              -> 0 (false)
//   - 定義為 0 (#define CONFIG_XXX 0)  -> 0 (false)
//   - 空定義   (#define CONFIG_XXX)    -> 1 (true)
//   - 定義為 1 (#define CONFIG_XXX 1)  -> 1 (true)
//
// 注意由於我們沒有使用 Kconfig, 在這裡 #define CONFIG_XXX 的行為與 Linux
// 不同。 Linux kernel 會視為 false, 這裡視為 true。
//
#define __ARG_PLACEHOLDER_          0,
#define __ARG_PLACEHOLDER_1         0,
#define _config_val(val)            __ARG_PLACEHOLDER_##val
#define _config_test(arg1_or_junk)  ___config_test(arg1_or_junk 1, 0)
#define ___config_test(__ignored, val, ...) val
#define _config_enabled(cfg)        _config_test(_config_val(cfg))
#define IS_ENABLED(option)          _config_enabled(option)

#define __IF_ENABLED_1(...)         __VA_ARGS__
#define __IF_ENABLED_0(...)
#define ___IF_ENABLED(val, ...)     __IF_ENABLED_##val(__VA_ARGS__)
#define __IF_ENABLED(val, ...)      ___IF_ENABLED(val, __VA_ARGS__)
#define IF_ENABLED(cfg, ...)        __IF_ENABLED(IS_ENABLED(cfg), __VA_ARGS__)


#define BBSPROG         BBSHOME "/bin/mbbsd"         /* 主程式 */
#define BAN_FILE        "BAN"                        /* 關站通告檔 */
#define LOAD_FILE       "/proc/loadavg"              /* for Linux */

/////////////////////////////////////////////////////////////////////////////
// System Name Configuration 系統名稱設定

/* 系統名(郵件用)，建議別超過 3 個字元。 詳見 sample/pttbbs.conf */
#ifndef BBSMNAME
#define BBSMNAME        "Ptt"
#endif

/* 系統名(選單用)，建議剛好 4 個字元。 詳見 sample/pttbbs.conf */
#ifndef BBSMNAME2
#define BBSMNAME2       "Ｐtt"
#endif

/* 錢幣名，建議剛好 3 個字元。 詳見 sample/pttbbs.conf */
#ifndef MONEYNAME
#define MONEYNAME       BBSMNAME "幣"
#endif

/* AID 顯示的站台名稱。 若 IP 太長請另行定義。 */
#ifndef AID_HOSTNAME
#define AID_HOSTNAME    MYHOSTNAME
#endif

/////////////////////////////////////////////////////////////////////////////
// Themes 主題配色

#ifndef TITLE_COLOR 
#define TITLE_COLOR             ANSI_COLOR(0;1;37;46)   /* 主畫面上方標題列 */
#endif

#ifndef HLP_CATEGORY_COLOR
#define HLP_CATEGORY_COLOR      ANSI_COLOR(0;1;32)  /* 說明表格內分類項 */
#endif

#ifndef HLP_DESCRIPTION_COLOR
#define HLP_DESCRIPTION_COLOR   ANSI_COLOR(0)       /* 說明表格內說明項 */
#endif

#ifndef HLP_KEYLIST_COLOR
#define HLP_KEYLIST_COLOR       ANSI_COLOR(0;1;36)  /* 說明表格內按鍵項 */
#endif

/////////////////////////////////////////////////////////////////////////////
// OS Settings 作業系統相關設定

#ifndef BBSUSER
#define BBSUSER "bbs"
#endif

#ifndef BBSUID
#define BBSUID (9999)
#endif

#ifndef BBSGID
#define BBSGID (99)
#endif

#ifndef MAXPATHLEN
#define MAXPATHLEN (256)
#endif

#ifndef PATHLEN
#define PATHLEN (256)
#endif

#ifndef MAX_MAN_DEPTH
#define MAX_MAN_DEPTH (12)
#endif

#ifndef MAX_MAN_PASTE_DEPTH
#define MAX_MAN_PASTE_DEPTH (13)
#endif

#ifndef BRCSTORE_DIR
#define BRCSTORE_DIR "brcstore"
#endif

#ifndef DEFAULT_FOLDER_CREATE_PERM
#define DEFAULT_FOLDER_CREATE_PERM (0755)
#endif

#ifndef DEFAULT_FILE_CREATE_PERM
#define DEFAULT_FILE_CREATE_PERM (0644)
#endif

#ifndef SHM_KEY
#define SHM_KEY         1228
#endif

#ifndef SHM_NAME
#define SHM_NAME        "/bbs_" BBSMNAME
#endif

#ifndef PASSWDSEM_KEY
#define PASSWDSEM_KEY   2010    /* semaphore key */
#endif

#ifndef SYSLOG_FACILITY
#define SYSLOG_FACILITY   LOG_LOCAL0
#endif

#ifndef MEM_CHECK
#define MEM_CHECK 0x98761234
#endif

#ifndef RELAY_SERVER_IP                     /* 寄站外信的 mail server */
#define RELAY_SERVER_IP    "127.0.0.1"
#endif

#ifndef XCHATD_ADDR
#define XCHATD_ADDR     ":3838"
#endif

/////////////////////////////////////////////////////////////////////////////
// Default Board Names 預設看板名稱

#ifndef BN_BUGREPORT
#define BN_BUGREPORT "SYSOP"
#endif

#ifndef BN_SYSOP
#define BN_SYSOP "SYSOP"
#endif

#ifndef BN_ID_PROBLEM
#define BN_ID_PROBLEM "SYSOP"
#endif

#ifndef BN_LAW
#define BN_LAW  BBSMNAME "Law"
#endif

#ifndef BN_NEWBIE
#define BN_NEWBIE BBSMNAME "Newhand"
#endif

#ifndef BN_TEST
#define BN_TEST "Test"
#endif

#ifndef BN_NOTE
#define BN_NOTE "Note"
#endif

#ifndef BN_SECURITY
#define BN_SECURITY "Security"
#endif

#ifndef BN_RECORD
#define BN_RECORD "Record"
#endif

#ifndef BN_DELETED
#define BN_DELETED "deleted"
#endif

#ifndef BN_JUNK
#define BN_JUNK "junk"
#endif 

/* The group for boards that lost theirs; see util/checkgroups. */
#ifndef BN_LOSTGROUP
#define BN_LOSTGROUP "ZLostGroup"
#endif

#ifndef BN_POLICELOG
#define BN_POLICELOG    "PoliceLog"
#endif

#ifndef BN_UNANONYMOUS
#define BN_UNANONYMOUS "UnAnonymous"
#endif

#ifndef BN_NEWIDPOST
#define BN_NEWIDPOST "NEWIDPOST"
#endif

#ifndef BN_ALLPOST
#define BN_ALLPOST "ALLPOST"
#endif

#ifndef BN_ALLHIDPOST
#define BN_ALLHIDPOST "ALLHIDPOST"
#endif

/////////////////////////////////////////////////////////////////////////////
// Performance Parameters 效能參數

#ifndef MAX_USERS                        /* 最高註冊人數 */
#define MAX_USERS         (150000)
#endif

#ifndef MAX_ACTIVE
#define MAX_ACTIVE        (1024)         /* 最多同時上站人數 */
#endif

#ifndef USHM_SIZE
#define USHM_SIZE         ((MAX_ACTIVE) * 41 / 40)
#endif

#ifndef MAX_CPULOAD
#define MAX_CPULOAD       (70)           /* CPU 最高load */
#endif

#ifndef DEBUGSLEEP_SECONDS
#define DEBUGSLEEP_SECONDS (3600)        /* debug 等待時間 */
#endif

#ifndef MAX_BOARD
#define MAX_BOARD         (8192)         /* 最大開板個數 */
#endif

#ifndef HASH_BITS
#define HASH_BITS         (16)           /* userid->uid hashing bits */
#endif

#ifndef USERLIST_SNAPSHOT_EXPIRE_SECS
#define USERLIST_SNAPSHOT_EXPIRE_SECS (10)       /* seconds before userlist snapshot is refreshed */
#endif

#ifndef OVERLOADBLOCKFDS
#define OVERLOADBLOCKFDS  (0)            /* 超載後會保留這麼多個 fd */
#endif

#ifndef MAX_FRIEND
#define MAX_FRIEND        (256)          /* 載入 cache 之最多朋友數目 */
#endif

#ifndef MAX_REJECT
#define MAX_REJECT        (32)           /* 載入 cache 之最多壞人數目 */
#endif


#ifndef MAX_MSGS
#define MAX_MSGS          (10)           /* 水球(熱訊)忍耐上限 */
#endif

#ifndef MAX_ADBANNER
#define MAX_ADBANNER      (500)          /* 最多動態看板數 */
#endif

#ifndef MAX_SWAPUSED
#define MAX_SWAPUSED      (0.7)          /* SWAP最高使用率 */
#endif

#ifndef MAX_HOTBOARDS
#define MAX_HOTBOARDS     (128)          /* 熱門看板最大數量 */
#endif

#ifndef MAX_TERM_COLS
#define MAX_TERM_COLS       200
#endif

#ifndef MIN_TERM_COLS
#define MIN_TERM_COLS       20
#endif

// Warning: MAX_TERM_ROWS will be used in `term.c` for macro expansion, so this
// must be a pure digit without ().
#ifndef MAX_TERM_ROWS
#define MAX_TERM_ROWS       150
#endif

#ifndef MIN_TERM_ROWS
#define MIN_TERM_ROWS       24
#endif

#ifndef DEFAULT_TERM_COLS
#define DEFAULT_TERM_COLS   80
#endif

#ifndef DEFAULT_TERM_ROWS
#define DEFAULT_TERM_ROWS   24
#endif

#define VALID_TERM_COLS(x)  MAX(MIN_TERM_COLS, MIN(MAX_TERM_COLS, (x)))
#define VALID_TERM_ROWS(x)  MAX(MIN_TERM_ROWS, MIN(MAX_TERM_ROWS, (x)))

/////////////////////////////////////////////////////////////////////////////
// More system messages 系統訊息

#ifndef RECYCLE_BIN_NAME
#define RECYCLE_BIN_NAME "資源回收筒" // "垃圾桶"
#endif

#ifndef RECYCLE_BIN_OWNER
#define RECYCLE_BIN_OWNER "[" RECYCLE_BIN_NAME "]"
#endif

#ifndef TIME_CAPSULE_NAME
#define TIME_CAPSULE_NAME "Magical Index" // "Time Capsule"
#endif

/////////////////////////////////////////////////////////////////////////////
// Site settings 站台功能設定

#ifndef MAX_POST_MONEY                      /* 發表文章稿費的上限 */
#define MAX_POST_MONEY          (100)
#endif

#ifndef VALID_POST_MONEY                    /* 稿費的合理值(歷史值)上限 */
#define VALID_POST_MONEY        MAX_POST_MONEY
#endif

#ifndef ENTROPY_RATIO
#define ENTROPY_RATIO           (0.1f)
#endif

#ifndef ENTROPY_MIN_THRESH
#define ENTROPY_MIN_THRESH      (5)
#endif

#ifndef ENTROPY_MAX
#define ENTROPY_MAX             (MAX_POST_MONEY/ENTROPY_RATIO)
#endif

#ifndef POST_CAP_MIN
#define POST_CAP_MIN            (1)
#endif

#ifndef MAX_GUEST_LIFE                      /* 最長未認證使用者保留時間(秒) */
#define MAX_GUEST_LIFE          (3 * 24 * 60 * 60)
#endif

#ifndef MAX_EDIT_LINE
#define MAX_EDIT_LINE           (2048)      /* 文章最長編輯長度 */
#endif 

#ifndef MAX_EDIT_LINE_LARGE                 // 大檔最長編輯長度
#define MAX_EDIT_LINE_LARGE     (32000)
#endif

#ifndef MAX_LIFE                            /* 最長使用者保留時間(秒) */
#define MAX_LIFE                (120 * 24 * 60 * 60)
#endif

/* 新帳號註冊滿幾天才能開始認證 (0: 不限制) */
#ifndef REGISTER_MIN_ACCOUNT_DAYS
#define REGISTER_MIN_ACCOUNT_DAYS (0)
#endif

/* 手機認證碼有效時間 (秒) 與重新認證的冷卻天數 */
#ifndef SMS_CODE_VALID_SECS
#define SMS_CODE_VALID_SECS (15 * 60)
#endif
#ifndef SMS_COOLDOWN_DAYS
#define SMS_COOLDOWN_DAYS (3)
#endif

/* 停權通知中請使用者查詢的看板 */
#ifndef STR_BAN_NOTICE_BOARDS
#define STR_BAN_NOTICE_BOARDS "ViolateLaw"
#endif

/* mbbsd 的 listen backlog */
#ifndef SOCKET_QLEN
#define SOCKET_QLEN 4
#endif

/* 寄信需要帳號滿幾天 (CONFIG_VIOLATELAW_NOMAIL: 禁止違規 (PERM_VIOLATELAW) 的帳號寄信) */
#ifndef MAIL_MIN_ACCOUNT_DAYS
#define MAIL_MIN_ACCOUNT_DAYS (0)
#endif

/* 稿酬至少多少才計入每日發文數 */
#ifndef DAILY_POST_MIN_MONEY
#define DAILY_POST_MIN_MONEY (0)
#endif

/* 從使用者名單丟水球後暫停幾秒 */
#ifndef USERLIST_WRITE_DELAY
#define USERLIST_WRITE_DELAY (0)
#endif

#ifndef KEEP_DAYS_REGGED
#define KEEP_DAYS_REGGED        (120)       /* 已註冊使用者保留多久 */
#endif

#ifndef KEEP_DAYS_UNREGGED
#define KEEP_DAYS_UNREGGED      (15)        /* 未註冊使用者保留多久 */
#endif

#ifndef MAX_FROM
#define MAX_FROM                (300)       /* 最多故鄉數 */
#endif

#ifndef THREAD_SEARCH_RANGE
#define THREAD_SEARCH_RANGE     (500)       /* 系列文章搜尋上限 */
#endif


#ifndef FORCE_PROCESS_REGISTER_FORM
#define FORCE_PROCESS_REGISTER_FORM     (0)
#endif

#ifndef HBFLexpire
#define HBFLexpire        (432000)      /* 5 days */
#endif

#ifndef MAX_EXKEEPMAIL
#define MAX_EXKEEPMAIL    (1000)        /* 最多信箱加大多少封 */
#endif

#ifndef ADD_EXMAILBOX
#define ADD_EXMAILBOX     0             /* 贈送信箱 */
#endif


#ifndef BADPOST_CLEAR_DURATION
#define BADPOST_CLEAR_DURATION  (180)   // 消劣文時間限制
#endif

#ifndef BADPOST_MIN_CLEAR_DURATION
#define BADPOST_MIN_CLEAR_DURATION (3)  // 劣文首消時間限制
#endif

#ifndef MAX_CROSSNUM
#define MAX_CROSSNUM      (9)           /* 最多crosspost次數 */
#endif

/* (deprecated) more.c 中文章頁數上限(lines/22), +4 for safe */
#ifndef MAX_PAGES
#define MAX_PAGES         (MAX_EDIT_LINE / 22 + 4)
#endif

#ifndef MAX_ADBANNER_SECTION
#define MAX_ADBANNER_SECTION (10)       /* 最多動態看板類別 */
#endif

#ifndef MAX_ADBANNER_HEIGHT
#define MAX_ADBANNER_HEIGHT  (11)       /* 最大動態看板內容高度 */
#endif

#ifndef MAX_QUERYLINES
#define MAX_QUERYLINES    (16)          /* 顯示 Query/Plan 訊息最大行數 */
#endif

#ifndef MAX_LOGIN_INFO
#define MAX_LOGIN_INFO    (128)         /* 最多上線通知人數 */
#endif

#ifndef MAX_POST_INFO
#define MAX_POST_INFO     (32)          /* 最多新文章通知人數 */
#endif

#ifndef MAX_NAMELIST
#define MAX_NAMELIST      (128)         /* 最多其他特別名單人數 */
#endif

#ifndef MAX_NOTE
#define MAX_NOTE          (20)          /* 最多保留幾篇留言？ */
#endif

#ifndef MAX_SIGLINES
#define MAX_SIGLINES      (6)           /* 簽名檔引入最大行數 */
#endif

#ifndef MAX_REVIEW
#define MAX_REVIEW        (7)           /* 最多水球回顧 */
#endif

#ifndef NUMVIEWFILE
#define NUMVIEWFILE       (14)          /* 進站畫面最多數 */
#endif

#ifndef LOGINATTEMPTS
#define LOGINATTEMPTS     (3)           /* 最大進站失誤次數 */
#endif

#ifndef MAX_KEEPMAIL
#define MAX_KEEPMAIL            (200)   /* 一般 user 最多保留幾封 MAIL？ */
#endif

/* 信件數超過上限（MAX_KEEPMAIL 等，見 get_max_keepmail）時：
 *   超過上限                     提示整理（MAILBOX_LIMIT_WARN）
 *   超過 MAILBOX_TIDY_FACTOR 倍  登入後必須先整理（MAILBOX_LIMIT_TIDY）
 *   超過 MAILBOX_RECV_FACTOR 倍  別人無法寄信給他（MAILBOX_LIMIT_RECV）
 * admin 只會被提示。 */
#ifndef MAILBOX_TIDY_FACTOR
#define MAILBOX_TIDY_FACTOR     (40)
#endif

#ifndef MAILBOX_RECV_FACTOR
#define MAILBOX_RECV_FACTOR     (50)
#endif

#ifndef BADCIDCHARS
#define BADCIDCHARS     " *"            /* Chat Room 中禁用於 nick 的字元 */
#endif

#ifndef MAX_ROOM
#define MAX_ROOM        (16)            /* 聊天室最多有幾間包廂？ */
#endif

#ifndef MAXTAGS
#define MAXTAGS         (255)           /* t(tag) 的最大數量 */
#endif

#ifndef WRAPMARGIN
#define WRAPMARGIN      (511)           /* 編輯器 wrap 長度 */
#endif

#ifndef PW_PLAIN_MIN
#define PW_PLAIN_MIN    (4)             /* 密碼最小長度 */
#endif

#define FROMHOST    fromhost

/////////////////////////////////////////////////////////////////////////////
// Logging 記錄設定

#ifndef LOG_CONF_INTERNETMAIL   // 記錄 internet outgoing mail
#define LOG_CONF_INTERNETMAIL   (0)
#endif
#ifndef LOG_CONF_PUSH           // 記錄推文
#define LOG_CONF_PUSH           (0)
#endif
#ifndef LOG_CONF_EDIT_CALENDAR  // 記錄編輯行事曆
#define LOG_CONF_EDIT_CALENDAR  (0)
#endif
#ifndef LOG_CONF_CROSSPOST      // 記錄轉錄
#define LOG_CONF_CROSSPOST      (0)
#endif
#ifndef LOG_CONF_BAD_REG_CODE   // 記錄打錯的註冊碼
#define LOG_CONF_BAD_REG_CODE   (0)
#endif
#ifndef LOG_CONF_VALIDATE_REG   // 記錄審核註冊單
#define LOG_CONF_VALIDATE_REG   (0)
#endif
#ifndef LOG_CONF_BADLOGIN_HISTORY // 另記一份使用者無法清除的登入失敗記錄
#define LOG_CONF_BADLOGIN_HISTORY (0)
#endif
#ifndef LOG_CONF_MASS_DELETE    // 記錄大量刪除檔案
#define LOG_CONF_MASS_DELETE    (0)
#endif

/////////////////////////////////////////////////////////////////////////////
// Default Configurations 預設參數

// 正向 CONFIG_* (預設開啟)。若在 pttbbs.conf 定義舊式 NO_XXX，則對應的 CONFIG_* 為 0。
#if !defined(NO_LOGINASNEW) && !defined(CONFIG_LOGINASNEW)
#define CONFIG_LOGINASNEW 1           /* 採用上站申請帳號制度 */
#endif
#if IS_ENABLED(CONFIG_LOGINASNEW)
#define LOGINASNEW 1                  /* legacy compat */
#endif

#if !defined(NO_INTERNET_EMAIL) && !defined(CONFIG_INTERNET_EMAIL)
#define CONFIG_INTERNET_EMAIL 1       /* 支援 InterNet Email 功能(含 Forward) */
#endif
#if IS_ENABLED(CONFIG_INTERNET_EMAIL)
#define INTERNET_EMAIL 1              /* legacy compat */
#endif

#if !defined(NO_SHOWUID) && !defined(CONFIG_SHOWUID)
#define CONFIG_SHOWUID 1              /* 站長可看見使用者 UID */
#endif
#if IS_ENABLED(CONFIG_SHOWUID)
#define SHOWUID 1                     /* legacy compat */
#endif

#if !defined(NO_SHOWBOARD) && !defined(CONFIG_SHOWBOARD)
#define CONFIG_SHOWBOARD 1            /* 站長可看見使用者看板 */
#endif
#if IS_ENABLED(CONFIG_SHOWBOARD)
#define SHOWBOARD 1                   /* legacy compat */
#endif

#if !defined(NO_SHOWPID) && !defined(CONFIG_SHOWPID)
#define CONFIG_SHOWPID 1              /* 站長可看見使用者 PID */
#endif
#if IS_ENABLED(CONFIG_SHOWPID)
#define SHOWPID 1                     /* legacy compat */
#endif

#if !defined(NO_HAVE_ANONYMOUS) && !defined(CONFIG_ANONYMOUS)
#define CONFIG_ANONYMOUS 1            /* 提供 Anonymous 板 */
#endif
#if IS_ENABLED(CONFIG_ANONYMOUS)
#define HAVE_ANONYMOUS 1              /* legacy compat */
#endif

#if !defined(NO_HAVE_ORIGIN) && !defined(CONFIG_ORIGIN)
#define CONFIG_ORIGIN 1               /* 顯示 author 來自何處 */
#endif
#if IS_ENABLED(CONFIG_ORIGIN)
#define HAVE_ORIGIN 1                 /* legacy compat */
#endif

#ifndef SITE_MAIL_FACTOR
#define SITE_MAIL_FACTOR (1.0)
#endif

#if !defined(NO_REJECT_FLOOD_POST) && !defined(CONFIG_REJECT_FLOOD_POST)
#define CONFIG_REJECT_FLOOD_POST 1    /* 防止BlahBlah式灌水 */
#endif
#if IS_ENABLED(CONFIG_REJECT_FLOOD_POST)
#define REJECT_FLOOD_POST 1           /* legacy compat */
#endif

// 其他預設開啟之功能，若定義了 NO_XXX 則不定義 CONFIG_XXX (即 false)
#if defined(CONFIG_GAMBLE) && !defined(CONFIG_LOTTERY)
#define CONFIG_LOTTERY CONFIG_GAMBLE  /* legacy compat */
#endif
#if !defined(NO_LOTTERY) && !defined(NO_GAMBLE) && !defined(CONFIG_LOTTERY)
#define CONFIG_LOTTERY 1
#endif
#if !defined(CONFIG_GAMBLE)
#define CONFIG_GAMBLE CONFIG_LOTTERY  /* legacy compat */
#endif

#if !defined(NO_INSCREEN) && !defined(CONFIG_INSCREEN)
#define CONFIG_INSCREEN 1
#endif

#if !defined(NO_CHECK_AMBIGUOUS_USERID) && !defined(CONFIG_CHECK_AMBIGUOUS_USERID)
#define CONFIG_CHECK_AMBIGUOUS_USERID 1
#endif

#if !defined(NO_ADJUST_CPU_LIMITS) && !defined(CONFIG_ADJUST_CPU_LIMITS)
#define CONFIG_ADJUST_CPU_LIMITS 1
#endif

/* Random waits at login (NO_LOGIN_WAIT: test sites, to log in at once) */
#if !defined(NO_LOGIN_WAIT) && !defined(CONFIG_LOGIN_WAIT)
#define CONFIG_LOGIN_WAIT 1
#endif

/* A second's wait after saving in the editor, against floods (NO_SAVE_WAIT:
 * test sites) */
#if !defined(NO_SAVE_WAIT) && !defined(CONFIG_SAVE_WAIT)
#define CONFIG_SAVE_WAIT 1
#endif

#if !defined(NO_CONST_CUSER) && !defined(CONFIG_CONST_CUSER)
#define CONFIG_CONST_CUSER 1
#endif

// #define  HAVE_INFO               /* 顯示程式版本說明 */
// #define  HAVE_LICENSE            /* 顯示 GNU 版權畫面 */
// #define  HAVE_REPORT             /* (轉信)系統追蹤報告 */

#define SHOW_IDLE_TIME          /* 顯示閒置時間 */

#if defined(EDITPOST_SMARTMERGE) && !defined(CONFIG_EDITPOST_SMARTMERGE)
#define CONFIG_EDITPOST_SMARTMERGE 1
#endif
#if defined(MULTI_WELCOME_LOGIN) && !defined(CONFIG_MULTI_WELCOME_LOGIN)
#define CONFIG_MULTI_WELCOME_LOGIN 1
#endif
#if defined(DYMAX_ACTIVE) && !defined(CONFIG_DYMAX_ACTIVE)
#define CONFIG_DYMAX_ACTIVE 1
#endif
#if defined(DEBUGSLEEP) && !defined(CONFIG_DEBUGSLEEP)
#define CONFIG_DEBUGSLEEP 1
#endif
#if defined(DEBUG_FWDADDRERR) && !defined(CONFIG_DEBUG_FWDADDRERR)
#define CONFIG_DEBUG_FWDADDRERR 1
#endif
#if defined(CRITICAL_MEMORY) && !defined(CONFIG_CRITICAL_MEMORY)
#define CONFIG_CRITICAL_MEMORY 1
#endif
#if defined(COLORDATE) && !defined(CONFIG_COLORDATE)
#define CONFIG_COLORDATE 1
#endif
#if defined(SAFE_ARTICLE_DELETE) || defined(CONFIG_SAFE_ARTICLE_DELETE)
#error "CONFIG_SAFE_ARTICLE_DELETE is gone: SAFE_ARTICLE_DELETE_NUSER alone decides (0: always keep a record); remove it from pttbbs.conf"
#endif
#ifndef CONFIG_LIVE_ALLPOST
# ifdef USE_LIVE_ALLPOST
#  define CONFIG_LIVE_ALLPOST 1
# else
#  define CONFIG_LIVE_ALLPOST 0
# endif
#endif
#ifndef CONFIG_ASSESS
# ifdef ASSESS
#  define CONFIG_ASSESS 1
# else
#  define CONFIG_ASSESS 0
# endif
#endif
#if defined(OLDRECOMMEND) || defined(CONFIG_OLD_RECOMMEND)
#error "OLDRECOMMEND / CONFIG_OLD_RECOMMEND was removed: drop it from pttbbs.conf"
#endif
#if defined(GUESTRECOMMEND) && !defined(CONFIG_GUESTRECOMMEND)
#define CONFIG_GUESTRECOMMEND 1
#endif
#if defined(FROMD) && !defined(CONFIG_FROMD)
#define CONFIG_FROMD 1
#endif
#if defined(REQUIRE_VERIFY_EMAIL_AT_REGISTER) && !defined(CONFIG_REQUIRE_VERIFY_EMAIL_AT_REGISTER)
#define CONFIG_REQUIRE_VERIFY_EMAIL_AT_REGISTER 1
#endif
#if defined(USEREC_EMAIL_IS_CONTACT) && !defined(CONFIG_USEREC_EMAIL_IS_CONTACT)
#define CONFIG_USEREC_EMAIL_IS_CONTACT 1
#endif
#if defined(ALLOW_REGISTER_WITH_ONLY_CONTACT_EMAIL) && !defined(CONFIG_ALLOW_REGISTER_WITH_ONLY_CONTACT_EMAIL)
#define CONFIG_ALLOW_REGISTER_WITH_ONLY_CONTACT_EMAIL 1
#endif
#if defined(REQUIRE_CONTACT_EMAIL_TO_CHANGE_PASSWORD) && !defined(CONFIG_REQUIRE_CONTACT_EMAIL_TO_CHANGE_PASSWORD)
#define CONFIG_REQUIRE_CONTACT_EMAIL_TO_CHANGE_PASSWORD 1
#endif
#if defined(USE_BRC_STORE) && !defined(CONFIG_BRC_STORE)
#define CONFIG_BRC_STORE 1
#endif
#ifndef CONFIG_ENTROPY_SVC
#define CONFIG_ENTROPY_SVC 0
#endif
#ifndef CONFIG_ACTIVITY_SVC
#define CONFIG_ACTIVITY_SVC 0
#endif
#ifndef CONFIG_CONTENT_SVC
#define CONFIG_CONTENT_SVC 0
#endif
#ifndef CONFIG_UQUERY_SVC
#define CONFIG_UQUERY_SVC 0
#endif
/* CONFIG_POLL_SVC: new board polls are kept by poll.svc (service/poll),
 * which runs util/pollreport to post their reports. Polls opened before
 * stay in the files of the boards until they close. Off by default. */
#ifndef CONFIG_POLL_SVC
#define CONFIG_POLL_SVC 0
#endif
/* CONFIG_EDITOR_DBCS_RAW_MODE: ESC-r in the editor edits bytes rather
 * than DBCS characters (how dual-color characters are typed). On by
 * default. */
#ifndef CONFIG_EDITOR_DBCS_RAW_MODE
#define CONFIG_EDITOR_DBCS_RAW_MODE 1
#endif
/* is_new_account(): accounts logged in on fewer days than this */
#ifndef NEW_ACCOUNT_LOGINDAYS
#define NEW_ACCOUNT_LOGINDAYS (30)
#endif

/* GUEST_URL: if defined, logins as STR_GUEST are redirected to this URL. */
#ifdef GUEST_URL
#define CONFIG_GUEST_URL 1
#else
#define CONFIG_GUEST_URL 0
#define GUEST_URL ""
#endif

/* CONFIG_MAILBOX: mailbox.svc keeps the mailboxes, and their files (home/<c>/
 * <id>/.DIR, M.*) are its cache, which it alone writes: mails change
 * through BoF (bof_*_private_message()). Import first with mailbox.ctl
 * import-all. Off by default; always on with CONFIG_NEST, which moves
 * everything to the services (a site may turn this on first). */
#if IS_ENABLED(CONFIG_NEST)
#undef CONFIG_MAILBOX
#define CONFIG_MAILBOX 1
#endif

/* CONFIG_READMARK: readmark.svc keeps the read marks of BoF
 * (bof/readmarks.c), which mbbsd uses (mbbsd/readmarks.c) instead of the
 * read records of mbbsd/brc.c (.brc3, BRCSTORE). Convert first with
 * readmark.ctl import-brc3. Off by default. Only the sessions whose
 * usernum % 100 is below the SHM variable readmark_percent use it (shmctl
 * setglobal readmark_percent <0-100>), READMARK_PERCENT when SHM is made. */
#ifndef READMARK_PERCENT
#define READMARK_PERCENT 100
#endif

/* CONFIG_READMARK_TEST: the sessions on the read records of brc.c also ask
 * readmark.svc what they would with the read marks, dropping the answers,
 * and merge the boards they entered into it at the end: readmark.svc gets
 * the load (and up to date marks) before people use it. */

/* CONFIG_NEST: nest.svc keeps the posts, comments and votes, and the
 * files of the boards are its cache: BoF uses its backend
 * (bof_community_nest) unless pttbbs.conf names another. Everything goes
 * through BoF, which tells nest.svc of the board headers it writes (.BRD).
 * Off by default: the files are all there is. */
#ifdef CONFIG_NEST_SVC
#error "CONFIG_NEST_SVC is now CONFIG_NEST: rename it in pttbbs.conf"
#endif
#ifdef BOF_DEFAULT_STORAGE
#error "BOF_DEFAULT_STORAGE is now BOF_DEFAULT_COMMUNITY (bof_community_*): rename it in pttbbs.conf"
#endif
#if IS_ENABLED(CONFIG_NEST) && !defined(BOF_DEFAULT_COMMUNITY)
#define BOF_DEFAULT_COMMUNITY bof_community_nest
#endif

/* CONFIG_RATING is always on with CONFIG_NEST: nest.svc keeps votes
 * apart from comments (Lemmy's CreatePostLike), so a comment only comments
 * and posts are rated with '%' on boards that rate posts (BRD_SCORE); the
 * others list the number of comments. */
#if IS_ENABLED(CONFIG_NEST)
#undef CONFIG_RATING
#define CONFIG_RATING 1
#endif

/* CONFIG_COMMENT_EDIT is always on with CONFIG_NEST too: nest.svc keeps
 * each comment (a floor of several lines) with its revisions, so people
 * edit or delete their own comments ('E' on a post), as Lemmy's EditComment
 * and DeleteComment; a board may still forbid it. */
#if IS_ENABLED(CONFIG_NEST)
#undef CONFIG_COMMENT_EDIT
#define CONFIG_COMMENT_EDIT 1
#endif

/* CONFIG_COMMENT_MODERATION is always on with CONFIG_NEST as well: the
 * moderators remove comments one by one (Ctrl-E, V), as Lemmy's
 * RemoveComment, which nest.svc keeps (with the reason, and their history),
 * also where people may not edit or delete their own (BRD_COMMENT_READONLY). */
#if IS_ENABLED(CONFIG_NEST)
#undef CONFIG_COMMENT_MODERATION
#define CONFIG_COMMENT_MODERATION 1
#endif

/* What the UI calls a comment: with CONFIG_RATING it no longer votes. */
#if IS_ENABLED(CONFIG_RATING)
#define COMMENT_STR "留言"
#else
#define COMMENT_STR "推文"
#endif

#ifdef BN_ONLY_OP_CAN_ADD_COMMENT
#error "BN_ONLY_OP_CAN_ADD_COMMENT is gone: close the board to comments instead"
#endif

/* BOF_DEFAULT_COMMUNITY: the backend of the communities (boards) of BoF
 * when none is set: the files backend unless pttbbs.conf (or CONFIG_NEST above) names
 * another. */
#ifndef BOF_DEFAULT_COMMUNITY
#define BOF_DEFAULT_COMMUNITY bof_community_files
#define BOF_DEFAULT_COMMUNITY_IS_FILES 1
#endif

/* BOF_FILES_ARE_CACHE: 1 when the files of the boards (.DIR, articles) are
 * only the cache of another backend (nest.svc), so nothing but BoF may
 * write them: tools that rebuild or prune them refuse, or go through BoF.
 * A pttbbs.conf that names bof_community_files itself should also define
 * BOF_DEFAULT_COMMUNITY_IS_FILES. */
#ifdef BOF_DEFAULT_COMMUNITY_IS_FILES
#define BOF_FILES_ARE_CACHE 0
#else
#define BOF_FILES_ARE_CACHE 1
#endif

/* USE_COMMENTD keeps a copy of each comment in commentd, which is never
 * told of edits, deletes or removes of comments. nest.svc keeps the
 * comments itself (with where they came from, and their history), so the
 * two do not go together. */
#if IS_ENABLED(CONFIG_NEST) && defined(USE_COMMENTD)
#error "USE_COMMENTD does not work with CONFIG_NEST (nest.svc keeps the comments); undefine it in pttbbs.conf"
#endif

#if defined(DEBUG) && !defined(CONFIG_DEBUG)
#define CONFIG_DEBUG 1
#endif

#ifdef __cplusplus
#ifndef _Static_assert
#define _Static_assert static_assert
#endif
#endif

#endif // INCLUDE_CONFIG_H
