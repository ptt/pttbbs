#ifndef INCLUDE_STRUCT_H
#define INCLUDE_STRUCT_H

#include <netinet/in.h>
#include <stdio.h>
#include <pthread.h>
#include "config.h"	// various sizes in SHM
#include "statistic.h"	// for MAX_STATS
#include "cmsys.h"      // for time4_t
#include "common.h"
#include "thread_safety_analysis.h"

// warning: because some other places is using #IDLEN to convert as string,
// so don't quote it - otherwise those code will fail.
#define IDLEN	     12     /* Length of bid/uid */
#define BRDNAME_SIZE (IDLEN + 1)
#define IPV4LEN	    (15)    /* a.b.c.d form */

// GCC pragma to prevent paddings
#define PACKSTRUCT	__attribute__ ((packed))

#define PW_PLAIN_LEN    72        /* Length of valid input password length (without NUL), based on bcrypt */
#define PW_PLAIN_SIZE   (PW_PLAIN_LEN+1) /* Size of valid input password length (incl NUL) */
#define PW_FHASH_SIZE   14        /* Size of fcrypt password hash (13+NUL) */
#define PW_BHASH_SIZE   64        /* Size of long password hash (bcrypt=60+NUL=61 for now, pad to 64) */
#define TFA_INPUT_LEN   8         /* 6-digits TOTP or 8-digits recovery codes */

#define REGLEN     38             /* Length of registration data */
#define EMAILSZ    50             /* Size of email field */

#define PASSWD_VERSION	4194

typedef struct userec_t {
    uint32_t	version;	/* version number of this structure, we
    				 * use revision number of project to denote.*/

    char	userid[IDLEN+1];/* 使用者ID */
    char	realname[20];	/* 真實姓名 */
    char	nickname[24];	/* 暱稱 */
    char	pw_fhash[PW_FHASH_SIZE]; /* fcrypt (DES) 密碼雜湊 */
    char	pad_1;

    uint32_t    uflag;		/* 習慣, see uflags.h */
    uint32_t    _unused1;	/* 從前放習慣2, 使用前請先清0 */
    uint32_t    userlevel;	/* 權限 */
    uint32_t    numlogindays;	/* 上線資歷 (每日最多+1的登入次數) */
    uint32_t    numposts;	/* 文章篇數 */
    time4_t	firstlogin;	/* 註冊時間 */
    time4_t	lastlogin;	/* 最近上站時間(包含隱身) */
    char	lasthost[IPV4LEN+1];/* 上次上站來源 */
    int32_t     money;		/* Ptt幣 */
    char	_unused[4];

    char	email[EMAILSZ]; /* Email */
    char	address[50];	/* 住址 */
    char	justify[REGLEN+1];/* 審核資料 */
    uint8_t     _unused_birth[3]; /* 生日 月日年 */
    uint8_t     over_18;        /* 是否已滿18歲 */
    uint8_t	deprecated_wmsg_ui_type;	/* 呼叫器界面類別,移入 UF_CHAT_OFO */
    uint8_t	wmsg;		/* 呼叫器狀態 */
    uint8_t	invisible;	/* 隱形狀態 */
    uint8_t	u_2fa;		/* 雙重驗證 2FA */
    uint8_t	comment_theme;	/* 留言色彩主題 */
    uint32_t    exmailbox;	/* 購買信箱數 */

    char	_unused5[4];
    char	career[40];	/* 學歷職業 */
    char	pw_bhash[PW_BHASH_SIZE]; /* bcrypt 長密碼雜湊 */
    char	chkpad1[4];
    uint32_t    role;           /* Role-specific permissions */
    time4_t	lastseen;	/* 最近上站時間(隱身不計) */
    time4_t     timesetangel;   /* 上次得到天使時間 */
    time4_t	timeplayangel;	/* 上次與天使互動時間 (by day) */

    time4_t	deprecated_lastsong;	/* 上次點歌時間 */
    uint32_t	loginview;	/* 進站畫面 */
    uint8_t	_unused8;	// was: channel
    uint8_t	pad_2;

    uint16_t	vl_count;	/* 違法記錄 ViolateLaw counter */
    uint16_t	five_win;	/* 五子棋戰績 勝 */
    uint16_t	five_lose;	/* 五子棋戰績 敗 */
    uint16_t	five_tie;	/* 五子棋戰績 和 */
    uint16_t	chc_win;	/* 象棋戰績 勝 */
    uint16_t	chc_lose;	/* 象棋戰績 敗 */
    uint16_t	chc_tie;	/* 象棋戰績 和 */
    uint16_t    _unused_conn6_win;      /* 六子棋戰績 勝 */
    uint16_t    _unused_conn6_lose;     /* 六子棋戰績 敗 */
    uint16_t    _unused_conn6_tie;      /* 六子棋戰績 和 */
    char	_unused_mind[2];/* 舊心情 */
    uint16_t	_unused_go_win;		/* 圍棋戰績 勝 */
    uint16_t	_unused_go_lose;	/* 圍棋戰績 敗 */
    uint16_t	_unused_go_tie;		/* 圍棋戰績 和 */
    uint16_t    _unused_dark_win;       /* 暗棋戰績 勝 */
    uint16_t    _unused_dark_lose;      /* 暗棋戰績 敗 */
    uint8_t     ua_version;     /* Applicable user agreement version */

    uint8_t	signature;	/* 慣用簽名檔 */
    uint8_t	_unused10;	/* 從前放好文章數, 使用前請先清0 */
    uint8_t	badpost;	/* 評價為壞文章數 */
    uint16_t    _unused_dark_tie;       /* 暗棋戰績 和 */
    char	myangel[IDLEN+1];/* 我的小天使 */
    char	pad_3;

    uint16_t	chess_elo_rating;/* 象棋等級分 */
    uint32_t    deprecated_withme;	 	 /* 我想找人下棋，聊天.... */
    time4_t	timeremovebadpost;/* 上次刪除劣文時間 */
    time4_t	timeviolatelaw;  /* 被開罰單時間 */
    time4_t	deprecated_last_mail_time;  /* 上次寄信時間 */
    uint32_t	deprecated_daily_mail_count;/* 當日寄信數量 */

    char	pad_tail[20];
} PACKSTRUCT userec_t;

#if IS_ENABLED(CONFIG_CONST_CUSER)
// const userec_t  cuser;
# define cuser_ref   ((const userec_t*)&pwcuser)
# define cuser	    (*cuser_ref)
#else
# define cuser_ref   (&cuser)
# define cuser	     pwcuser
#endif

#define BTLEN      41             /* Length of board title */
#define BCLEN      4              /* Length of board class */

/* flags for userec_t.u_2fa */
typedef enum {
    U_2FA_OFF = 0,
    U_2FA_ALWAYS = 1,
    U_2FA_NEWIP = 2,
} U_2FA;

typedef uint64_t aidu_t;

/* 64-bit aidu_t layout:
 *   [63:45] 19-bit 1-based .DIR index hint (0 = unknown)
 *   [44]    1-bit type (0 = M-type, 1 = G-type / AIDU_TYPE_G)
 *   [43:12] 32-bit timestamp (M.<stamp>.A.<hex>)
 *   [11:0]  12-bit hex suffix
 */
#define MAX_BOTTOM_POSTS 5
#define AIDU_TYPE_G      (1ULL << 44)
#define AIDU_RAW_MASK    0x00001FFFFFFFFFFFULL
#define AIDU_IDX_SHIFT   45
#define AIDU_IDX_MASK    0x7FFFFU

static inline int aidu_type(aidu_t a) {
    return (a & AIDU_TYPE_G) ? 1 : 0;
}

static inline time4_t aidu_stamp(aidu_t a) {
    return (time4_t)((a >> 12) & 0xFFFFFFFFU);
}

static inline unsigned int aidu_hex(aidu_t a) {
    return (unsigned int)(a & 0xFFFU);
}

static inline int aidu_idx(aidu_t a) {
    return (int)((a >> AIDU_IDX_SHIFT) & AIDU_IDX_MASK);
}

static inline aidu_t aidu_raw(aidu_t a) {
    return a & AIDU_RAW_MASK;
}

static inline aidu_t aidu_pack(int idx, time4_t stamp, unsigned int hex) {
    uint32_t safe_idx = (idx > 0 && (uint32_t)idx <= AIDU_IDX_MASK) ? (uint32_t)idx : 0U;
    return (((aidu_t)safe_idx) << AIDU_IDX_SHIFT) |
           (((aidu_t)(uint32_t)stamp) << 12) |
           ((aidu_t)(hex & 0xFFFU));
}

static inline aidu_t aidu_with_idx(aidu_t a, int idx) {
    uint32_t safe_idx = (idx > 0 && (uint32_t)idx <= AIDU_IDX_MASK) ? (uint32_t)idx : 0U;
    return (a & AIDU_RAW_MASK) |
           (((aidu_t)safe_idx) << AIDU_IDX_SHIFT);
}

/* A unique user tracking identifier. */
typedef struct {
    int unum;                    // 1-based index in PASSWD, same as usernum
    time4_t firstlogin;         // Should be used as a verification token.
} PACKSTRUCT user_t;
_Static_assert(sizeof(user_t) == 8, "user_t size mismatch");

// TODO(hungte): Increase to 5 when possible.
#define MAX_BMs         4   /* Up to 4 moderators per board */
#define BOARD_MODERATORS_FORMAT_SIZE (BRDNAME_SIZE * MAX_BMs)

/* TODO 動態更新的欄位不應該跟要寫入檔案的混在一起,
 * 至少用個 struct 包起來之類 */
typedef struct boardheader_t { /* 256 bytes */
    char    brdname[BRDNAME_SIZE];    /* bid */
    char    bclass[BCLEN + 1];	    /* 4 bytes class + \0 */
    char    pad_symbol[2];	    /* deprecated symbol */
    char    desc[BTLEN + 1];	    /* board title/desc (42 bytes) */
    char    moderator_notes[IDLEN + 1]; // notes for the moderator list
    char    deprecated_pad1[29];    // Clear before use.
    uint32_t brdattr;		    /* board的屬性 */
    uint8_t bnote;		    /* show the notes on entering the board (0/1) */
    uint8_t lottery;		    /* BRD_LOTTERY_*; set from the ticket files */
    uint8_t petition_limit_logins;	    /* 連署 : 登入次數下限 */
    uint8_t petition_limit_badpost;	    /* 連署 : 劣文上限 */
    time4_t deprecated_bupdate;     /* replaced by bnote; kept for layout */
    uint8_t fastcomment_pause;      /* 快速連推間隔 */
    uint8_t post_limit_logins;	    /* 發表文章 : 登入次數下限 */
    uint8_t post_limit_badpost;	    /* 發表文章 : 劣文上限 */
    uint8_t npolls;		    /* 正舉辦投票 (poll) 數 */
    time4_t deprecated_poll_close_time; /* unused */
    uint32_t level;		    /* 可以看此板的權限 */
    time4_t deprecated_perm_reload; /* moved to boardrt_t, unused */
    int32_t gid;		    /* 看板所屬的類別 ID */
    int32_t deprecated_next[2];	    /* moved to boardrt_t, unused */
    int32_t deprecated_firstchild[2]; /* moved to boardrt_t, unused */
    int32_t deprecated_parent;	    /* unreliable, unused; use gid */
    int32_t deprecated_childcount;  /* moved to boardrt_t, unused */
    int32_t deprecated_nuser;	    /* moved to boardrt_t, unused */
    int32_t deprecated_link_target; /* was BRD_SYMBOLIC target; see .BRD.links */
    time4_t deprecated_endgamble;   /* moved to ticket.items, unused */
    user_t moderators[MAX_BMs];     /* board moderators (BM) */
    char    pad[8];                 /* unused; may hold old data, change to more BMs in future */
    time4_t deprecated_SRexpire;    /* moved to boardrt_t, unused */
    aidu_t  bottom[MAX_BOTTOM_POSTS]; /* 5 * 8 = 40 bytes */
} PACKSTRUCT boardheader_t;
_Static_assert(sizeof(boardheader_t) == 256, "boardheader_t size mismatch");

// TODO BRD 快爆了，怎麼辦？ 準備從 pad 偷一個來當 attr2 吧...
// #define BRD_NOZAP       	0x00000001	/* 不可 ZAP */
#define BRD_NOCOUNT		0x00000002	/* 不列入統計 */
//#define BRD_NOTRAN		0x00000004	/* 不轉信 */
#define BRD_GROUPBOARD		0x00000008	/* 群組板 */
#define BRD_HIDE		0x00000010	/* 隱藏板 (看板好友才可看) */
#define BRD_POSTMASK		0x00000020	/* 限制發表或閱讀 */
#define BRD_ANONYMOUS		0x00000040	/* 匿名板 */
#define BRD_DEFAULTANONYMOUS	0x00000080	/* 預設匿名板 */
#define BRD_NOCREDIT		0x00000100	/* 發文無獎勵看板 */
#define BRD_PETITION		0x00000200	/* 連署機看板 */
#define BRD_WARNEL		0x00000400	/* 已警告要廢除 */
#define BRD_TOP			0x00000800	/* 熱門看板群組 */
#define BRD_NO_COMMENTS		0x00001000	/* 不可推薦 */
#define BRD_ANGELANONYMOUS	0x00002000	/* 小天使可匿名 */
#define BRD_BMCOUNT		0x00004000	/* 板主設定列入記錄 */
#define BRD_SYMBOLIC		0x00008000	/* reserved, unused: was board links */
#define BRD_NO_DOWNVOTE		0x00010000	/* 不可噓 */
//#define BRD_LOCALSAVE		0x00020000	/* 預設 Local Save */
#define BRD_RESTRICTEDPOST	0x00040000	/* 板友才能發文 */
#define BRD_NOREG_CAN_POST	0x00080000	/* 未完成註冊者也能 post */
#define BRD_COOLDOWN		0x00100000	/* 冷靜 */
#define BRD_CPLOG		0x00200000	/* 自動留轉錄記錄 */
#define BRD_NO_FAST_COMMENT	0x00400000	/* 禁止快速推文 */
#define BRD_COMMENT_SHOWIP	0x00800000	/* 推文記錄 IP */
#define BRD_OVER18		0x01000000	/* 十八禁 */
#define BRD_NOREPLY		0x02000000	/* 不可回文 */
#define BRD_ALIGNEDCMT		0x04000000	/* 對齊式的推文 */
#define BRD_NOSELFDELPOST       0x08000000      /* 不可自刪 */
#define BRD_BM_MASK_CONTENT	0x10000000	/* 允許板主刪除特定文字 */
#define BRD_SCORE		0x20000000	/* 開放評分 */
#define BRD_COMMENT_READONLY	0x40000000	/* 禁刪改留言 */

/* The bit index of a BRD_* flag, e.g. for str_permboard. */
#define BRD_INDEX(flag)		__builtin_ctz(flag)

/* Unused; kept for the SHM layout (was deprecated_BMcache). */
typedef struct boarddyn_t { /* 16 bytes, the slot of deprecated_BMcache */
    int32_t next[2];		    /* next board in the same gid */
    int32_t firstchild[2];	    /* first child board; 0: to resolve, -1: none */
} PACKSTRUCT boarddyn_t;
_Static_assert(sizeof(boarddyn_t) == 16, "boarddyn_t size mismatch");

/* Per-board values computed only in SHM (SHM->brt), never kept in .BRD.
 * Aligned to 4 so that it fits in the 4-aligned union of SHM_t it lives in. */
typedef struct boardrt_t { /* 64 bytes */
    int64_t lastposttime;	    /* time of the last post */
    int64_t SRexpire;		    /* SR version, see board_touch_sr() */
    int64_t perm_reload;	    /* when the board's permissions last changed */
    /* Unused; kept for the boardrt_t layout. */
    int32_t deprecated_next[2];
    int32_t deprecated_firstchild[2];
    int32_t deprecated_childcount;
    int32_t nuser;		    /* users in the board */
    int32_t total;		    /* posts in .DIR; 0: to count */
    uint8_t n_bottom;		    /* pinned posts */
    uint8_t reserved[11];
} __attribute__ ((packed, aligned(4))) boardrt_t;
_Static_assert(sizeof(boardrt_t) == 64, "boardrt_t size mismatch");

// The order of SHM->bsorted and of board_children().
#define BRD_GROUP_LL_TYPE_NAME  (0)
#define BRD_GROUP_LL_TYPE_CLASS (1)

#ifndef MAX_BOARD_LINKS
#define MAX_BOARD_LINKS 4096
#endif

typedef struct board_link_t {
    int32_t group_bid;
    int32_t target_bid;
    int64_t created_at;
} board_link_t;

// Flag bit in board_children_t.bids[] entries marking a board link.
#define BCHILD_LINK       (1 << 30)
#define BCHILD_BID(x)     ((x) & ~BCHILD_LINK)
#define BCHILD_IS_LINK(x) (((x) & BCHILD_LINK) != 0)

/* The boards in each group (by gid and .BRD.links), rebuilt by sort_bcache():
 * those of group g, in the order of type, are bids[type][start[type][g] ..
 * start[type][g + 1]). Links have BCHILD_LINK set. Read with
 * board_children() / board_children_raw(). */
typedef struct board_children_t {
    uint32_t magic;		    /* BCHILDREN_MAGIC once built */
    uint32_t gen;		    /* odd while rebuilt */
    int32_t  bnumber;		    /* SHM->Bnumber when built */
    int32_t  start[2][MAX_BOARD + 2];
    int32_t  bids[2][MAX_BOARD + MAX_BOARD_LINKS];
} board_children_t;

// boardheader_t.lottery
#define BRD_LOTTERY_NONE	0
#define BRD_LOTTERY_OPEN	1	/* ticket: taking bets, or being set up */
#define BRD_LOTTERY_CLOSED	2	/* ticket.end(.lock): awaiting the draw */

#define CBRD_IS_BM()            (HasUserPerm(PERM_SYSOP | PERM_BOARDS) || (currmode & MODE_BM))
#define CBRD_IS_GROUP_OP()      (HasUserPerm(PERM_SYSOP | PERM_BOARDS) || (currmode & MODE_GROUP_OP))
#define CBRD_IS_GROUP_LEAD()    (HasUserPerm(PERM_SYSOP | PERM_BOARDS) || (currmode & MODE_GROUP_LEAD))

#define TTLEN      64             /* Length of title */
#define FNSIZE     22             /* Size of filename, with its NUL */
#define FNLEN      (FNSIZE - 1)   /* Length of filename, without NUL */
/* What fileheader_t.filename was; the rest of it (reserved, downvote) is
 * still the file name to older binaries, which stop at its NUL. Also the
 * length of file names in formats shared with them (IPC). */
#define LEGACY_FNSIZE 28

// Prefix of str_reply and str_forward usually needs longer.
// In artitlcle list, the normal length is (80-34)=46.
#define DISP_TTLEN  46

/* Go reads and writes it by service/fhdr: update both. */
typedef struct fileheader_t { /* 128 bytes */
    char    filename[FNSIZE];        /* M.1120582370.A.1EA [18+1], create time */
    char    reserved[LEGACY_FNSIZE - FNSIZE - 2]; /* 0; was the end of filename */
    int16_t downvote;                /* was the end of filename */
    time4_t modified;		     /* last modified time */
    int16_t upvote;                  /* was pad + recommend; old records: the net score */
    char    owner[IDLEN + 2];        /* uid[.] */
    char    date[6];                 /* [02/02] or space(5) */
    char    title[TTLEN + 1];
    /* TODO this multi is a mess now. */
    char    pad2;
    union {
	/* TODO: MOVE money to outside multi!!!!!! */
	int money;
	int anon_uid;
	/* Petitions (FILE_PETITION) used to keep their limits here; they now
	 * follow the board's petition_limit_* instead. */
    }	    multi;
    /* XXX dirty, split into flag and money if money of each file is less than 16bit? */
    uint16_t  filemode;         /* was uint8_t, must be last field @ boards.c */
    uint16_t comments;
} PACKSTRUCT fileheader_t;
_Static_assert(sizeof(fileheader_t) == 128, "fileheader_t size mismatch");
_Static_assert(sizeof(((fileheader_t *)0)->filename) +
               sizeof(((fileheader_t *)0)->reserved) +
               sizeof(((fileheader_t *)0)->downvote) == LEGACY_FNSIZE,
               "fileheader_t.modified moved");

/* The net score of a post (upvotes - downvotes). */
#define FHDR_SCORE(fh) ((int)(fh)->upvote - (int)(fh)->downvote)

#define FILE_LOCAL      0x0001  /* local saved,  non-mail */
#define FILE_READ       0x0001  /* already read, mail only */
#define FILE_MARKED     0x0002  /* non-mail + mail */
#define FILE_DIGEST     0x0004  /* was in the old digest; no longer set */
#define FILE_REPLIED    0x0004  /* replied,      mail only */
#define FILE_BOTTOM     0x0008  /* push_bottom,  non-mail */
#define FILE_MULTI      0x0008  /* multi send,   mail only */
#define FILE_SOLVED     0x0010  /* problem solved, sysop/BM non-mail only */
#define FILE_HIDE       0x0020  /* hidden: in announce; a locked post */
#define FILE_BM         0x0040  /* BM only,	in announce */
#define FILE_PETITION   0x0040  /* for petition, in non-announce */
#define FILE_ANONYMOUS  0x0080  /* anonymous file */
#define FILE_SUSPICIOUS 0x0100    /* marked as suspicious */

/* TODO multi.money is a mess.
 * please help verify and finish these.
 */
/* modes to invalid multi.money */
#define INVALIDMONEY_MODES (FILE_ANONYMOUS | FILE_DIGEST | FILE_PETITION)


#define STRLEN     80             /* Length of most string data */

#define FAVMAX   1024		  /* Max boards of Myfavorite */
#define FAVGMAX    32             /* Max groups of Myfavorite */
#define FAVGSLEN    8		  /* Max Length of Description String */

/* values of msgque_t::msgmode */
#define MSGMODE_TALK      0
#define MSGMODE_WRITE     1
#define MSGMODE_FROMANGEL 2
#define MSGMODE_TOANGEL   3
#define MSGMODE_ALOHA     4

typedef struct msgque_t {
    pid_t   pid;
    char    userid[IDLEN + 1];
    char    msgmode;
    char    last_call_in[76];
    int     uslot;
} msgque_t;

#define ALERT_NEW_MAIL        (0x01)
#define ISNEWMAIL(utmp)       (utmp->alerts & ALERT_NEW_MAIL)
#define CLEAR_ALERT_NEWMAIL(utmp)    { utmp->alerts &= ~ALERT_NEW_MAIL; }
#define ALERT_PWD_PERM	      (0x02)
#define ISNEWPERM(utmp)	      (utmp->alerts & ALERT_PWD_PERM)
#define CLEAR_ALERT_NEWPERM(utmp)    { utmp->alerts &= ~ALERT_PWD_PERM; }

// userinfo_t.angelpause values 
#define ANGELPAUSE_NONE	    (0)	// reject none (accept all)
#define ANGELPAUSE_REJNEW   (1) // reject only new requests
#define ANGELPAUSE_REJALL   (2) // reject all requests
#define ANGELPAUSE_MODES    (3)	// max value, used as (angelpause % ANGELPAUSE_MODES)

// userinfo_t.wbstate values, while mode is 0 (IDLE)
#define WBSTATE_NONE      (0)
#define WBSTATE_REPLYING  (1)   // answering a talk request
#define WBSTATE_HIT       (2)   // showing water balls received
#define WBSTATE_WRITING   (3)   // writing a water ball

/* user data in shm */
/* use GAP to detect and avoid data overflow and overriding */
typedef struct userinfo_t {
    int     uid;                  /* Used to find user name in passwd file */
    pid_t   pid;                  /* kill() to notify user of talk request */
    int     sockaddr;             /* ... */

    /* user data */
    unsigned int    userlevel;
    char    userid[IDLEN + 1];
    char    nickname[24];
    char    from[27];               /* machine name the user called in from */
    in_addr_t	from_ip;	    // was: int     from_alias;
    uint16_t _unused_dark_win;
    uint16_t _unused_dark_lose;
    char    gap_0;
    unsigned char angelpause;       // TODO move to somewhere else in future.
    uint16_t _unused_dark_tie;

    /* friends */
    int     friendtotal;              /* 好友比較的cache 大小 */ 
    short   deprecated_nFriends __attribute__ ((deprecated)); /* 下面 friend[] 只用到前幾個,
                                        用來 bsearch */
    short   _unused_friend_svc;      /* was: friend_svc_flag */
    int     deprecated_myfriend[MAX_FRIEND] __attribute__ ((deprecated));
    char    gap_1[4];
#define MAX_FRIEND_ONLINE (MAX_FRIEND + MAX_REJECT)
    unsigned int friend_online[MAX_FRIEND_ONLINE];/* point到線上好友 utmpshm的位置 */
			          /* 好友比較的cache 前兩個bit是狀態 */
    char    gap_2[4];
    char    gap_3[4];

    /* messages */
    char    msgcount; /* unacknowledged water balls while idle; owner-written */
    char    _unused4[3];
    msgque_t        deprecated_msgs[MAX_MSGS];
    char    gap_4[sizeof(msgque_t)];   /* avoid msgs racing and overflow */

    /* user status */
    char    birth;                   /* 是否是生日 Ptt*/
    unsigned char   deprecated_active; /* Deprecated/Unused legacy field; PTT BBS uses pid != 0 */
    unsigned char   invisible;      /* Used by cloaking function in Xyz menu */
    unsigned char   mode;           /* UL/DL, Talk Mode, Chat Mode, ... */
    unsigned char   wmsg;           /* WMSG_*: who may send water balls */
    char    _unused5;
    uint16_t _unused_conn6_win;
    time4_t lastact;               /* 上次使用者動的時間 */
    char    alerts;             /* mail alert, passwd update... */
    char    _unused_mind;
    uint16_t _unused_conn6_lose;
    char    _unused_mind2;

    /* chatroom/talk/games calling */
    unsigned char   sig;            /* signal type */
    uint16_t _unused_conn6_tie;
    int     destunum;              /* talk uses this to identify who called */
    int     destuslot;              /* dest index in utmpshm->uinfo[] */
    unsigned char   sockactive;     /* Used to coordinate talk requests */

    /* chat */
    unsigned char   wbstate;        /* WBSTATE_*, shown in the user list */
    char    chatid[11];             /* chat id, if in chat mode */

    /* games */
    unsigned char   lockmode;       /* 不准 multi_login 玩的東西 */
    char    turn;                    /* 遊戲的先後 */
    char    mateid[IDLEN + 1];       /* 遊戲對手的 id */
    char    color;                   /* 暗棋 顏色 */

    /* game record */
    uint16_t five_win;
    uint16_t five_lose;
    uint16_t five_tie;
    uint16_t chc_win;
    uint16_t chc_lose;
    uint16_t chc_tie;
    uint16_t chess_elo_rating;
    uint16_t unused_go_win;
    uint16_t unused_go_lose;
    uint16_t unused_go_tie;

    /* misc */
    unsigned int    deprecated_withme;
    unsigned int    brc_id;

} userinfo_t;

/* What scr_dump() saved and scr_restore() puts back and frees. A capability
 * for the analysis (thread_safety_analysis.h), so a backup restored twice
 * (a double free) or not at all (a leak) on some path doesn't compile. */
typedef struct TSA_CAPABILITY("screen backup") {
    int row, col;
    int y, x;
    int roll;	// for scrolling
    void *raw_memory;
} screen_backup_t;

// menu_t 其實是 gmenu_t (deprecated), 精華區專用 menu
typedef struct menu_t {
    int     num, page, now, level, bid;
    int     header_size;
    fileheader_t   *header;
    const char     *path;
    struct  menu_t *next;
    char    mtitle[STRLEN];
    int     depth;
} menu_t;


#define ANSILINELEN (511)                /* Maximum Screen width in chars */

#define SORT_BY_ID    0
#define SORT_BY_CLASS 1
#define SORT_BY_STAT  1
#define SORT_BY_IDLE  2
#define SORT_BY_FROM  3
#define SORT_BY_FIVE  4
#define SORT_BY_SEX   5

typedef struct keeploc_t {
    unsigned int hashkey;
    int     top_ln;
    int     crs_ln;
} keeploc_t;

typedef struct {
    int     num;
    int     bids[MAX_HOTBOARDS];
} hotboards_t;

#define VALID_USHM_ENTRY(X) ((X) >= 0 && (X) < USHM_SIZE)
#ifndef USHM_SIZE
#define USHM_SIZE       ((MAX_ACTIVE)*41/40)
#endif
#if defined(__STDC_VERSION__) && __STDC_VERSION__ >= 201112L && defined(FRIEND_ONLINE_SLOT_BITS)
_Static_assert(FRIEND_ONLINE_SLOT_BITS + FRIEND_ONLINE_UID_BITS + FRIEND_ONLINE_STAT_BITS == 32,
               "friend_online bitfields must sum to 32 bits");
_Static_assert(USHM_SIZE <= (1 << FRIEND_ONLINE_SLOT_BITS),
               "USHM_SIZE exceeds FRIEND_ONLINE_SLOT_BITS capacity");
_Static_assert((ST_FRIEND | ST_SUPER | ST_REJECT) <= FRIEND_ONLINE_STAT_MASK,
               "friend status flags exceed FRIEND_ONLINE_STAT_BITS capacity");
#endif
/* USHM_SIZE 比 MAX_ACTIVE 大是為了防止檢查人數上限時, 又同時衝進來
 * 會造成找 shm 空位的無窮迴圈.
 * 又, 因 USHM 中用 hash, 空間稍大時效率較好. */

// TODO
// 哪天請好心人整理 shm:
// (2) userinfo_t 可以移掉一些已不用的

#define SHM_VERSION 4842
typedef struct {
    int   version;  // SHM_VERSION   for verification
    int   size;     // sizeof(SHM_t) for verification

    /* uhash */
    /* uhash is a userid->uid hash table -- jochang */
    char    userid[MAX_USERS][IDLEN + 1];
    char    gap_1[IDLEN+1];
    int     next_in_hash[MAX_USERS];
    int     gap_2;
    int     money[MAX_USERS];
    int     gap_3;
    int     gap_4;
    int     hash_head[1 << HASH_BITS];
    int     gap_5;
    int     number;				/* # of users total */
    int     loaded;				/* .PASSWD has been loaded? */

    /* utmpshm */
    userinfo_t      uinfo[USHM_SIZE];
    userinfo_t      gap_6;
    struct {
        int     user_head[MAX_USERS + 1];
        int     next_session[USHM_SIZE];
        int     session_user[USHM_SIZE];
#if ((2 * 9 * USHM_SIZE * 4) > ((MAX_USERS + 1 + 2 * USHM_SIZE) * 4))
        char    _pad_remaining[(2 * 9 * USHM_SIZE * sizeof(int)) - ((MAX_USERS + 1 + 2 * USHM_SIZE) * sizeof(int))];
#endif
    } utmp_user;
    int     gap_7;
    int     currsorted;
    time4_t UTMPuptime;
    int     UTMPnumber;
    char    UTMPneedupdate;
    char    UTMPbusystate;

    /* brdshm */
    int     gap_8;
    boarddyn_t      deprecated_bdyn[MAX_BOARD]; /* moved to brt, unused */
    int     gap_9;
    boardheader_t   bcache[MAX_BOARD];
    int     gap_10;
    int     bsorted[2][MAX_BOARD]; /* 0: by name 1: by class */ /* 裡頭存的是 bid-1 */
    int     gap_11;
    int     gap_12;
    time4_t busystate_b[MAX_BOARD];
    int     gap_13;
    int     deprecated_total[MAX_BOARD];  /* moved to brt, unused */
    int     gap_14;
    unsigned char  deprecated_n_bottom[MAX_BOARD]; /* moved to brt, unused */
    int     gap_15;
    union {
        int     deprecated_hbfl[MAX_BOARD][MAX_FRIEND + 1] __attribute__ ((deprecated));
        struct {
            hotboards_t hotboards;
            uint32_t    brt_state;	/* BRT_READY once brt is set up */
            boardrt_t   brt[MAX_BOARD];
            board_children_t bchildren;
        };
    }; /* brt: free since hidden board friends moved to friend.svc */
    int     gap_16;
    time4_t deprecated_lastposttime[MAX_BOARD]; /* moved to brt, unused */
    int     gap_17;
    time4_t deprecated_Buptime;     /* unused; older binaries read them */
    time4_t deprecated_Btouchtime;
    int     Bnumber;
    int     Bbusystate;
    time4_t deprecated_close_poll_time; /* unused, kept for the SHM layout */

    /* pttcache */
    char    notes[MAX_ADBANNER][256*MAX_ADBANNER_HEIGHT];
    int     gap_18;
    char    today_is[20];
    // FIXME remove it
    int     __never_used__n_notes[MAX_ADBANNER_SECTION];      /* 一節中有幾個 看板 */
    int     gap_19;
    // FIXME remove it
    int     __never_used__next_refresh[MAX_ADBANNER_SECTION]; /* 下一次要refresh的 看板 */
    int     gap_20;
    msgque_t unused_loginmsg;
    int     last_film;
    int     last_usong;
    time4_t Puptime;
    time4_t Ptouchtime;
    int     Pbusystate;

    /* SHM 中的全域變數, 可用 shmctl 設定或顯示. 供動態調整或測試使用 */
    union {
	int     v[256];
	struct {
	    /* upstream variables, 注意, 應保持 align sizeof(int) */
	    int     dymaxactive;  // 動態設定最大人數上限
	    int     toomanyusers; // 超過人數上限不給進的個數
	    int     noonlineuser; // 站上使用者不高亮度顯示
            int     deprecated_now __attribute__ ((deprecated));
	    int     nWelcomes;
	    int     shutdown;     // shutdown flag
	    int     unused_readmark_percent; // not reused: old SHM may hold it
	} e;
    } GV1;
    union {
	int     v[256];
	struct {
            /* GV2: downstream (site local), must be aligned to sizeof(int) */
            int     site_version;    // A simple mark for tracking differences.
	} e;
    } GV2;
    /* statistic */
    unsigned int    statistic[STAT_MAX];

    /* SHM dynamic variables (formerly _deprecated_home_*, 12004 bytes / 3001 ints) */
    union {
        int unused_home[MAX_FROM * 10 + 1];
        struct {
            // Only used if USE_PTHREAD_MUTEX_PASSWD is set, but we always keep
            // it to prevent changing SHM size.
            // Note: this has different sizes on different platforms,
            // for example 40 bytes on Linux and 8 on FreeBSD, 64 on Darwin.
            pthread_mutex_t passwd_mutex;
	    int     hbfl_generation;  /* generation counter for hidden board friend list */
        } e;
    } __attribute__((packed)) GV3;

    int     max_user;
    time4_t max_time;
    time4_t deprecated_Fuptime;     /* unused; older binaries read them */
    time4_t deprecated_Ftouchtime;
    int     deprecated_Fbusystate;

} SHM_t;

#if defined(__STDC_VERSION__) && __STDC_VERSION__ >= 201112L
#if ((2 * 9 * USHM_SIZE * 4) >= ((MAX_USERS + 1 + 2 * USHM_SIZE) * 4))
_Static_assert(MEMBER_SIZE(SHM_t, utmp_user) == sizeof(int[2][9][USHM_SIZE]),
               "utmp_user must match sorted array capacity when padded");
#endif
#endif

typedef struct {
    unsigned short oldlen;                /* previous line length */
    unsigned short len;                   /* current length of line */
    unsigned short smod;                  /* start of modified data */
    unsigned short emod;                  /* end of modified data */
    unsigned short sso;                   /* start stand out */
    unsigned short eso;                   /* end stand out */
    unsigned char mode;                  /* status of line, as far as update */
    /* data 必需是最後一個欄位, see screen_backup() */
    unsigned char data[ANSILINELEN + 1];
} screenline_t;

typedef struct {
    int r, c;
} rc_t;

/*
 * signature information
 */
typedef struct
{
    int total;		/* total sig files found */
    int max;		/* max number of available sig */
    int show_start;	/* by which page to start display */
    int show_max;	/* max covered range in last display */
} SigInfo;

/* 2fa (Two-Factor Authentication, using time-based OTP */
#define MAX_BACKUP_CODES 10

typedef struct {
    char secret[17];
    char backup_codes[MAX_BACKUP_CODES][9];
    short backup_used[MAX_BACKUP_CODES];
    bool enabled;
} user_2fa_t;

#endif
