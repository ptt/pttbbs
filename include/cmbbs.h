#ifndef LIBBBS_H_
#define LIBBBS_H_

#include "pttstruct.h" /* for fileheader_t */
#include "cmsys.h"
/* What bof needs of the functions here. */
#include "bof_site.h"
/* The clients of the services (bof/client). */
#include "friend_svc.h"
#include "ipc.h"
#include "person_svc.h"
#include "register_svc.h"
#include "svc.h"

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
/* Of the program: how titles of replies and crossposts start. */
extern char * const str_reply;
extern char * const str_forward;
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
extern boardheader_t *bcache;
#define getbcache(bid) (bcache + bid - 1)
#define getbrt(bid) (&SHM->brt[(bid) - 1])
/* Accounts are named by person ID (userec_t.person_id). */
/* The balance of an account, from person.svc. */
int  moneyof(int id);
#define getbtotal(bid) (getbrt(bid)->total)
/* shm.c: POSIX SHM helpers (with optional CONFIG_HUGEPAGES) and main SHM. */
SHM_t *create_shm(int *is_created);
SHM_t *attach_shm(void);
SHM_t *attach_check_SHM(void);
/* The banner of new connections, of etc/inscreen or a default. */
const char *inscreen_text(void);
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

/* A user_t (board moderators): PERSON_TAG | person ID (old ones, a slot
 * of .PASSWDS, are converted at the upgrade). The person ID of u, 0 if
 * none. */
uint32_t user_person(const user_t *u);
/* Sets u to person (0: nobody). */
void     user_set_person(user_t *u, uint32_t person);
/* The userid of u into buf; 0, or -1 if none. */
int      user_name(const user_t *u, char *buf, size_t sz);

/* passwd: person.svc keeps the records (userec_t). */
/* How accounts verified themselves: an email, a phone. Kept by
 * person.svc; do not change the values. */
typedef enum {
    VMETHOD_UNSET = 0,
    VMETHOD_EMAIL = 1,
    VMETHOD_SMS = 2
} verifydb_vmethod_t;
// The moderators of boards and what the services keep of the account (its
// mail folder, mailbox and read marks) are not changed: callers purge them
// through BoF (bof_purge_person()).
int  purge_user_account(int id, const char *userid, const char *action_tag,
                        uint32_t by, const char *reason);
int  remove_user_account(int id, const char *userid, const char *action_tag,
                         uint32_t by, const char *reason);
int  restore_user_account(int id, const char *userid, uint32_t by);
struct bof_bbs_account_t;
void log_account_event(const char *action, int id, const struct bof_bbs_account_t *a,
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
int store_boardheader(const boardheader_t *bh, int bid);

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

int is_aloha_svc_enabled(void);
int send_aloha_message(int sid, pid_t to_pid, pid_t from_pid, const char *from_id);
int logout_friend_online(userinfo_t *utmp);

/* stat.c */
int StatGetUserDailyPost(const char *userid);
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
/* How many people one mail (or gift of money) may go to. */
#define MAX_MULTILIST           (1500)
/* The daily free mails to others, for mbbsd and the web; stat.svc has the
 * count (StatGetUserDailyMail()). */
int mail_quota_exempt(const char *userid, uint32_t perms);
int mail_daily_free_limit(uint32_t numlogindays);
int mail_max_keep(uint32_t perms, uint32_t exmailbox);
int mail_extra_cost(void);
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

/* gem_path.c */
/* Maps a path of man/ (relative to BBSHOME, or under it) to a root and the
 * path within it. Returns 1 if path is in a gem area, 0 if not (e.g. a post
 * or a mail, which are files). "trash/<root>[/sub]" is the trash of root
 * (root "trash:<root>", see gem_delete()). */
int gem_path_parse(const char *path, char *root, size_t rootsz,
                   char *sub, size_t subsz);

#endif
