/*
 * struct.h - the records of the BBS, in its files and in SHM.
 * From the headers of pttbbs, see its LICENSE.
 */

#ifndef INCLUDE_BOF_STRUCT_H
#define INCLUDE_BOF_STRUCT_H

#include <netinet/in.h>
#include <stdio.h>
#include <pthread.h>
#include <stdbool.h>

#include "bof_config.h"	// various sizes in SHM
#include "statistic.h"	// for MAX_STATS
#include "bof_util.h"   // for time4_t
#include "site_common.h"
#include "bbs_const.h"
#include "thread_safety_analysis.h"

// GCC pragma to prevent paddings
#define PACKSTRUCT	__attribute__ ((packed))

#define PW_FHASH_SIZE   14        /* Size of fcrypt password hash (13+NUL) */
#define PW_BHASH_SIZE   64        /* Size of long password hash (bcrypt=60+NUL=61 for now, pad to 64) */
#define TFA_INPUT_LEN   8         /* 6-digits TOTP or 8-digits recovery codes */

#define REGLEN     38             /* Length of registration data */

#define PASSWD_VERSION	4194

typedef struct userec_t {
    uint32_t	version;	/* version number of this structure, we
    				 * use revision number of project to denote.*/

    char	userid[IDLEN+1];
    char	realname[20];
    char	nickname[24];
    char	pw_fhash[PW_FHASH_SIZE]; /* fcrypt (DES) */
    char	pad_1;

    uint32_t    uflag;		/* UF_*, see uflags.h */
    uint32_t    person_id;	/* Lemmy person.id, by person.svc (0: none) */
    uint32_t    userlevel;	/* PERM_* */
    uint32_t    numlogindays;	/* days logged in */
    uint32_t    numposts;
    time4_t	firstlogin;
    time4_t	lastlogin;	/* cloaked ones too */
    char	lasthost[IPV4LEN+1];
    int32_t     money;
    char	_unused[4];

    char	email[EMAILSZ]; /* Email */
    char	address[50];
    char	justify[REGLEN+1];/* how it was verified */
    uint8_t     _unused_birth[3];
    uint8_t     over_18;
    uint8_t	deprecated_wmsg_ui_type;	/* now UF_CHAT_OFO */
    uint8_t	chatmsg;		/* CHATMSG_* */
    uint8_t	invisible;
    uint8_t	u_2fa;		/* U_2FA_* */
    uint8_t	comment_theme;
    uint32_t    exmailbox;	/* mailbox slots bought */

    char	_unused5[4];
    char	career[40];
    char	pw_bhash[PW_BHASH_SIZE]; /* bcrypt */
    char	chkpad1[4];
    uint32_t    role;           /* Role-specific permissions */
    time4_t	lastseen;	/* not the cloaked ones */
    time4_t     timesetangel;
    time4_t	timeplayangel;	/* by day */

    time4_t	deprecated_lastsong;
    uint32_t	loginview;	/* screens shown on login */
    uint8_t	_unused8;	// was: channel
    uint8_t	pad_2;

    uint16_t	vl_count;	/* ViolateLaw counter */
    uint16_t	five_win;
    uint16_t	five_lose;
    uint16_t	five_tie;
    uint16_t	chc_win;	/* Chinese chess */
    uint16_t	chc_lose;
    uint16_t	chc_tie;
    uint16_t    _unused_conn6_win;
    uint16_t    _unused_conn6_lose;
    uint16_t    _unused_conn6_tie;
    char	_unused_mind[2];
    uint16_t	_unused_go_win;
    uint16_t	_unused_go_lose;
    uint16_t	_unused_go_tie;
    uint16_t    _unused_dark_win;
    uint16_t    _unused_dark_lose;
    uint8_t     ua_version;     /* Applicable user agreement version */

    uint8_t	signature;
    uint8_t	_unused10;	/* had good posts: clear before use */
    uint8_t	badpost;
    uint16_t    _unused_dark_tie;
    char	myangel[IDLEN+1];
    char	pad_3;

    uint16_t	chess_elo_rating;
    uint32_t    deprecated_withme;
    time4_t	timeremovebadpost;
    time4_t	timeviolatelaw;
    time4_t	deprecated_last_mail_time;
    uint32_t	deprecated_daily_mail_count;

    char	pad_tail[20];
} PACKSTRUCT userec_t;

/* userec_t.chatmsg and userinfo_t.chatmsg: who may send chat messages and
 * game requests (CHATMSG_*). 2 and 3 were DISABLE and ANTIWB; old accounts
 * read them as OFF. */
#define CHATMSG_MODES		(5)	/* bound of the stored values */
#define CHATMSG_NORMALIZE(m) \
    ((m) == CHATMSG_ON || (m) == CHATMSG_FRIENDONLY ? (m) : CHATMSG_OFF)
#define CHATMSG_NEXT(m) \
    ((m) == CHATMSG_ON ? CHATMSG_FRIENDONLY : \
     (m) == CHATMSG_FRIENDONLY ? CHATMSG_OFF : CHATMSG_ON)
/* Whether a user with the mode m takes messages and games from us. */
#define CHATMSG_ACCEPTS(m, fri_stat) \
    ((m) == CHATMSG_ON || ((m) == CHATMSG_FRIENDONLY && ((fri_stat) & HFM)))

#define BCLEN      4              /* Length of board class */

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
    int unum;                    // a slot of .PASSWDS, or PERSON_TAG below
    time4_t firstlogin;         // Should be used as a verification token.
} PACKSTRUCT user_t;
/* BBS: a user_t whose unum has this bit holds a person ID
 * instead of a slot of .PASSWDS; old ones without it are read too. */
#define PERSON_TAG 0x80000000u
_Static_assert(sizeof(user_t) == 8, "user_t size mismatch");

// TODO(hungte): Increase to 5 when possible.
#define MAX_BMs         4   /* Up to 4 moderators per board */
#define BOARD_MODERATORS_FORMAT_SIZE (BRDNAME_SIZE * MAX_BMs)

typedef struct boardheader_t { /* 256 bytes */
    char    brdname[BRDNAME_SIZE];    /* bid */
    char    bclass[BCLEN + 1];	    /* 4 bytes class + \0 */
    char    pad_symbol[2];	    /* deprecated symbol */
    char    desc[BTLEN + 1];	    /* board title/desc (42 bytes) */
    char    moderator_notes[IDLEN + 1]; // notes for the moderator list
    char    deprecated_pad1[29];    // Clear before use.
    uint32_t brdattr;		    /* BRD_* */
    uint8_t bnote;		    /* show the notes on entering the board (0/1) */
    uint8_t lottery;		    /* BRD_LOTTERY_*; set from the ticket files */
    uint8_t petition_limit_logins;	    /* petitions: least login days */
    uint8_t petition_limit_badpost;	    /* petitions: most bad posts */
    time4_t deprecated_bupdate;     /* replaced by bnote; kept for layout */
    uint8_t fastcomment_pause;      /* seconds between comments */
    uint8_t post_limit_logins;	    /* posts: least login days */
    uint8_t post_limit_badpost;	    /* posts: most bad posts */
    uint8_t npolls;		    /* polls open */
    time4_t deprecated_poll_close_time; /* unused */
    uint32_t level;		    /* PERM_* to read or post, see BRD_POSTMASK */
    time4_t deprecated_perm_reload; /* moved to boardrt_t, unused */
    int32_t gid;		    /* the group it is in */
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

// brdattr is nearly full: the next ones need a second field, from the pads.

/* The bit index of a BRD_* flag, e.g. for str_permboard. */
#define BRD_INDEX(flag)		__builtin_ctz(flag)

/* Per-board values computed only in SHM (SHM->brt), never kept in .BRD. */
typedef struct boardrt_t { /* 64 bytes */
    int64_t lastposttime;	    /* time of the last post */
    int64_t SRexpire;		    /* SR version, see board_touch_sr() */
    int64_t perm_reload;	    /* when the board's permissions last changed */
    int32_t nuser;		    /* users in the board */
    int32_t total;		    /* posts in .DIR; 0: to count */
    uint8_t n_bottom;		    /* pinned posts */
    uint8_t reserved[31];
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

/* What fileheader_t.filename was; the rest of it (reserved, downvote) is
 * still the file name to older binaries, which stop at its NUL. Also the
 * length of file names in formats shared with them (IPC). */
#define LEGACY_FNSIZE 28

/* Go reads and writes it by site/fhdr: update both. */
typedef struct fileheader_t { /* 128 bytes */
    char    filename[FNSIZE];        /* M.1120582370.A.1EA [18+1], create time */
    char    reserved[LEGACY_FNSIZE - FNSIZE - 2]; /* 0; was the end of filename */
    int16_t downvote;                /* was the end of filename */
    time4_t modified;		     /* last modified time */
    int16_t upvote;                  /* was pad + recommend; old records: the net score */
    char    owner[IDLEN + 2];        /* uid[.] */
    char    date[6];                 /* [02/02] or space(5) */
    char    title[TTLEN + 1];
    char    pad2;
    int32_t money;          /* post money (was multi.money) */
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

// Alerts for the sessions of a person, sent through ipc.svc (sendalert()).

// userinfo_t.angelpause values
#define ANGELPAUSE_NONE	    (0)	// reject none (accept all)
#define ANGELPAUSE_REJNEW   (1) // reject only new requests
#define ANGELPAUSE_REJALL   (2) // reject all requests
#define ANGELPAUSE_MODES    (3)	// max value, used as (angelpause % ANGELPAUSE_MODES)

// userinfo_t.chat_state values, while mode is 0 (IDLE)
#define CHAT_STATE_NONE      (0)
#define CHAT_STATE_REPLYING  (1)   // answering a game request
#define CHAT_STATE_HIT       (2)   // showing chat messages received
#define CHAT_STATE_WRITING   (3)   // writing a chat message

/* user data in shm */
typedef struct userinfo_t {
    uint32_t person_id;           /* the person (its account) */
    pid_t   pid;                  /* kill() to notify user of talk request */

    /* user data */
    unsigned int    userlevel;
    char    userid[IDLEN + 1];
    char    nickname[24];
    char    from[27];               /* machine name the user called in from */
    in_addr_t	from_ip;	    // was: int     from_alias;

    /* friends */
    int     friendtotal;              /* size of friend_online */
#define MAX_FRIEND_ONLINE (MAX_FRIEND + MAX_REJECT)
    unsigned int friend_online[MAX_FRIEND_ONLINE];/* FRIEND_ONLINE_PACK() */

    /* messages */
    char    msgcount; /* chat messages not seen, while idle; owner-written */

    /* user status */
    unsigned char   invisible;      /* Used by cloaking function in Xyz menu */
    unsigned char   mode;           /* UL/DL, Talk Mode, Chat Mode, ... */
    unsigned char   chatmsg;        /* CHATMSG_*: who may send chat messages */
    unsigned char   destmode;       /* EDITING: the mode edited from */
    unsigned char   angelpause;     /* ANGELPAUSE_* */
    time4_t lastact;               /* last activity */

    /* talk/games calling */
    uint32_t destperson;           /* talk: the person called or calling */

    /* chat */
    unsigned char   chat_state;     /* CHAT_STATE_*, shown in the user list */
    char    chatid[11];             /* chat id, if in chat mode */

    /* games */
    unsigned char   lockmode;       /* LOCK_*: not in two sessions */

    /* misc */
    unsigned int    brc_id;

} userinfo_t;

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
/* USHM_SIZE is more than MAX_ACTIVE so that a free slot is always found when
 * many log in at once, and since a hash works better with some room. */

/* utmp sessions are hashed by person ID; a power of two >= 2 * USHM_SIZE. */
#if USHM_SIZE <= 4096
#define UTMP_HEADS 8192
#elif USHM_SIZE <= 16384
#define UTMP_HEADS 32768
#elif USHM_SIZE <= 65536
#define UTMP_HEADS 131072
#elif USHM_SIZE <= 262144
#define UTMP_HEADS 524288
#else
#define UTMP_HEADS 2097152
#endif

#define SHM_VERSION 4846
typedef struct {
    int   version;  // SHM_VERSION   for verification
    int   size;     // sizeof(SHM_t) for verification

    int     loaded;				/* set by shmctl init */

    /* The sessions online are in the utmp SHM (utmp_shm.h). */

    /* brdshm */
    boardheader_t   bcache[MAX_BOARD];
    int     bsorted[2][MAX_BOARD]; /* 0: by name 1: by class */ /* bid - 1 */
    time4_t busystate_b[MAX_BOARD];
    hotboards_t hotboards;
    uint32_t    brt_state;	/* BRT_READY once brt is set up */
    boardrt_t   brt[MAX_BOARD];
    board_children_t bchildren;
    int     Bnumber;
    int     Bbusystate;
    time4_t deprecated_close_poll_time; /* unused, kept for the SHM layout */

    /* pttcache */
    char    notes[MAX_ADBANNER][256*MAX_ADBANNER_HEIGHT];
    char    today_is[20];
    int     last_film;
    int     last_usong;
    int     max_user;
    int     hbfl_generation;  /* generation of the hidden board friend lists */

    time4_t max_time;
    time4_t Puptime;
    time4_t Ptouchtime;
    int     Pbusystate;

    /* statistic */
    unsigned int    statistic[STAT_MAX];

    /* Globals that shmctl shows and sets. */
    union {
	int     v[16];
	struct {
	    /* must be aligned to sizeof(int) */
	    int     dymaxactive;  // most users, set while running
	    int     toomanyusers; // users turned away as full
	    int     noonlineuser; // no highlight of users online
	    int     nWelcomes;
	    int     shutdown;     // shutdown flag
	} e;
    } GV1;
    union {
	int     v[16];
	struct {
            /* GV2: downstream (site local), must be aligned to sizeof(int) */
            int     site_version;    // A simple mark for tracking differences.
	} e;
    } GV2;

} SHM_t;

#if defined(__STDC_VERSION__) && __STDC_VERSION__ >= 201112L
_Static_assert(UTMP_HEADS >= 2 * USHM_SIZE, "UTMP_HEADS too small for USHM_SIZE");
#endif

/* 2fa (Two-Factor Authentication, using time-based OTP */
#define MAX_BACKUP_CODES 10

typedef struct {
    char secret[17];
    char backup_codes[MAX_BACKUP_CODES][9];
    short backup_used[MAX_BACKUP_CODES];
    bool enabled;
} user_2fa_t;

#endif /* INCLUDE_BOF_STRUCT_H */
