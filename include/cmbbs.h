#ifndef LIBBBS_H_
#define LIBBBS_H_

#include "pttstruct.h" /* for fileheader_t */
#include "ipc.h"

/* name.c */
int is_validuserid(const char *id);

/* path.c */
/* XXX set*() all assume buffer size = PATHLEN */
void setdirpath(char *buf, const char *direct, const char *fname);
void setbpath (char *buf, const char *boardname);
void setbfile (char *buf, const char *boardname, const char *fname);
void setbnfile(char *buf, const char *boardname, const char *fname, int n);
void setapath(char *buf, const char *boardname);
void setafile(char *buf, const char *boardname, const char *fname);
void setadir (char *buf, const char *path);
void sethomepath(char *buf, const char *userid);
void sethomedir (char *buf, const char *userid);
void sethomeman (char *buf, const char *userid);
void sethomefile(char *buf, const char *userid, const char *fname);
void setuserhashedfile(char *buf, const char *filename);
int  bpath_to_brdname(const char *path, char *name, size_t sz);
int  bfile_to_brdname(const char *file, char *name, size_t sz);
int  hpath_to_userid(const char *path, char *userid, size_t sz);
// setuserfile

/* scratch.c: files of this process, in tmp/<pid>/ (see DIR_SCRATCH) */
const char *scratch_dir(void);
void scratch_path(char *buf, size_t sz, const char *name);
void scratch_cleanup(void);
/* Removes the scratch of processes gone (BBS start); reports what else is
 * in tmp/. Returns how many were removed. */
int scratch_purge(FILE *report);
/* DIR_SVC_TMP/name, of a service (DIR_SVC_TMP made if needed). */
void svc_tmp_path(char *buf, size_t sz, const char *name);
/* dir/name, dir one of DIR_PURGED_* (made if needed). */
void purged_path(char *buf, size_t sz, const char *dir, const char *name);

/* money.c */
const char* money_level(int money);

/* string.c */  
bool is_valid_brdname(const char *brdname);
bool is_valid_existing_brdname(const char *brdname);
void brdname_community_name(char *buf, size_t size, const char *brdname);
const char *subject_ex(const char *title, int *ptype);
const char *subject(const char *title);

/* time.c */
const char *Now(void);	// m3 flavor time string

/* fhdr_stamp.c */
static inline void fhdr_set_date_tm(fileheader_t *fh, const struct tm *tm) {
    if (tm) {
        int m = (tm->tm_mon + 1) % 100;
        int d = tm->tm_mday % 100;
        snprintf(fh->date, sizeof(fh->date), "%2d/%02d",
                 m < 0 ? 0 : m, d < 0 ? 0 : d);
    } else {
        snprintf(fh->date, sizeof(fh->date), "%*s", (int)sizeof(fh->date) - 1, "");
    }
}

static inline void fhdr_set_date(fileheader_t *fh, time4_t ts) {
    if (time4_gt(ts, 740000000)) {
        struct tm ptime;
        localtime4_r(&ts, &ptime);
        fhdr_set_date_tm(fh, &ptime);
    } else {
        fhdr_set_date_tm(fh, NULL);
    }
}

int stampfile(char *fpath, fileheader_t * fh);
int stampdir(char *fpath, fileheader_t * fh);
int stamplink(char *fpath, fileheader_t * fh);
int stampfile_u(char *fpath, fileheader_t *fh);	// does not zero existing data in fh

/* log.c */
int log_payment(const char *filename, int money, int oldm, int newm,
                       const char *reason, time4_t now);
int log_user_security(const char *user, const char *fmt, ...) GCC_CHECK_FORMAT(2, 3);

/* banip.c */
typedef in_addr_t IPv4;     // derived from in_addr.s_addr
typedef void BanIpList;
const char *in_banip_list(const BanIpList *list, const char *ip);
const char *in_banip_list_addr(const BanIpList *list, IPv4 addr);
BanIpList *load_banip_list(const char *filename, FILE *err);
BanIpList *free_banip_list(BanIpList *list);
BanIpList *cached_banip_list(const char *basefile, const char *cachefile);

/* cache.c */
#define getbcache(bid) (bcache + bid - 1)
#define getbrt(bid) (&SHM->brt[(bid) - 1])
/* Accounts are named by person ID (userec_t.person_id). */
/* The balance of an account, from person.svc. */
int  moneyof(int id);
#define getbtotal(bid) (getbrt(bid)->total)
/* shm.c: POSIX SHM helpers (with optional CONFIG_HUGEPAGES) and main SHM. */
int bbs_shm_open(const char *name, int flags, mode_t mode);
int bbs_shm_unlink(const char *name);
size_t bbs_shm_round(int fd, size_t size);
void *bbs_shm_map(int fd, size_t size, int prot);
SHM_t *create_shm(int *is_created);
SHM_t *attach_shm(void);
SHM_t *attach_check_SHM(void);
#include "person_shm.h"
#include "utmp_shm.h"
#define UTMP_DELETED_BIT (1U << 31)
#define UTMP_ENCODE_NEXT(slot) ((slot) + 1)
#define UTMP_DECODE_SLOT(v) ((int)(((unsigned int)(v) & ~UTMP_DELETED_BIT) - 1))
#define UTMP_IS_DELETED(v) ((((unsigned int)(v)) & UTMP_DELETED_BIT) != 0)
#define UTMP_MARK_DELETED(v) ((int)(((unsigned int)(v)) | UTMP_DELETED_BIT))

void attach_SHM(void);
int get_utmp_slot(const userinfo_t *uentp);
void init_utmp_user(void);
void add_to_utmp_user(int uslot, uint32_t person);
void remove_from_utmp_user(int uslot, uint32_t person);
/* The sessions of a person (person ID): each, or the n-th (from 1). */
int utmp_apply_person(uint32_t person, int (*callback)(userinfo_t *uentp, void *arg), void *arg);
userinfo_t *utmp_person(uint32_t person, int n);
/* The person ID of userid (0: none); rightid as the account spells it. */
int  searchuser(const char *userid, char *rightid);
/* The userid of a person ID, in one of a few static buffers; NULL if none. */
char *getuserid(int id);
userinfo_t *search_ulist_userid(const char *userid);
userinfo_t *search_ulist_userid_pid(const char *userid, pid_t pid);
int  setumoney(int id, int money);
int  deumoney(int id, int money);
int  deumoney_if_enough(int id, int money);
void board_rt_init(void);
/* deumoney() (clamp) or deumoney_if_enough() with a reason (sent along,
 * not kept by person.svc), and the balance before into *before (may be NULL). */
int  deumoney_why(int id, int money, int clamp, const char *reason,
                  int *before);
void touchbtotal(int bid);
void sort_bcache(void);
void reload_bcache(void);
int  num_boards(void);
void addbrd_touchcache(void);
void reset_board(int bid);
int  board_children(int gid, int type, int *out, int max);
int  board_children_raw(int gid, int type, int *out, int max);
void board_set_lastposttime(int bid, time_t t);
int  getbottomtotal(int bid);
int  resolve_board_bottoms(int bid, int32_t out_recs[MAX_BOTTOM_POSTS],
                           int (*save)(int bid, const boardheader_t *bh));
void setbottomtotal(int bid);
int  search_dir_by_stamp_fd(int fd, int total, int hint_idx, char prefix_ch,
                            time4_t target_ts, unsigned int target_hex,
                            int allow_prefix, int required_mode,
                            fileheader_t *out_fh);
int  search_dir_by_stamp_fd_bounded(int fd, int total, int hint_idx, char prefix_ch,
                                     time4_t target_ts, unsigned int target_hex,
                                     int allow_prefix, int required_mode,
                                     fileheader_t *out_fh, int max_backtrack);
int  search_dir_by_aidu_fd(int fd, int total, aidu_t aidu,
                           int required_mode, fileheader_t *out_fh);
int  search_dir_by_aidu_fd_bounded(int fd, int total, aidu_t aidu,
                                   int required_mode, fileheader_t *out_fh,
                                   int max_backtrack);
/* The record of file name filename in list direct, by its AID (see
 * aids.c); its position, or 0. */
int  search_dir_by_filename(const char *direct, const char *filename,
                            fileheader_t *out);
int  search_dir_by_aidu(const char *direct, aidu_t aidu,
                        int required_mode, fileheader_t *out_fh,
                        int source);
int  search_dir_by_aidu_legacy(const char *direct, aidu_t aidu,
                               int required_mode, fileheader_t *out_fh);
/* aids.c */
aidu_t fn2aidu(const char *fn);
char *aidu2aidc(char *buf, aidu_t aidu);
char *aidu2fn(char *buf, aidu_t aidu);
aidu_t aidc2aidu(const char *aidc);
int  search_aidu(const char *bfile, aidu_t aidu, int source);
int  search_aidu_legacy(const char *bfile, aidu_t aidu);
static inline int search_aid(const char *bfile, aidu_t aidu, int source) {
    return search_aidu(bfile, aidu, source);
}
static inline int search_aid_legacy(const char *bfile, aidu_t aidu) {
    return search_aidu_legacy(bfile, aidu);
}
void setbtotal(int bid);
void touchbpostnum(int bid, int delta);
void board_touch_sr(int bid, time_t now_time);
void board_touch_perm(int bid, time_t now_time);
// Changes whenever the search results cached for the board expire.
#define board_sr_version(bid) (getbrt(bid)->SRexpire)
int  getbnum(const char *bname);
int  getbnum_by_community_name(const char *bname);
char *board_format_moderators(const boardheader_t *bh, char *buf, size_t buflen);
int does_board_have_bm(const boardheader_t *bp);
#define does_board_have_public_bm does_board_have_bm
void reset_max_user(void);
void reload_pttcache(void);
void resolve_garbage(void);
int reload_today_is(int hour);
void hbflreload(int bid);
int is_hidden_board_friend(int bid, uint32_t person);

/* passwd: person.svc keeps the records (userec_t). */
void userec_copy_registration(userec_t *dst, const userec_t *src);
void userec_copy_settings(userec_t *dst, const userec_t *src);
void userec_copy_counters(userec_t *dst, const userec_t *src);
void userec_mem_to_storage(userec_t *u);
/* register.svc: the codes mailed to verify an email (purpose: register,
 * contact, verify, unlock or confirm). -1 with register_svc_last_error(), e.g.
 * bbs_wrong_code, bbs_code_expired, bbs_too_many_tries, bbs_rate_limited. */
const char *register_svc_last_error(void);
int register_svc_email_send(const char *purpose, uint32_t person, const char *ip,
                            const char *email, char *ticket, size_t ticketsz);
/* etc/email/contact, etc/email/auto_approve: whether email may be a
 * contact email, and whether it approves the account. */
int register_svc_email_policy(const char *email, bool *contact, bool *auto_approve);
int register_svc_email_resend(const char *ticket);
int register_svc_email_check(const char *ticket, const char *code, uint32_t *person);
/* /recover: a code for a new password, mailed only if the account verified
 * the email (the reply is the same either way); the IDs of an email. */
int register_svc_recover_send(const char *userid, const char *email, const char *ip,
                              char *ticket, size_t ticketsz);
int register_svc_forgot_id(const char *email, const char *ip);
/* SMS (USE_SMS_VERIFICATION): the status of person ("none", "pending
 * <session>" or "expired <days>"), a code sent to phone (09...), its check. */
int register_svc_sms_status(uint32_t person, char *out, size_t outsz);
int register_svc_sms_send(uint32_t person, const char *ip, const char *phone,
                          char *session, size_t sessionsz);
int register_svc_sms_check(uint32_t person, const char *code);
#define REGISTER_TICKET_SIZE (64)

/* person.svc: -1 with person_svc_last_error() (a Lemmy error name). */
void person_svc_set_socket(const char *path);
const char *person_svc_last_error(void);
int  person_svc_register(const userec_t *u, const char *ip, uint32_t *person_id);
int  person_svc_set_password(uint32_t person_id, const char *userid, const char *fhash,
                             const char *bhash);
/* Money: -1 if no answer; a short debit without clamp is
 * -1 with bbs_insufficient_money. */
int  person_svc_money(uint32_t person_id, int64_t *balance);
int  person_svc_add_money(uint32_t person_id, int64_t delta, int clamp,
                          const char *reason, int64_t *before, int64_t *after);
int  person_svc_set_money(uint32_t person_id, int64_t balance, const char *reason);
/* Takes debit from one account and gives credit to each of n others, in one
 * write; before and after (n + 1 each, may be NULL) get the balances, of
 * from first. */
int  person_svc_transfer(uint32_t from, int64_t debit, const uint32_t *to, int n,
                         int64_t credit, const char *reason, int64_t *before,
                         int64_t *after);
/* Changes the money, moderation and activity counters of an account at once:
 * deltas, then the values of the fields in set. On success u (may be NULL)
 * gets the counters as they are now. */
typedef struct person_adjust_t {
    int64_t money;
    int clamp;                  /* a short debit takes the balance to 0 */
    int badpost, vl_count;
    int64_t numposts, numlogindays;
    unsigned set;               /* PERSON_SET_* */
    int64_t money_v;
    int badpost_v, vl_count_v;
    int64_t numposts_v, numlogindays_v;
    time_t timeviolatelaw, timeremovebadpost, lastlogin, lastseen;
    const char *lasthost;
} person_adjust_t;
#define PERSON_SET_MONEY             (1u << 0)
#define PERSON_SET_BADPOST           (1u << 1)
#define PERSON_SET_VL_COUNT          (1u << 2)
#define PERSON_SET_NUMPOSTS          (1u << 3)
#define PERSON_SET_NUMLOGINDAYS      (1u << 4)
#define PERSON_SET_TIMEVIOLATELAW    (1u << 5)
#define PERSON_SET_TIMEREMOVEBADPOST (1u << 6)
#define PERSON_SET_LASTLOGIN         (1u << 7)
#define PERSON_SET_LASTSEEN          (1u << 8)
#define PERSON_SET_LASTHOST          (1u << 9)
int  person_svc_adjust(uint32_t person_id, const person_adjust_t *a, const char *reason,
                       userec_t *u, int64_t *money_before);
/* The registration (verification) of an account: the fields in set
 * (PERSON_REG_*) and the permission bits, changed at once. */
typedef struct person_registration_t {
    unsigned set;
    const char *email, *justify, *realname, *address, *career;
    uint8_t ua_version;
    uint32_t perm_set, perm_clear;
} person_registration_t;
#define PERSON_REG_EMAIL      (1u << 0)
#define PERSON_REG_JUSTIFY    (1u << 1)
#define PERSON_REG_REALNAME   (1u << 2)
#define PERSON_REG_ADDRESS    (1u << 3)
#define PERSON_REG_CAREER     (1u << 4)
#define PERSON_REG_UA_VERSION (1u << 6)
// The email was verified: it becomes the account's for good.
#define PERSON_REG_EMAIL_VERIFIED (1u << 7)
int  person_svc_set_registration(uint32_t person_id, const person_registration_t *r,
                                 const char *reason, uint32_t *level_after);
/* The personal settings and BBS extra of an account: the fields in set
 * (PERSON_ST_*), the flags, and deltas (results below 0 are 0), at once. */
typedef struct person_settings_t {
    unsigned set;
    const char *nickname, *myangel;
    uint32_t uflag_set, uflag_clear, loginview;
    uint8_t show_nsfw, signature, comment_theme, pager, invisible;
    time_t timesetangel, timeplayangel;
    uint16_t chess_elo_rating;
    int exmailbox, five[3], chc[3];     /* deltas; chess: win, lose, tie */
} person_settings_t;
#define PERSON_ST_NICKNAME      (1u << 0)
#define PERSON_ST_LOGINVIEW     (1u << 1)
#define PERSON_ST_SIGNATURE     (1u << 2)
#define PERSON_ST_COMMENT_THEME (1u << 3)
#define PERSON_ST_PAGER         (1u << 4)
#define PERSON_ST_INVISIBLE     (1u << 5)
#define PERSON_ST_MYANGEL       (1u << 6)
#define PERSON_ST_TIMESETANGEL  (1u << 7)
#define PERSON_ST_TIMEPLAYANGEL (1u << 8)
#define PERSON_ST_ELO           (1u << 9)
#define PERSON_ST_SHOW_NSFW     (1u << 10)
int  person_svc_set_settings(uint32_t person_id, const person_settings_t *s);
/* Sets and clears permission bits at once; -1 if no answer. */
int  person_svc_perms(uint32_t person_id, uint32_t set, uint32_t clear,
                      const char *reason, uint32_t *before, uint32_t *after);
/* The counters of an account as person.svc keeps them, into u. */
int  person_svc_counters(uint32_t person_id, userec_t *u);
/* Blocked person names of person_id (from person.svc); returns count or -1. */
int  person_svc_blocks(uint32_t person_id, char names[][IDLEN + 1], int max);
/* Blocks (block != 0) or unblocks (0) target_id for person_id; 0 or -1. */
int  person_svc_block(uint32_t person_id, uint32_t target_id, int block);
/* The account as backup (a record of it) has it, but password and 2FA. */
int  person_svc_restore(uint32_t person_id, const userec_t *backup);
int  person_svc_set_2fa(uint32_t person_id, uint8_t mode);
/* A new secret (base32) and n backup codes, in mode (0: not on yet). */
int  person_svc_enable_2fa(uint32_t person_id, uint8_t mode, const char *secret,
                           const char *const *codes, int n);
/* A TOTP or backup code (used up then); -1 with incorrect_totp_token. */
int  person_svc_verify_2fa(uint32_t person_id, const char *code);
int  person_svc_change_role(uint32_t person_id, uint32_t set, uint32_t clear,
                            uint32_t *after);
int  person_svc_purge(uint32_t person_id, const char *userid, const char *kind,
                      uint32_t by, const char *reason, char **archive);
// 0: no account but person_id (0: none) has or had userid; 1: taken;
// 2: looks like another's (1/l, 0/O, ...); -1.
int  person_svc_name_available(const char *userid, uint32_t person_id);
/* 1 if the account is inactive (not used for long: unlock by a code to its
 * email, or a sysop), 0 if not, -1 if it cannot be told. */
int  person_svc_inactive(uint32_t person_id);
int  person_svc_unlock(uint32_t person_id, const char *by);
// 0: account person_id (0: a new one) may verify email; 1: another's;
// 2: blocked; -1.
int  person_svc_email_available(const char *email, uint32_t person_id);
/* The accounts that ever verified email (at most max), oldest first; how
 * many, or -1. *blocked: no new account may verify it. */
typedef struct {
    uint32_t person;
    char     userid[IDLEN + 1];
    int64_t  time;      // first verified
    int      current;   // still its contact email
    int      deleted;
} person_email_user_t;
int  person_svc_email_users(const char *email, person_email_user_t *u, int max,
                            int *blocked);
/* What a sysop decided (PERSON_RENAME_*): the new userid may look like
 * another's; the old one is given up for others. */
#define PERSON_RENAME_LOOKALIKE 1
#define PERSON_RENAME_RELEASE   2
int  person_svc_rename(uint32_t person_id, const char *from, const char *to,
                       int flags);
/* How accounts verified themselves: an email, a phone. Kept by
 * person.svc; do not change the values. */
typedef enum {
    VMETHOD_UNSET = 0,
    VMETHOD_EMAIL = 1,
    VMETHOD_SMS = 2
} verifydb_vmethod_t;
#define PERSON_VERIFY_KEY_MAX 160
typedef struct {
    uint32_t person;
    int32_t  method;
    int64_t  time;
    int      deleted;   // the account (person_svc_verified_by())
    char     key[PERSON_VERIFY_KEY_MAX + 1];
} person_verification_t;
/* Records that person_id verified key by method at t (0: now); key "":
 * forgets it. 0 or -1. */
int  person_svc_verify_set(uint32_t person_id, int32_t method, const char *key,
                           int64_t t);
/* What person_id verified (person_svc_verified_by(): the accounts that
 * verified key by method), at most max; how many, or -1. */
int  person_svc_verifications(uint32_t person_id, person_verification_t *v,
                              int max);
int  person_svc_verified_by(int32_t method, const char *key,
                            person_verification_t *v, int max);
/* Telnet logins: PERSON_LOGIN_OK (person_id set), PERSON_LOGIN_2FA
 * (a code to check with the nonce), or -1 (incorrect_login,
 * incorrect_totp_token, bbs_account_locked, not_logged_in, or
 * bbs_person_unavailable). */
#define PERSON_LOGIN_OK  1
#define PERSON_LOGIN_2FA 2
int  person_svc_check_login(const char *userid, const char *password,
                            const char *ip, uint32_t *person_id,
                            char *nonce, size_t nonce_sz);
int  person_svc_check_totp(const char *nonce, const char *code, uint32_t *person_id);
/* The account of a person, deleted too (-1: not an account, or no answer). */
int  person_svc_person(uint32_t person_id, uint32_t *firstlogin,
                       char *name, size_t name_sz, int *deleted);
/* The record of account person_id as stored (no conversion); 0 or -1. */
int  person_svc_account(uint32_t person_id, userec_t *u);
/* How long a call waits for the whole reply (ms <= 0: the default, 5s). */
void person_svc_set_timeout_ms(int ms);
/* 0 if person.svc answers. */
int  person_svc_ping(void);
/* Registration forms (PERM_ACCEPTED manual review) kept by person.svc. */
int  person_svc_regform_submit(uint32_t person_id, const char *realname,
                               const char *career, const char *address,
                               const char *email, const char *lasthost,
                               int living_in_tw);
int  person_svc_regform_count(void);
int  person_svc_regform_pending(uint32_t person_id);
typedef struct {
    uint32_t app_id;
    uint32_t person_id;
    char     realname[64];
    char     career[128];
    char     address[168];
    char     email[EMAILSZ + 1];
    char     lasthost[IPV4LEN + 1];
} person_regform_t;
int  person_svc_regform_get(uint32_t person_id, person_regform_t *out);
int  person_svc_regform_get_any(uint32_t person_id, person_regform_t *out);
/* Drops the pending form, if any, without telling the person. To approve or
 * deny it: bofsvc_review_regform(). */
int  person_svc_regform_delete(uint32_t person_id, uint32_t admin_id);
int  person_svc_regform_list_ids(char userids[][IDLEN + 1], int max);
/* For programs that act on accounts: exits unless the person SHM is built
 * and person.svc answers, as attach_SHM() exits without SHM; then "not
 * found" means the account is gone, not that person.svc is down. */
void require_person_svc(void);
/* Up to max accounts from person from on (as stored), with their IDs;
 * returns how many (0: no more), or -1. */
int  person_svc_list_accounts(uint32_t from, int max, uint32_t *ids, userec_t *recs);
// The moderators of boards and what the services keep of the account (its
// mail folder, mailbox and read marks) are not changed: callers purge them
// through BoF (bof_bbs_purge_person()).
int  purge_user_account(int id, const char *userid, const char *action_tag,
                        uint32_t by, const char *reason);
void log_account_event(const char *action, int id, const userec_t *u,
                       const char *from);
/* The record of account id (zeros, 0 if there is none; -1 on errors). */
int  passwd_query (int id, userec_t *buf);
/* The record of userid; its person ID, or -1. */
int  passwd_load_user(const char *userid, userec_t *buf);
/* Every account in the order of its slot (*id: its person ID), from
 * person.svc: 1, 0 at the end, -1 on errors. passwd_apply() gives the same
 * to fptr. */
typedef struct passwd_iter_t passwd_iter_t;
passwd_iter_t *passwd_iter_open(void);
int  passwd_iter_next(passwd_iter_t *it, int *id, userec_t *u);
void passwd_iter_close(passwd_iter_t *it);
int  passwd_apply (void *data, int (*fptr)(void *, int, userec_t *));
int passwd_fast_apply(void *ctx, int(*fptr)(void *ctx, int, userec_t *));
int  is_bcrypt_hash(const char *hash);
int  checkuser_passwd(const userec_t *u, char *test);
void setuser_passwd(userec_t *u, const char *plain);
void logattempt   (const char *uid, char type, time4_t now, const char *fromhost);
/* A login of uid, in its logins.recent. */
void log_recent_login(const char *uid, time4_t when, const char *from);
/* A login on the web: logins.recent and usies, making the home if needed. */
void log_web_login(const char *uid, time4_t when, const char *from);
const char *genpasswd(const char *pw);

/* filehdr.c */
void fileheader_storage_to_mem(fileheader_t *fh, size_t count);
void fileheader_mem_to_storage(fileheader_t *fh);
int read_fileheader(int fd, fileheader_t *fh);
int write_fileheader(int fd, const fileheader_t *fh);
int get_fileheaders_keep(const char *fpath, fileheader_t *rptr, int id, size_t number, int *fd);
int get_fileheaders(const char *fpath, fileheader_t *rptr, int id, size_t number);
#define get_fileheader(fpath, rptr, id) get_fileheaders(fpath, rptr, id, 1)
#define get_fileheader_keep(fpath, rptr, id, fd) get_fileheaders_keep(fpath, rptr, id, 1, fd)
int append_fileheader(const char *fpath, const fileheader_t *record);
int modify_fileheader(const char *fpath, const fileheader_t *rptr, int id);
int substitute_fileheaders(const char *fpath, const fileheader_t *rptr, size_t count, int id);
int apply_fileheader(const char *fpath, int (*fptr)(void *item, void *optarg), void *arg);
int substitute_ref_record(const char *direct, fileheader_t *fhdr, int ent);
int substitute_fileheader(const char *dir_path, const void *srcptr, const void *destptr, int id);
int delete_fileheader(const char *dir_path, const void *rptr, int id);
int is_valid_fileheader(const fileheader_t *fhdr);

/* boardhdr.c */
void boardheader_storage_to_mem(boardheader_t *bh, size_t count);
void boardheader_mem_to_storage(boardheader_t *bh);
int get_boardheader(boardheader_t *bh, int bid);
int get_boardheader_by_name(boardheader_t *bh, const char *brdname);
int modify_boardheader(const boardheader_t *bh, int bid);
int modify_boardheader_texts(const boardheader_t *bh, int bid, const char *title,
                             const char *notes);

/* boardlinks.c */
int board_links_load(const char *path, board_link_t *out, int max);
int board_links_save(const char *path, const board_link_t *links, int count);
int board_links_add(int group_bid, int target_bid, int64_t created_at);
int board_links_delete(int group_bid, int target_bid);
int board_links_remove_board(int bid, int *removed_targets, int *removed_groups);

/* search.c */
#define MAX_SEARCH_PREDICATES   8
#define SEARCH_SVC_WINDOW_SIZE  4096
#define SEARCH_SVC_MAGIC        0x53524348U
#define SEARCH_AID_MAGIC        0x53414944U
#define SEARCH_INVAL_MAGIC      0x53494E56U

typedef struct fileheader_predicate_t {
    int32_t mode;
    char keyword[TTLEN + 1];
    int32_t score;
    int32_t money;
    int32_t comments;
} fileheader_predicate_t;

int match_fileheader_predicate(const fileheader_t *fh, void *arg);

int search_svc_connect(void);
int search_svc_io(int fd, void *buf, size_t len, int is_write);
int search_svc_invalidate(const char *direct, int bid);

#define SEARCH_HINT_MAGIC   0x53484E54   /* "SHNT" */

enum {
    HINT_TYPE_POST    = 1,
    HINT_TYPE_COMMENT = 2,
    HINT_TYPE_DELETE  = 3,
};

typedef struct {
    uint32_t     magic;
    int32_t      type;
    int32_t      bid;
    int32_t      recno;
    uint64_t     aidu;
    int32_t      data;
    fileheader_t fh;
    char         direct[256];
} PACKSTRUCT search_hint_req_t;

int search_svc_hint_post(const char *direct, int bid, int recno, aidu_t aidu, const fileheader_t *fh);
int search_svc_hint_comment(const char *direct, int bid, int recno,
                            const fileheader_t *fh);
int search_svc_hint_delete(const char *direct, int bid, int recno, aidu_t aidu);
enum {
    SEARCH_SRC_UNKNOWN     = 0,
    SEARCH_SRC_MBBSD_HASH  = 1, /* mbbsd '#' command (user / app / bot AID lookup) */
    SEARCH_SRC_MBBSD_SR    = 2, /* mbbsd select_read (title, author, mark, score search) */
    SEARCH_SRC_MBBSD_LUA   = 3, /* mbbsd bbslua banner / dynamic template */
    SEARCH_SRC_BOARDD_WEB  = 4, /* web / boardd query */
    SEARCH_SRC_EXTERNAL    = 5, /* external maintenance tools / scripts */
};

int search_predicates_local(const char *direct,
                            const fileheader_predicate_t *preds, int num_preds,
                            int offset, int limit,
                            int32_t *out_indices, int *out_total);

int search_predicates_window(const char *direct, int bid,
                             const fileheader_predicate_t *preds, int num_preds,
                             int offset, int limit,
                             int32_t *out_indices, int *out_total,
                             int source);

int search_predicates_window_legacy(const char *direct, int bid,
                                    const fileheader_predicate_t *preds, int num_preds,
                                    int offset, int limit,
                                    int32_t *out_indices, int *out_total);

/* utmp snapshot */
enum {
    UTMP_SORT_NONE = 0,
    UTMP_SORT_USERID = 1,
    UTMP_SORT_FROM = 2,
};
int *get_utmp_snapshot(int *out_count);
int refresh_utmp_snapshot(int *slots);
void sort_utmp_snapshot(int *slots, int count, int sort_type);
void free_utmp_snapshot(int *slots);

/* message.c */
int chatmsg_send(int uslot, pid_t to_pid, pid_t from_pid, const char *from_id,
                 const char *msg, int msgmode);
int chatmsg_send_full(int uslot, pid_t to_pid, pid_t from_pid, int from_uslot,
                      const char *from_id, const char *msg, int msgmode);

/* friend.c */
int is_aloha_svc_enabled(void);
int send_aloha_message(int sid, pid_t to_pid, pid_t from_pid, const char *from_id);
int friend_svc_login(const char *userid, pid_t pid, int sid);
int friend_svc_logout(const char *userid, pid_t pid);
int friend_svc_reload(const char *userid);
int friend_svc_sync(const char *userid, uint32_t person, pid_t pid, int sid);
int friend_svc_hbfl_reload(int bid);
int friend_svc_is_hidden_board_friend(int bid, uint32_t person);
int logout_friend_online(userinfo_t *utmp);

/* stat.c */
int StatGetUserDailyPost(const char *userid);

/* ipc.c */
typedef void (*ipc_reconnect_cb_t)(int new_fd);
int  ipc_get_fd(void);
int  ipc_is_connected(void);
int  ipc_connect(void);
void ipc_disconnect(void);
void ipc_set_reconnect_callback(ipc_reconnect_cb_t cb);
int  ipc_reconnect_enabled(void);
int  ipc_try_reconnect(void);
int  ipc_check_reconnect(void);
int  ipc_register(const char *userid, pid_t pid, int uslot);
int  ipc_chatmsg_send(const char *to_userid, pid_t to_pid, uint32_t to_person,
                      uint32_t flags, const char *from_userid, pid_t from_pid, int from_uslot,
                      int msgmode, const char *text);
int  ipc_talk_send(const char *to_userid, const char *from_userid,
                   pid_t from_pid, int from_uslot, int sig, int is_urgent);
int  ipc_chat_connect(void);
int  ipc_sub(uint32_t bid, aidu_t aid);
int  ipc_unsub(uint32_t bid, aidu_t aid);
int  ipc_pub(uint32_t bid, aidu_t aid, const char *text, uint64_t fsize);
int  ipc_chess_create_session(const char *caller, const char *callee, int sig);
int  ipc_chess_join_session(const char *callee, const char *caller);
int  ipc_read_packet(int fd, ipc_hdr_t *hdr, void *payload_buf, size_t bufsz);
int  ipc_has_pending(void);
int StatIncUserDailyPost(const char *userid);
int StatGetUserDailyMail(const char *userid);
int StatAddUserDailyMail(const char *userid, int count);
int StatGetUserDailySong(const char *userid);
int StatIncUserDailySong(const char *userid);

int StatGetDailyPost(void);
int StatIncDailyPost(void);
int StatGetDailyMail(void);
int StatAddDailyMail(int count);
int StatGetDailySong(void);
int StatIncDailySong(void);

/* userinfo.c */
void userlevel_str(uint32_t level, char buf[33]);
void user_flags_str(const userec_t *u, char *buf, size_t sz);

/* cgo.c */
const char *get_bbshome(void);
const char *get_dir_svc_tmp(void);
unsigned int get_person_by_userid(const char *userid);
int get_userid_by_person(unsigned int person, char *buf, int sz);
int get_ushm_size(void);
int get_online_session(int uslot, int *out_pid, unsigned int *out_person, char *out_userid);
int set_online_session_friends(int uslot, int expected_pid, unsigned int expected_person,
                               const unsigned int *entries, int count);
int get_online_session_detail(int uslot, int *out_pid, unsigned int *out_person, char *out_userid,
                              int *out_friendtotal,
                              unsigned int *out_friend_online, int max_online);
int get_max_board(void);
int get_num_boards(void);
int get_board_info(int bid, char *out_brdname, unsigned int *out_brdattr);
int get_last_post_times(uint32_t *out, int max);
int get_board_nuser(int bid);
int get_board_bid(const char *brdname);
int get_hbfl_generation(void);
int bump_hbfl_generation(void);
void set_hbfl_generation(int gen);
int get_storage_is_big5(void);
int get_mb_is_big5(void);
const char *get_myhostname(void);
const char *get_relay_server(void);
const char *get_bbsname(void);
const char *get_bbsename(void);

/* utmp / cgo */
typedef struct {
    int slot;
    int pid;
    unsigned int person;
    char userid[IDLEN + 1];
    time_t lastact;
    int idle_sec;
    int friendtotal;
    int mode;
    int brc_id;
    int is_userid_valid;
    int user_exists;
} cgo_utmp_candidate_t;

void utmp_update(void);
void get_utmp_status(time_t *out_uptime, int *out_number, int *out_busystate, int *out_needupdate);
void reset_utmp_busystate(void);
int get_utmp_busystate(void);
void set_utmp_busystate(int val);
int get_utmp_needupdate(void);
void set_utmp_needupdate(int val);
int get_utmp_number(void);
int get_hotboards(int *out_bids, int max_boards);
void purge_utmp_slot(int uslot);
int fix_utmp_user_table(void);
void rebuild_utmp_user(void);
int get_utmp_candidates(cgo_utmp_candidate_t *out_candidates, int max_candidates, int *out_count);

/* 2fa */
int user_load_2fa(const char *userid, user_2fa_t *totp);
int user_save_2fa(const char *userid, const user_2fa_t *totp);
int user_delete_2fa(const char *userid);
int user_verify_2fa_or_backup(const char *userid, const char *input_code);

/* mail.c */
#define MAILER_IN_PATH      BBSHOME "/run/mailer.svc.in.sock"
#define MAILER_OUT_PATH     BBSHOME "/run/mailer.svc.out.sock"
int mail_internet(const char *fpath, const char *title, const char *rcpt,
                  const char *from);
int mail_ziphome(const char *userid, const char *rcpt);
int get_mail_user(const char *userid, char *out_userid, int *out_rejects);
int get_user_firstlogin(const char *userid, uint32_t *out_firstlogin);

/* userlist.c */
int userlist_parse(const char *line, char *userid, size_t sz,
                   uint32_t *firstlogin, const char **desc);
int userlist_valid(const char *userid, uint32_t firstlogin);
void userlist_format(char *buf, size_t sz, const char *userid,
                     uint32_t firstlogin, const char *desc);
int userlist_has(const char *fpath, const char *userid);
int userlist_listed(const char *fpath, const char *userid);
int deliver_home_mail(const char *userid, const char *owner, const char *title,
                      const char *content, size_t len);
/* A mail being written to a mailbox, see home_mail_begin(). */
typedef struct {
    char userid[IDLEN + 1];
    char fpath[PATHLEN];
    fileheader_t fh;
    FILE *fp;
} home_mail_t;
FILE *home_mail_begin(home_mail_t *hm, const char *userid);
int home_mail_close(home_mail_t *hm);
int home_mail_end(home_mail_t *hm, const char *owner, const char *title,
                  int filemode);

/* lottery.c: the files of a board lottery */
/* ticket.items' price, or 0 if missing or outside the allowed range */
int lottery_price(const char *brdname);
int lottery_parse_header(const char *line, unsigned *gen, int64_t *end);
time_t lottery_end(const boardheader_t *bh);
int lottery_has_bets(const char *brdname);
/* The flock a draw holds on ticket.end.lock: an fd to keep, or -1 */
int lottery_lock_draw(const char *brdname);
/* Whether ticket.end.lock was left by a draw that died */
int lottery_draw_stuck(const char *brdname);
/* Puts such a ticket.end.lock back as ticket.end, to draw again. 0, or -1 */
int lottery_unstick_draw(const char *brdname);

/* svc.c */
#define SVC_CONNECT_TIMEOUT_US  10000  /* 10ms */
#define SVC_READ_TIMEOUT_MS     50     /* 50ms */

int svc_connect(const char *sock_path);
int svc_write(int fd, const void *buf, size_t len);
int svc_read(int fd, void *buf, size_t maxlen, int timeout_ms);
int svc_request(const char *sock_path, const char *req, char *resp, size_t resp_size);

#endif
