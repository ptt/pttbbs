/*
 * site_common.h - names of files and constants of the BBS, beyond those of
 * bbs_const.h.
 * From the headers of pttbbs, see its LICENSE.
 */

#ifndef INCLUDE_BOF_COMMON_H
#define INCLUDE_BOF_COMMON_H

#include <stddef.h>

#include "bof_config.h"
#include "bbs_const.h"

#define STR_GUEST	"guest"	    // guest account
#define STR_RECOVER	"/recover"  // recover function

// BBS Configuration Files
#define FN_CONF_EDITABLE	"etc/editable"	    // files that sysops may edit
#define FN_CONF_RESERVED_ID	"etc/reserved.id"   // IDs nobody may register
#define FN_CONF_BINDPORTS	"etc/bindports.conf"   // ports to listen on
#define FN_CONF_BANIP           BBSHOME "/etc/banip.conf"    // IPs that may not connect

// BBS Data File Names
#define FN_PASSWD       BBSHOME "/.PASSWDS"      /* User records */
#define FN_USSONG       "ussong"        /* songs ordered */
#define FN_POST_NOTE    "post.note"     /* notes shown before posting */
#define FN_POST_BID     "post.bid"
#define FN_MONEY        "etc/money"
#define FN_OVERRIDES    "overrides"
#define FN_REJECT       "reject"
#define FN_WATER        "water"         // the former FN_MUTED
#define FN_MUTED        "muted"        // users who may not post
#define FN_MUTED_HISTORY "muted.history"  // of a board, made from modlog.audit
#define FN_MUTED_ANNOUNCE "muted.announce"
#define FN_MODLOG "modlog"  // moderators may edit it
#define FN_MODLOG_AUDIT "modlog.audit"  // moderators may not
#define FN_REMOVE_REASONS "remove.reasons"  // of the board, one a line
#define FN_MUTE_REASONS "mute.reasons"  // of the board, one a line
#define FN_REPORTS "reports"  // reports to the moderators (bof)
#define FN_SITE_REPORTS "etc/reports"  // reports against the site rules (bof)
#define FN_HIDDEN_POST "etc/hidden_post"  // body of hidden posts, if any (bof)
#define FN_USER_MUTED_HISTORY "muted.history"  // of a user
#define FN_BADPOST_HISTORY "badpost.history"
#define FN_POLL_VOTERS  "can_vote"
#define FN_VISABLE      "visable"	// (sic)
#define FN_ALOHAED      "alohaed"       // whose logins to tell me
#define FN_USIES        "usies"         /* BBS log */
#define FN_ACCOUNT_EVENTS "log/account_events.log" /* accounts made and deleted, posted to Security daily */
#define FN_DIR		".DIR"
#define GEM_DIGEST_DIR  "DIGEST"        /* a directory of the gem area */
#define FN_BOARD        ".BRD"          /* board list */
#define FN_BOARD_LINKS  ".BRD.links"    /* board links: group_bid target_bid created_at */
#define FN_BOARD_LINKS_LOCK ".BRD.links.lock"
#define FN_USEBOARD     "usboard"       /* board statistics */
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

#define FN_MAIL_ACCOUNT_SYSOP "etc/mail_account_sysop"
#define FN_MAIL_ACCOUNT_SYSOP_DESC "etc/mail_account_sysop_desc"
#define FN_CONTENT_ALERT "etc/content/alert"  // Notes in content alerts (content.svc)
#define FN_ACTIVITY_ALERT "etc/activity_alert" // Notes in activity alerts (activity.svc)
#define FN_POSTTYPE	"posttype"
#define FN_FILE_SUSPICIOUS_DESC "etc/file_suspicious_desc"  // what FILE_SUSPICIOUS means
#define FN_MAIL_NEWUSER_NOTICE "etc/mail_newuser_notice" // put in mails from new accounts
#define FN_USERMEMO	"memo.txt"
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

// The file of posts deleted.
#ifndef FN_SAFEDEL
#define FN_SAFEDEL	".deleted"
#endif // FN_SAFEDEL

#define FN_EDITHISTORY  ".history"

/* Deleted posts leave a record (tombstone) on boards with at least this
 * many readers (0: always): it saves rewriting .DIR, keeps cursors from
 * jumping and shows why the post went. */
#ifndef SAFE_ARTICLE_DELETE_NUSER
#define SAFE_ARTICLE_DELETE_NUSER (50)
#endif

/* What the site takes for a comment on an archived post, or for an edit of
 * one or its comments, for each year of its age (0: not allowed). */
#ifndef ARCHIVE_COMMENT_COST
#define ARCHIVE_COMMENT_COST (5)
#endif
#ifndef ARCHIVE_EDIT_COST
#define ARCHIVE_EDIT_COST (20)
#endif

/* Friends (userinfo_t.friend_online). */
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

#define MAX_DISPLAY_SCORE (100)  /* score / comments capped at this */

#define MONTH_SECONDS	    (DAY_SECONDS*30)
#define MILLISECONDS	    (1000)  // milliseconds of one second

#if __GNUC__ < 2 || (__GNUC__ == 2 && __GNUC_MINOR__ < 96)
    #define __builtin_expect(exp,c) (exp)
#endif

#define likely(x)       __builtin_expect(!!(x), 1)
#define unlikely(x)     __builtin_expect(!!(x), 0)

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

#endif /* INCLUDE_BOF_COMMON_H */
