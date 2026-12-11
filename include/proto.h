#ifndef INCLUDE_PROTO_H
#define INCLUDE_PROTO_H

#include "osdep.h"
#include "psb.h"

/* What a reply quotes: the original, and its author for when the header
 * of the original does not say. */
typedef struct edit_quote_t {
    const char *file;
    const char *author;
} edit_quote_t;

/* admin */
int m_mod_board(char *bname);
int m_newbrd(int whatclass, int recover);
int m_user(void);
int user_info_admin(const char *userid);
void board_enable_moderator_perms(const boardheader_t *bh);
int search_user_bypwd(void);
int search_user_bybakpwd(void);
int m_board(void);
int m_register(void);
int cat_register(void);
unsigned int setperms(unsigned int pbits, const char * const pstring[]);
void setup_man(const boardheader_t * board, const boardheader_t * oldboard);
void delete_board_link(boardheader_t *bh, int bid);
int group_exists(int gid);
int make_board_link(const char *bname, int gid);
int make_board_link_interactively(int gid);
void test_banip_conf(const char *filename);

/* angel */
int a_changeangel(void);
int angel_check_master(void);
int a_angelmsg(void);
int a_angelmsg2(void);
int a_angelreport(void);
int a_angelreload(void);

void angel_register_new(const char *userid);
void angel_log_order_song(const char *angel_nick);
const char *angel_order_song(char *receiver, size_t sz_receiver);
void CallAngel(void);
void angel_toggle_pause();
void angel_load_my_fullnick(char *buf, int szbuf); // full nick!
void angel_init_hooks(void);
const char *angel_get_nick();
void pressanykey_or_callangel(void) EXCLUDES_ABORT_BLOCK;
#define PRESSANYKEY() pressanykey_or_callangel()

/* gem */
int a_menu(const char *maintitle, const char *path, int lastlevel, int lastbid,
           char *trans_buffer, const char *backup_dir);
int a_menu_at(const char *maintitle, const char *path, int lastlevel,
              int lastbid, const char *backup_dir, int at);
void a_copyitem(const char* fpath, const char* title, const char* owner, int mode);
int Announce(void);
/* A file a_menu() left in trans_buffer: removed if it is a copy of this
 * process (not the shared cache of gem.svc). */
void gem_tmp_release(const char *path);

/* acl */
time_t is_user_muted_by_board(const char *user, const char *board);
time_t is_muted_by_board(const char *board);
int mute_user_for_board(const char *user, const char *board, time_t expire,
                        const char *reason, const struct bof_modlog_t *log);
int edit_muted_list_for_board(const char *board);
int edit_user_acl_for_board(const char *uid, const char *board);
/* Modlog (管理紀錄): see docs/modlog.md */
#define MODLOG_REASON_LEN (50)
// Records are built with bof_modlog_*() (bof.h); these write them as the
// current user.
void modlog(const char *bname, const char *reason, const bof_modlog_t *m);
// The current user as the actor of bof calls on the board: the account, and
// how it is shown in the modlog; police: for actions also recorded in
// BN_POLICELOG.
bof_actor_t mbbsd_actor(const char *bname, bool police);
// The current user as the actor of what any user does (posting, commenting):
// the account, without a role for the modlog.
bof_actor_t mbbsd_user_actor(void);
const char *bof_fail_msg(const char *msg);
// The current user as a person for the rules bof keeps (bof_bbs_can_*()),
// from the account in memory.
bof_person_t mbbsd_person(void);
void modlog_police(const char *bname, const char *reason, const bof_modlog_t *m);
int modlog_ask_reason(const char *bname, int y, char *reason, size_t sz) EXCLUDES_ABORT_BLOCK;
int modlog_police_ask_reason(const char *bname, int y, char *reason, size_t sz) EXCLUDES_ABORT_BLOCK;
int modlog_ask_reason_list(const char *bname, int y, char *reason, size_t sz,
                           const char *title, const char *fn,
                           const char * const *defaults,
                           int ndefaults) EXCLUDES_ABORT_BLOCK;
int modlog_preview(int y, const char *bname, const char *reason,
                   const bof_modlog_t *m);
int modlog_police_preview(int y, const char *bname, const char *reason,
                          const bof_modlog_t *m);
int modlog_form(const char *bname, const char *title);
int modlog_view(const char *bname, int secure);
int modlog_edit(const char *bname);

/* assess */
int inc_badpost(const char *, int num);
void apply_badpost(const char *userid, const fileheader_t *fhdr, const char *newpath, const char *reason);
int reassign_badpost(const char *userid);

/* bbs */
int is_file_owner(const fileheader_t *, const userec_t*);
int board_lists_comments(int bid);
int post_list_shows_comments(void);
int is_file_owner_id(const fileheader_t *fhdr, const char *userid);
int get_post_author_uid(const fileheader_t *fhdr);
void delete_allpost(const char *userid);
int mail_removed_post(const char *author, const char *bname, const char *title, const char *reason, const char *path);
int cmpfowner(fileheader_t *fhdr);
int b_note_edit_bname(int bid);
int Read(void);
int ReadBoard(const char *bname);
int CheckPostPerm(void);
void check_new_perm(void);
int CheckPostRestriction(int);
void do_reply_title(int row, const char *title, const char *prefix, char *result, int len) EXCLUDES_ABORT_BLOCK;
void outgo_post(const fileheader_t *fh, const char *board, const char *userid, const char *username);
int edit_title(int ent, fileheader_t *fhdr, const char *direct);
int whereami(void);
void set_board(void);
int do_post(int edflags, const edit_quote_t *quote);
// Deletes (or, for moderators, removes) a post with the usual forms.
int bbs_remove_post(int ent, fileheader_t *fhdr, char *direct);
int ReadSelect(void);
int enter_digest_at(const char *name);
int does_board_have_bm(const boardheader_t *bp);
#define does_board_have_public_bm does_board_have_bm
int check_title_change_fee(const fileheader_t *fhdr, const char *new_title);
int do_limitedit(int ent, fileheader_t * fhdr, const char *direct);
void editLimits(unsigned char *plogins, unsigned char *pbadpost,
                const char *notice);
char *get_board_restriction_reason(int bid, size_t sz_msg, char *msg);
void log_crosspost_in_allpost(const char *brd, const fileheader_t *postfile);
int crosspost_target_ok(int bid, const char *bname);
int crosspost_denied(int bid, const char *fname, int xbid);

/* board */
#define setutmpbid(bid) currutmp->brc_id=bid;
int is_readonly_board(const char *bname);
int board_enterable(const char *boardname);
int enter_board(const char *boardname);
int HasBoardPerm(boardheader_t *bptr);
int BoardPermNeedsSysopOverride(boardheader_t *bptr);
int groupop_covers(int bid);
int groupop_leads(int bid);
int groupop_may_edit(int bid, int mode);
void groupop_set_board(int bid);
int groupop_save(void);
void groupop_restore(int saved);
void save_brdbuf(void);
void init_brdbuf(void);
int b_config();
int b_quick_acl(int ent, fileheader_t * fhdr, const char *direct);
// Board Selections
int New(void);
int Favorite(void);
int Class(void);
int TopBoards(void);

/* brc */
int brc_initialize(void);
void brc_finalize(void);
int brc_initial_board(const char *boardname);

// v3 api: add 'modified' tag
int brc_unread(int bid, const char *fname, time4_t modified);
int brc_unread_time(int bid, time4_t ftime,time4_t modified);
int brc_search_read(int bid, time4_t ftime, int forward, time4_t *result);
void brc_addlist(const char* fname, time4_t modified);
void brc_update(void);
void brc_toggle_all_read(int bid, int is_all_read);
void brc_toggle_read(int bid, time4_t newtime);

/* cache */
unsigned int getutmpmode(void);
void setutmpmode(unsigned int mode);
void purge_utmp(userinfo_t *uentp);
void getnewutmpent(const userinfo_t *up);
int  apply_ulist(int (*fptr)(const userinfo_t *));
char*getuserid(int num);
int  getuser(const char *userid, userec_t *xuser);
int searchnewuser(int mode);
int count_logins(int uid, int show);
void invalid_board_permission_cache(const char *board);
int save_board_header(int bid, const boardheader_t *bh);
int save_board_header_sys(int bid, const boardheader_t *bh);
int create_board_header(int bid, const boardheader_t *bh);
int is_board_moderator(int);
int apply_boards(int (*func)(boardheader_t *));
int haspostperm(const char *bname);
const char *postperm_msg(const char *bname);
const char *muted_msg(const char *bname);

/* cal */
const char* money_level(int money);
int pay(int money, const char *item, ...) GCC_CHECK_FORMAT(2,3); 
int pay_if_enough(int money, const char *item, ...) GCC_CHECK_FORMAT(2,3);
int pay_as_uid(int uid, int money, const char *item,...)GCC_CHECK_FORMAT(3,4);
/* The mode lock (currutmp->lockmode), which keeps a game, the lottery or a
 * song order from being entered twice at once, as a capability for the
 * analysis (thread_safety_analysis.h): lockutmpmode() takes it when it
 * returns 0 and unlockutmpmode() releases it, so a way out that keeps it,
 * or a release of one not taken (perhaps a caller's), doesn't compile.
 * Nothing refers to the object at run time. */
struct TSA_CAPABILITY("mode lock") utmp_mode_lock_cap { int unused; };
extern struct utmp_mode_lock_cap utmp_mode_lock;
int lockutmpmode(int unmode, int state) TSA_TRY_ACQUIRE(0, utmp_mode_lock)
    EXCLUDES_ABORT_BLOCK;
int unlockutmpmode(void) TSA_RELEASE(utmp_mode_lock);
int x_file(void);
int give_money(void);
int p_sysinfo(void);
int give_money_ui(const char *userid);
int p_give(void);
int p_cloak(void);
int p_from(void);
int p_exmail(void);
int mail_redenvelop(const char* from, const char* to, int money, char *fpath,
                    const char *extra);
char *get_restriction_reason(
        unsigned int numlogindays,
        unsigned int badpost,
        unsigned int limits_logins,
        unsigned int limits_badpost,
        size_t sz_msg, char *msg);

/* ccw (common chat window) */
int ccw_talk(int fd, int destunum);	// common chat window: private talk
int ccw_chat(int fd);			// common chat window: chatroom

/* comments */
#ifdef USE_COMMENTD
struct CommentsBodyReq;
int CommentsAddRecord(const char *board, const char *file,
                      int type, const char *msg);
void *CommentsOpen(const char *board, const char *file);
int CommentsClose(void *ctx);
int CommentsGetCount(void *ctx);
const struct CommentBodyReq *CommentsRead(void *ctx, int i);
int CommentsDeleteFromTextFile(void *ctx, int i, const char *reason,
                               const bof_modlog_t *log);
const struct CommentKeyReq *CommentsGetKeyReq(void *ctx);
#endif

/* post & comment storage */
// content_path: the content, written aside (post_draft_path()); NULL for a
// record without its own content. fhdr gets the record (named by bof if its
// filename is empty).
void post_draft_path(char *buf, size_t sz);
int PostAddRecord(const char *board, fileheader_t *fhdr,
                  const char *content_path);
// As PostAddRecord(), with the site signature of the post: where it was
// posted from and its web address (bof_create_post_t.bbs_from); NULL: none.
int PostAddRecordSig(const char *board, fileheader_t *fhdr,
                     const char *content_path, const char *from,
                     const char *url);
// As PostAddRecord(), for a crosspost of src_file of src_board (Reddit's
// crosspost_parent), which a backend that keeps crossposts (nest.svc)
// records, with the original if src_file is a copy; exempt ones are not
// counted against the limits of crossposts.
int CrosspostAddRecord(const char *board, fileheader_t *fhdr,
                       const char *content_path, const char *src_board,
                       const char *src_file, int exempt);
int CommentAddRecord(const char *board, const char *direct, fileheader_t *fhdr,
                     int ent, int type, const char *msg, const char *formatted);
int VotePostRecord(const char *board, const char *direct, fileheader_t *fhdr,
                   int ent, int vote);
void post_record_changed(const char *direct, int ent, const fileheader_t *fhdr);
void post_file_of(const char *board, const fileheader_t *fh, char *path, size_t sz);

/* psb (page and service browser) */
/* Returns non-zero if the user left for the recycle bin ('~'). */
// community: the board of dir (through bof).
int psb_view_edit_history(const char *community, const char *dir,
                          const fileheader_t *fh, int maxrev,
                          int current_as_base);
int psb_mail_trash(const char *mailbox);
int psb_recycle_bin(const char *community, const char *base,
                    const char *title);
int psb_admin_edit();
#ifdef USE_COMMENTD
int psb_commentd_manager(const char *board, const fileheader_t *fh);
#endif
int psb_comment_manager(const char *board, const char *direct, int ent,
                        fileheader_t *fh);
int psb_comment_editor(const char *board, const char *direct, int ent,
                       fileheader_t *fh, int multiline);
// A comment (bof_comment_t.content, maybe of several lines) in one line.
void psb_comment_line(char *dst, size_t sz, const char *s);
int psb_has_my_comments(const char *board, const char *direct, int ent,
                        const fileheader_t *fh);
// Up to max comments of the post to report, picked by the user, into out;
// returns how many.
int psb_pick_comments(const char *board, const char *direct, int ent,
                      const struct fileheader_t *fh, struct bof_comment_t *out,
                      int max);
// Lets the user mark the lines of the post at path to report.
int psb_pick_lines(const char *title, const char *path, int *from, int *to,
                   char *quote, size_t qsz);
int psb_reports(const char *board);
int psb_site_reports(void);
int board_open_reports(const char *board);

/* chc */
void chc(int s, ChessGameMode mode);
int chc_main(void);
int chc_personal(void);
ChessInfo* chc_replay(FILE* fp);

/* dice */
int dice_main(void);

/* edit */
int vedit(const char *fpath, int saveheader, char save_title[STRLEN]) EXCLUDES_ABORT_BLOCK;
int vedit2(const char *fpath, int saveheader, char save_title[STRLEN], int flags) EXCLUDES_ABORT_BLOCK;
// Asks how to quote q, then appends the quote to fpath, before it is edited.
void edit_quote_into(const char *fpath, const edit_quote_t *q, int edflags);
// The author in the header line of file (after its first ':'), or NULL.
const char *quote_author(const char *file, char *buf, size_t sz);
// The "edited" line for an edit of a post by the user now, into buf; by
// anon_name, if not NULL (an anonymous post).
void reedit_mark(char *buf, size_t sz, const char *anon_name);
// Where the user posts from, as the origin line shows it.
void post_origin_from(char *buf, size_t sz, bool ifuseanony);
int veditfile(const char *fpath) EXCLUDES_ABORT_BLOCK;
void write_header(FILE *fp, const char *mytitle, bool allow_anon) EXCLUDES_ABORT_BLOCK;
// origin: also the origin line (CONFIG_ORIGIN) after the signature file.
void addsignature(FILE *fp, bool ifuseanony, bool origin) EXCLUDES_ABORT_BLOCK;
void addsimplesignature(FILE *fp, const char *fromhost);
void addforwardsignature(FILE *fp, const char *fromhost);
void auto_backup(void);
void restore_backup(void);
const char *ask_tmpbuf(int y) EXCLUDES_ABORT_BLOCK;

/* emaildb */
#ifdef USE_EMAILDB
int emaildb_check_email (const char *userid, const char *email);
int emaildb_update_email(const char *userid, const char *email);
#endif
#ifdef USE_REGCHECKD
int regcheck_ambiguous_userid_exist(const char *userid);
#endif

/* fav */
void fav_set_old_folder(fav_t *fp);
int get_data_number(fav_t *fp);
int get_current_fav_level(void);
fav_t *get_current_fav(void);
int get_item_type(fav_type_t *ft);
char *get_item_title(fav_type_t *ft);
char *get_folder_title(int fid);
void set_attr(fav_type_t *ft, int bit, char boolean);
void fav_sort_by_name(void);
void fav_sort_by_class(void);
int fav_load(void);
int fav_save(void);
void fav_remove_item(int id, char type);
fav_type_t *getadmtag(int bid);
fav_type_t *getboard(int bid);
fav_type_t *getfolder(int fid);
char getbrdattr(int bid);
time4_t getbrdtime(int bid);
void setbrdtime(int bid, time4_t t);
int fav_getid(fav_type_t *ft);
void fav_tag(int id, char type, char boolean);
void move_in_current_folder(int from, int to);
void fav_move(int from, int to);
fav_type_t *fav_add_line(void);
fav_type_t *fav_add_folder(void);
fav_type_t *fav_add_board(int bid);
fav_type_t *fav_add_admtag(int bid);
void fav_remove_all_tagged_item(void);
void fav_add_all_tagged_item(void);
void fav_remove_all_tag(void);
void fav_set_folder_title(fav_type_t *ft, char *title);
int fav_stack_full(void);
int fav_folder_in(int fid);
void fav_folder_out(void);
void fav_free(void);
int fav_v3_to_v4(void);
int is_set_attr(fav_type_t *ft, char bit);
void fav_cleanup(void);
void fav_remove_deleted_boards(void);
void fav_clean_invisible(void);
fav_t *get_fav_folder(fav_type_t *ft);
fav_t *get_fav_root(void);
int updatenewfav(int mode);
void subscribe_newfav(void);
void reginit_fav(void);

/* user list editor */
typedef struct user_list_cfg {
    const char   *title;
    const char   *desc_prompt;
    unsigned int  max_entries;
    int           allow_wmsg;
    int           allow_clean;
    int         (*import_fn)(const char *fpath, unsigned int max_entries, int count);
} user_list_cfg_t;

int edit_user_list(const char *fpath, const user_list_cfg_t *cfg);
void user_list_show(const char *fpath);
int user_list_add(const char *fpath, const char *uident, const char *des,
                  const char *desc_prompt, unsigned int max_entries);

/* friend */
void friend_edit(int type);
void friend_load(void);
int t_override(void);
int t_reject(void);
void friend_add(const char *uident, int type, const char *des);
void friend_delete(const char *uident, int type);
void setfriendfile(char *fpath, int type);
int is_rejected(const char *userid);

/* special list */
#define MAX_SPECIAL_LIST 10
void special_list_path(char *fpath, int index);
void special_list_desc_path(char *fpath, int index);
int special_list_get_title(int index, char *title, size_t sz);
int special_list_set_title(int index, const char *title);
int select_special_list(void);
int edit_special_list(void);

/* gamble */
int openticket(int bid);
int ticket(int bid);
int hold_lottery(void);
int join_gamble(int, const fileheader_t *, const char *);
int x_lotteries(void);

/* gomo */
void gomoku(int s, ChessGameMode mode);
int gomoku_main(void);
int gomoku_personal(void);
ChessInfo* gomoku_replay(FILE* fp);

/* guess */
int guess_main(void);

/* io */
int init_io();

// output 
int  ochar(int c);
void output(const char *s, int len);
void oflush(void);
void obegin_frame(void);
void oend_frame(void);

// wmsg hotkeys processor
void wmsg_init_hooks(void);

/* BBS: a kind of recipient whose water balls are not plain user to user
 * (the angel: angel.c). It owns its WMSG_* flags and msgmodes; wmsg.c asks
 * it wherever those differ. Every hook must be set. */
typedef struct wmsg_resolver_t {
    int (*flag_msgmode)(int flag);       /* sent as; -1: not its flag */
    bool (*owns_msgmode)(int msgmode);
    bool (*interactive)(int flag);       /* asks for the text */
    /* Replying to msgmode (by the session's userid; NULL: by msgmode
     * alone): the flag, and the prompt. */
    int (*reply)(int msgmode, const char *userid, bool confirm,
                 const char **prompt);
    const char *(*sender_userid)(const msgque_t *msg);  /* NULL: unknown */
    const char *(*color)(int msgmode);   /* NULL: as any wmsg */
    void (*tab_name)(const water_t *w, char *buf, size_t sz);
    bool (*same_session)(const water_t *w, const msgque_t *msg);
    userinfo_t *(*find)(int flag, pid_t pid);  /* NULL: by userid */
    bool (*valid)(int flag, const char *destid, const userinfo_t *uin);
    bool (*rejected)(int flag, userinfo_t *uin);
    void (*from_id)(int flag, char *buf, size_t sz);  /* shown as */
    void (*sent)(int flag, userinfo_t *uin, int res);
} wmsg_resolver_t;
void wmsg_register_resolver(const wmsg_resolver_t *r);
void talk_init_hooks(void);

#include "ipc.h"

// new input api
/* io.c / nios.c / igetch.c */
///////// virtual key: convert from cin(fd) -> buffer -> virtual key //////////
// timeout: in milliseconds. 0 for 'do not block' and INFTIM(-1) for 'forever'
///////////////////////////////////////////////////////////////////////////////
// vkey context
typedef int (*vkey_ipc_handler_t)(const ipc_hdr_t *hdr, const void *payload);

typedef struct VKEY_CTX {
    int                 peek_ch;
    int                 attached_fd;
    int                 ipc_fd;
    int                 ev_pending; // VKEY_EV_* posted by IPC handlers
    int                 ev_want;    // VKEY_EV_* the current vkey_ex() caller accepts
    vkey_ipc_handler_t  ipc_handler;
    VtkbdCtx            vtkbd;
} VKEY_CTX;

VKEY_CTX *vkey_get_context(void);

// initialization
void vkey_init(void);	     // initialize virtual key system
// key value retrieval
int  vkey(void) EXCLUDES_ABORT_BLOCK;	     // receive next key (KEY_*, ASCII, or decoded wchar)
int  vkey_any(void) EXCLUDES_ABORT_BLOCK;         // like vkey() but only returns real keys (for "press any key")

// vkey events: asynchronous notifications (posted by IPC handlers after they
// consumed and stored their data) that are delivered as an I_EV_* key code
// ONLY to callers asking for them via vkey_ex()/vkey_poll_ex(). Plain vkey()
// and vkey_poll() (and any nested call, e.g. from a key hook) never see them;
// events stay pending until a caller that wants them comes along.
#define VKEY_EV_PUBSUB  (1 << 0)    // -> I_EV_PUBSUB (live post comments)
#define VKEY_EV_WMSG    (1 << 1)    // -> I_EV_WMSG (see wmsg_set_nonmodal)
void vkey_post_event(int ev);       // mark event(s) pending
int  vkey_has_event(void);          // pending & wanted by current caller?
int  vkey_take_event(void);         // pop a wanted event as I_EV_* or 0
int  vkey_ex(int events) EXCLUDES_ABORT_BLOCK;           // vkey() that may also return I_EV_* for events
int  vkey_poll_ex(int timeout, int events) EXCLUDES_ABORT_BLOCK; // vkey_poll() that also wakes up for events
int  vk_byte(void) EXCLUDES_ABORT_BLOCK;	     // receive next key in raw byte mode (KEY_*, ASCII, or raw byte)
void vk_ungetc(int c);       // push back a key into peek buffer
int  vkey_peek(void);	     // peek one key from queue (KEY_INCOMPLETE if empty)
const vtkbd_mouse_t *vkey_get_mouse(void); // get latest mouse event
int  vkey_get_mouse_pos(int *x, int *y);   // get latest mouse coordinates
// status
int  vkey_poll(int timeout) EXCLUDES_ABORT_BLOCK; // poll for timeout milliseconds. return 1 for ready oterwise 0
int  vkey_is_ready(void) EXCLUDES_ABORT_BLOCK;    // determine if input buffer is ready for a key input
int  vkey_is_typeahead(void);// check if input buffer has data arrived (maybe not ready yet)
// additional fd to listen
int  vkey_attach(int fd);    // attach (and replace) additional fd to vkey API, returning previous attached fd
int  vkey_detach(void);      // detach any additional fd and return previous attached fd
int  vkey_attach_ipc(int fd); // attach IPC service fd
int  vkey_detach_ipc(void);   // detach IPC service fd
int  vkey_sync_ipc(void);     // re-sync polled IPC fd with the IPC library; returns fd or 0
void vkey_set_ipc_handler(vkey_ipc_handler_t handler); // set IPC packet handler
int  vkey_process_ipc(void);  // read and dispatch pending IPC packet(s)
// input buffer management
int  vkey_is_full(void);     // test if input buffer is full
void vkey_purge(void) EXCLUDES_ABORT_BLOCK;		// discard clear all data in input buffer
int  vkey_prefetch(int timeout) EXCLUDES_ABORT_BLOCK;// try to fetch data from fd to buffer unless timeout
int  vkey_is_prefetched(char c);// check if c (in raw data form) is already in prefetched buffer
int  vkey_decode(VBUF *inbuf, int raw_ch); // decode raw byte into virtual key
ssize_t vbuf_from_tty(VBUF *v);

typedef enum {
    VKEY_HOOK_PRIO_SYSTEM = 0, // System-level hotkeys (e.g., Ctrl-L redraw)
    VKEY_HOOK_PRIO_MODAL,      // Modal dialogs/popups (e.g., active wmsg list)
    VKEY_HOOK_PRIO_WMSG,       // Global wmsg hotkeys (e.g., Ctrl-R)
#define VKEY_HOOK_PRIO_PAGER VKEY_HOOK_PRIO_WMSG
    VKEY_HOOK_PRIO_NORMAL,     // Normal screen handlers (e.g., Ctrl-U userlist)
    VKEY_HOOK_PRIO_MAX
} VKeyHookPriority;

typedef int (*vkey_hook_fn)(int ch);

int vkey_register_hook(VKeyHookPriority prio, vkey_hook_fn fn);
int vkey_unregister_hook(vkey_hook_fn fn);
int vkey_dispatch_hooks(int ch);
/////////////////////////////////////////////////////////////////////////////
#ifdef  EXP_NIOS
#define USE_NIOS_VKEY
#endif

/* kaede */
char*Ptt_prints(char *str, size_t size, int mode);
void outmsg(const char *msg);
void out_lines(const char *str, int line, int col);
#define HAVE_EXPAND_ESC_STAR
int  expand_esc_star(char *buf, const char *src, int szbuf);
void strip_move_control_sequence(char *s);
void strip_esc_star(char *s);

/* lovepaper */
int x_love(void);

/* mail */
// Whether the user may send mails (see MAIL_MIN_ACCOUNT_DAYS).
bool HasSendMailUserPerm(void);
int load_mailalert(const char *userid);
int sendalert(const char *userid, int alert);
int sendalert_uid(int uid, int alert);
int mail_muser(const userec_t muser, const char *title, const char *filename);
int mail_send_file(const char *recipient, const char *title, const char *src_file, const char *sender);
/* The file of a mail to read, in buf: of the mailbox of direct (home/<c>/<id>
 * [/.DIR]; NULL: the user's) from the file cache of mailbox.svc or the home
 * (shared: do not change it), or a copy in tmp/<pid>/; anything else than a
 * mailbox as setdirpath(). Returns 0, or -1. */
int mail_file(const char *direct, const fileheader_t *fhdr, char *buf, size_t sz);
int mail_send_text(const char *recipient, const char *title, const char *message, const char *sender);
int m_read(void);
int doforward(const char *direct, const fileheader_t *fh, int mode) EXCLUDES_ABORT_BLOCK;
int mail_reply(int ent, fileheader_t *fhdr, const char *direct) EXCLUDES_ABORT_BLOCK;
int bsmtp(const char *fpath, const char *title, const char *rcpt, const char *from);
int notify_password_change(const char *userid, const char *email);
int hold_mail(const char *fpath, const char *receiver, const char *title) EXCLUDES_ABORT_BLOCK;
int user_is_mail_quota_exempt(const userec_t *u);
int user_get_daily_free_mail_limit(const userec_t *u);
int chkmailbox(void) EXCLUDES_ABORT_BLOCK;
int chkmailbox_tidy_limit(void) EXCLUDES_ABORT_BLOCK;
int mail_man(void);
int m_new(void);
int m_send(void);
int mail_list(void);
int setforward(void);
int mail_mbox(void);
int built_mail_index(void);
int mail_all(void);
int mail_account_sysop(void);
int invalidaddr(const char *addr);
int is_valid_email(const char *full_address);
typedef enum {
    MAILSEND_OK = 0,
    MAILSEND_ERR_PARAM = -1,
    MAILSEND_ERR_NOUSER = -2,
    MAILSEND_ERR_NOPERM = -3,
    MAILSEND_ERR_QUOTA = -4,
    MAILSEND_ERR_REJECTED = -5,     // The recipient rejects the sender.
    MAILSEND_ERR_CANCEL = -6,       // Cancelled; the reason was shown.
} MailSendResult;
// The message of a MailSendResult error, or NULL.
const char *mailsend_strerror(int result);
// The message to show for a doforward() result, or NULL for none.
const char *forward_result_msg(int result);

typedef enum {
    MAILSEND_FLAG_NONE          = 0,
    MAILSEND_FLAG_CHECK_QUOTA   = (1 << 0),
    MAILSEND_FLAG_USER_CONTENT  = (1 << 1),
    MAILSEND_FLAG_ALLOW_FORWARD = (1 << 2),
    // Refuse if the recipient's mailbox is over MAILBOX_LIMIT_RECV.
    MAILSEND_FLAG_CHECK_RECV_LIMIT = (1 << 3),
    // The auto-forward was already reported to the activity service.
    MAILSEND_FLAG_FORWARD_CHECKED  = (1 << 4),
} MailSendFlag;

int mail_ui_send(const char *userid, const char *title, const edit_quote_t *quote) EXCLUDES_ABORT_BLOCK;
int mail_check_recipient(const char *userid);
int do_innersend(const char *userid, char *mfpath, const char *title, char *newtitle, const edit_quote_t *quote) EXCLUDES_ABORT_BLOCK;
void my_send(const char *uident) EXCLUDES_ABORT_BLOCK;
void setupmailusage(void);
MailSendResult save_mailbox(const char *sender, const char *recipient, const char *title,
                            const char *message, const char *src_file, int filemode,
                            int send_flags, char *out_dst_fpath);
MailSendResult save_mailbox_begin(home_mail_t *hm, const char *recipient,
                                  int send_flags);
MailSendResult save_mailbox_end(home_mail_t *hm, const char *sender,
                                const char *title, int filemode,
                                int send_flags, char *out_dst_fpath);
bool is_local_mail_address(const char *addr);
bool parse_mail_address(const char *addr, char *out_userid, size_t out_userid_len);

/* mbbsd */
uint32_t get_client_code(void);
void show_call_in(int save, int which);
void write_request (int sig);
int  mbbsd_ipc_handler(const ipc_hdr_t *hdr, const void *payload);
int  wmsg_on_deliver(const ipc_wmsg_t *w);
void wmsg_set_nonmodal(bool on);
unsigned wmsg_history_seq(void);
bool wmsg_history_next(unsigned *seq, char *buf, size_t sz);
int  talk_on_request(const ipc_talk_t *t);
void ipc_init(const char *userid, pid_t pid, int uslot);
void mkuserdir(const char *userid);
void log_usies(const char *mode, const char *mesg);
void system_abort(void);
void abort_bbs(int sig) GCC_NORETURN;
void block_abort_signals_at(sigset_t *oldset, const char *file, int line)
    GCC_NONNULL(1) TSA_ACQUIRE(abort_block);
void restore_abort_signals_at(const sigset_t *oldset, const char *file, int line)
    GCC_NONNULL(1) TSA_RELEASE(abort_block);
/* The caller's file and line go into the abort_block log. */
#define block_abort_signals(oldset) \
    block_abort_signals_at((oldset), __FILE__, __LINE__)
#define restore_abort_signals(oldset) \
    restore_abort_signals_at((oldset), __FILE__, __LINE__)
/* No key may be read, or waited for, inside a block_abort_signals() region
 * (see there). Placed where the input backends read or wait for input. */
void abort_block_violation(const char *what, const char *file, int line);
int abort_block_wait_begin(sigset_t *saved) GCC_NONNULL(1);
void abort_block_wait_end(const sigset_t *saved) GCC_NONNULL(1);
/* Before a wait for input that may block, in the backends: a region that
 * broke the rules lets a kick through while it waits. */
#define ABORT_BLOCK_WAIT_BEGIN(saved) \
    (abort_block_depth > 0 && abort_block_wait_begin(saved))
#define CHECK_NOT_IN_ABORT_BLOCK() do { \
	if (abort_block_depth) \
	    abort_block_violation("input", __FILE__, __LINE__); \
    } while (0)
void u_exit(const char *mode);
void talk_request(int sig);
int establish_talk_connection(const userinfo_t *uip);
void my_talk(userinfo_t * uin, int fri_stat, char defact);
int query_file_money(const fileheader_t *pfh);

/* menu */
void showtitle(const char *title, const char *mid);
void redraw_title(const char *title, const char *mid);
void adbanner(int i);
void adbanner_goodbye();
int main_menu(void);
// ZA System
int  ZA_Waiting(void);
int  ZA_Select(void);
int  ZA_Set(char cmd);
void ZA_Enter(void);
void ZA_Drop(void);

#ifdef MERGEBBS
/* merge */
int m_sob(void);
void m_sob_brd(char *bname,char *fromdir);
#endif

/* pager (more) */
/* The promptend of more(), more_ex(), more_inmemory(), pmore() and pmore2*()
 * is YEA or NA, or'ed with this to open at the last page, e.g. for logs that
 * grow at their end. */
#define MORE_FROM_END   (0x100)
int more(const char *fpath, int promptend) EXCLUDES_ABORT_BLOCK;
/* Readers (posts, mails, the announce) use more_ex() with these. */
struct live_ctx;
typedef struct more_hooks {
    const cmd_layer_t *layers;
    const char *title;          // of the help screen
    struct live_ctx *live;      // live mode of a post (livepost.h), or NULL
    void *ctx;
} more_hooks_t;
int more_ex(const char *fpath, int promptend, const more_hooks_t *hooks) EXCLUDES_ABORT_BLOCK;
int more_inmemory(void *content, int size, int promptend) EXCLUDES_ABORT_BLOCK;
/* For the key bindings of more_ex(). */
void more_leave(cmd_ctx_t *ctx, int retval);
int more_at_top(cmd_ctx_t *ctx);        // the first page is shown
int more_at_end(cmd_ctx_t *ctx);        // the last page is shown
void *more_caller_ctx(cmd_ctx_t *ctx);  // more_hooks_t.ctx
bool more_leave_live(cmd_ctx_t *ctx);   // leave for more_hooks_t.live
extern const cmd_t more_list_nav_cmds[];    // f/b, past the ends: READ_NEXT/PREV
extern const cmd_t more_thread_nav_cmds[];  // ][=aAt: RET_READ_RELATE/AUTHOR_*
extern const cmd_t more_reader_cmds[];      // z (chess), L (BBSLua)
/* piaip's new pager, pmore.c */
int pmore (const char *fpath, int promptend);
void pmore_Help(void *ctx, int (*help_handler)(int y, void *ctx));
extern const cmd_t pmore_cmds[];
extern const cmd_t pmore_movie_cmds[];

struct comment_ctx;
struct pmore_callbacks {
    int (*process_key)(int key, void *ctx);
    // Before reading each key: whether the first / last page is shown.
    void (*position)(bool at_top, bool at_end, void *ctx);
    int (*footer)(int ratio, void *ctx);
    int (*help)(int y, void *ctx);
    int (*vkey)(void *ctx);
    int (*exit)(void *ctx);
    int (*start)(void *ctx);        // once the file is attached: non-zero
                                    // leaves pmore at once, returning it
    // pmore_go_live(): the last page is shown; row is the screen row below
    // its content, shown the file bytes shown and cmt the comment state at
    // its end (without the buffer).
    void (*on_live)(int row, off_t shown, const struct comment_ctx *cmt,
                    void *ctx);
};

/* While pmore runs (e.g. from its key handler or start callback): shows the
 * last page for live mode and gives it to on_live; then leave pmore. */
void pmore_go_live(void);

int pmore2(
        const char *fpath, int promptend, void *ctx,
        const struct pmore_callbacks *cb);
int pmore2_inmemory(
        void *content, int size,
        int promptend, void *ctx,
        const struct pmore_callbacks *cb);
/* piaip's new telnet, telnet.c */
void telnet_init(int do_init_cmd);
ssize_t telnet_filter_process(void *buf, ssize_t len);
void telnet_turnoff_client_detect(void);

/* name */
typedef int (*gnc_comp_func)(int, const char*, int);
typedef int (*gnc_perm_func)(int);
typedef char* (*gnc_getname_func)(int);

void namecomplete2(const struct Vector *namelist, const char *prompt, char *data) EXCLUDES_ABORT_BLOCK;
void namecomplete3(const struct Vector *namelist, const char *prompt, char *data, const char *defval) EXCLUDES_ABORT_BLOCK;
int ShowVector(struct Vector *self, int row, int column, const char *prompt, int idx);
void ToggleVector(struct Vector *list, int *recipient, const char *listfile, const char *msg);
#define MAX_MULTILIST           (1500)
#define MULTILIST_CHECK_REJECT  (0x01)
#define MULTILIST_EXCLUDE_SELF  (0x02)
#define MULTILIST_CHECK_MAILBOX (0x04)  /* Recipients must be able to receive mail */
void multi_user_list(struct Vector *namelist, int *recipient,
                     const char *title, const char *msg_prefix, int flags) EXCLUDES_ABORT_BLOCK;

typedef struct complete_hooks {
    VGET_FCALLBACK peek;      /* called before complete_engine processes key */
    VGET_FCALLBACK fallback;  /* called when key is unhandled by complete_engine */
    void *ctx;                /* user context passed as instance to callbacks */
} complete_hooks_t;

void usercomplete(const char *prompt, char *data) EXCLUDES_ABORT_BLOCK;
void usercomplete2(const char *prompt, char *data, const char *defval) EXCLUDES_ABORT_BLOCK;
int usercomplete_hooks(const char *prompt, char *data, const char *defval,
		       const complete_hooks_t *hooks, int *out_exit_key) EXCLUDES_ABORT_BLOCK;
int usercomplete_ex(const char *prompt, char *data, const char *defval,
		    int (*check_exit_key)(int key)) EXCLUDES_ABORT_BLOCK;
int usercomplete_vform(const char *prompt, char *data, const char *defval) EXCLUDES_ABORT_BLOCK;
int generalnamecomplete(const char *prompt, char *data, int len, size_t nmemb,
		       gnc_comp_func compar, gnc_perm_func permission,
		       gnc_getname_func getname) EXCLUDES_ABORT_BLOCK;
int completeboard_compar(int where, const char *str, int len);
int completeboard_permission(int where);
int complete_board_and_group_permission(int where);
char *completeboard_getname(int where);
int completeutmp_compar(int where, const char *str, int len);
int completeutmp_permission(int where);
char *completeutmp_getname(int where);

#define CompleteBoard(MSG,BUF) \
    generalnamecomplete(MSG, BUF, sizeof(BUF), SHM->Bnumber, \
      	&completeboard_compar, &completeboard_permission, \
	&completeboard_getname)
#define CompleteBoardAndGroup(MSG,BUF) \
    generalnamecomplete(MSG, BUF, sizeof(BUF), SHM->Bnumber, \
	&completeboard_compar, &complete_board_and_group_permission, \
	&completeboard_getname)
int complete_online_user(const char *prompt, char *data, int len);
#define CompleteOnlineUser(MSG,BUF) \
    complete_online_user(MSG, BUF, sizeof(BUF))

/* othello */
int othello_main(void);

/* page */
int main_railway(void);

/* read */
typedef int (*read_item_func_t)(int ent, fileheader_t *fhdr, const char *direct, int row);
typedef int (*read_noitem_func_t)(void);
int read_exec_item(read_item_func_t func, cmd_ctx_t *ctx);
int read_exec_noitem(read_noitem_func_t func, cmd_ctx_t *ctx);
#define DEFINE_READ_ITEM_CMD(name, fn) \
    static int name(cmd_ctx_t *ctx) { \
        return read_exec_item((read_item_func_t)(void *)(fn), ctx); \
    }
#define DEFINE_READ_NOITEM_CMD(name, fn) \
    static int name(cmd_ctx_t *ctx) { \
        return read_exec_noitem((read_noitem_func_t)(void *)(fn), ctx); \
    }
struct PSB_CTX;
/* What i_read() lists (the posts of a board, a mailbox), so that read.c
 * never asks which; each mode has its own source and key bindings. */
#define READ_CAP_SCORE  0x01    /* search by score, comments and money */
#define READ_CAP_AID    0x02    /* search by AID */
typedef struct read_source_t {
    const char *caption;
    const char *select_caption; /* in select mode; NULL: caption */
    unsigned caps;              /* READ_CAP_* */
    /* Records in the list; fresh: count again (else as last known). */
    int (*count)(const char *direct, bool fresh);
    /* Up to n records from start (1-based) into buf, none past total, then
     * the pinned ones (positions featured). Returns how many. */
    int (*load)(const char *direct, int start, int n, int total,
                const int32_t *featured, int nfeatured, fileheader_t *buf);
    /* The record at recno, the list kept open in *pfd. Returns 1, or 0. */
    int (*get)(const char *direct, int recno, fileheader_t *fh, int *pfd);
    /* The pinned records shown after the list (positions); NULL: none. */
    int (*bottoms)(int32_t *recs);
    /* Removes (or deletes) the tagged records. Returns a read mode. */
    int (*prune_tags)(void);
} read_source_t;
extern const read_source_t board_read_source, mail_read_source;
void set_currdirect(const char *path);
void i_read(int cmdmode, const char *direct, void (*dotitle)(struct PSB_CTX *), void (*doentry)(int, fileheader_t *, struct PSB_CTX *), const cmd_t *rcmdlist, const read_source_t *src) EXCLUDES_ABORT_BLOCK;
void fixkeep(const char *s, int first);
keeploc_t *getkeep(const char *s, int def_topline, int def_cursline);
void forward_file(const fileheader_t * fhdr, const char *direct) EXCLUDES_ABORT_BLOCK;

/* record */
int stampfile_u(char *fpath, fileheader_t *fh);
int stampadir(char *fpath, fileheader_t * fh, int large_set);
int delete_files(const char* dirname, int (*filecheck)(), int record);
void set_safedel_fhdr(fileheader_t *fhdr, const char *newtitle);
int delete_file(const char *dirname, int size, int ent, int (*filecheck)());
int delete_range(const char *fpath, int id1, int id2);
int search_rec(const char* dirname, int (*filecheck)());
int mail_auto_forward(const char *fpath, const fileheader_t *record,
                      const char *origid, int checked);
int get_sum_records(const char* fpath, int size);
int delete_file_content(const char *direct, const fileheader_t *fh,
                        const char *backup_direct,
                        char *newpath, size_t sznewpath);

/* recover */
void recover_account();

/* register */
int u_register(void);
int bad_user_id(const char *userid);
int getnewuserid(void);
int setupnewuser(const userec_t *user);
int regform_estimate_queuesize();
void ensure_user_agreement_version();
void new_register(void);
void check_register(void);
bool check_email_allow_reject_lists(
    char *email, const char **errmsg, const char **notice_file);
void register_mail_complete_and_exit();
int change_contact_email(bool skip_same_email_check);

/* register_sms */
void u_sms_verification();

/* screen/pfterm (ncurses-like) */
void initscr	(void);
int  resizeterm	(int rows, int cols);
void getyx	(int *py, int *px);
void move	(int y, int x);
void clear	(void);
void clrtoeol	(void);
void clrtobot	(void);
void clrtoln	(int ln);
void newwin	(int nlines, int ncols, int y, int x);
void refresh	(void);
void doupdate	(void);
int  typeahead  (int fd);
void redrawwin	(void);
void scroll	(void);
void rscroll	(void);
int  instr	(char *str);
int  innstr	(char *str, int n);
void scr_dump	(screen_backup_t *buf) TSA_ACQUIRE(*buf);
void scr_restore(const screen_backup_t *buf) TSA_RELEASE(*buf);
// non-curses
void outc(unsigned char ch);
void outs(const char *s);
void outns(const char *str, int n);
void outstr(const char *str); // prepare and print a complete non-ANSI string.
int  inansistr(char *str, int n);
void region_scroll_up(int top, int bottom);
void start_url(const char *url);
void end_url(void);
const char *get_url_at(int y, int x);


#define HAVE_GRAYOUT
void grayout(int start, int end, int level);
void grayout_rect(int y, int end, int x_start, int x_end, int level);

/* AIDS */
/* end of AIDS */

/* site: site hooks (weak; a site may override them) */
void site_on_login(void);
const char *site_get_load_desc(int load);
const char *site_get_email_reject_reason(const char *email);
bool site_can_forward(const char *title);
bool site_can_forward_to(const char *address);
void site_on_crosspost_prompt(void);
void site_on_crosspost(const char *board, const char *fname,
                       const char *xboard, const char *xfname);
int site_get_post_money(int money);
int site_get_max_pay_by_title(const char *title);
int site_get_post_cap(int post_count, int base_cap);
bool site_is_free_board(const char *brdname);
bool site_is_near_maintenance(void);
const char *site_get_logindays_color(int logindays);
bool site_can_crosspost(const boardheader_t *bp, const fileheader_t *fh);
void site_on_inc_badpost(userec_t *u);
int site_get_keep_days(const userec_t *u);
bool site_is_commentd_disabled(void);
void site_on_comment(const boardheader_t *bp, const fileheader_t *fh, int type,
                     const char *who, const char *msg);
bool site_can_search(const char *keyword, int sr_mode);
void site_decorate_read_page(PSB_CTX *ctx, int y, const fileheader_t *page,
                             int count);
int site_fix_edit_first_line(char *data);
bool site_can_edit_input(int lineno, const char *line);

/* contentcheck */
// A system alert over the current screen (restored afterwards): `title` and
// `status` in the header, `reason` (lines) highlighted, `shown` (may be NULL)
// below, then the site notes in `notes` (a file, may be NULL).
void alert_screen(const char *title, const char *status, const char *reason,
                  const char *shown, const char *notes) EXCLUDES_ABORT_BLOCK;
// The alert of a denial by activity.svc (`msg`: what, why and until when).
void activity_alert(const char *msg, const char *status) EXCLUDES_ABORT_BLOCK;
// Tells the user the account is slowed down (on_delay of activity_read_post()
// and activity_nav_track()).
void activity_slow_alert(const char *msg) EXCLUDES_ABORT_BLOCK;

/* stuff */
#define isprint2(ch) (((ch) & 0x80) || isprint((unsigned char)(ch)))
#define not_alpha(ch) (ch < 'A' || (ch > 'Z' && ch < 'a') || ch > 'z')
#define not_alnum(ch) (ch < '0' || (ch > '9' && ch < 'A') || (ch > 'Z' && ch < 'a') || ch > 'z')
#define pressanykey() vmsg(NULL)
void setuserfile(char *buf, const char *fname);
void setbdir(char *buf, const char *boardname);
void setaidfile(char *buf, const char *bn, aidu_t aidu);
void setcalfile(char *buf, char *userid);
int  log_user(const char *fmt, ...) GCC_CHECK_FORMAT(1,2);
void syncnow(void);
void wait_penalty(int sec) EXCLUDES_ABORT_BLOCK;
bool cursor_clear(int row, int column);
void cursor_show(int row, int column);
int  cursor_key(int row, int column) EXCLUDES_ABORT_BLOCK;
void printdash(const char *mesg, int msglen);
int  show_file(const char *filename, int y, int lines, int mode);
int  show_80x24_screen(const char *filename);
void show_helpfile(const char * helpfile) EXCLUDES_ABORT_BLOCK;
int  search_num(int ch, int max) EXCLUDES_ABORT_BLOCK;
const char* subject(const char *title);
const char* subject_ex(const char *title, int *ptype);
int  str_checksum(const char *str);
int  userid_is_BM(const char *userid, const char *list);
int  is_uBM(const char *list, const char *id);
time4_t  gettime(int line, time4_t dt, const char* head) EXCLUDES_ABORT_BLOCK;
// vgets/getdata utilities
int  getdata_sz(int line, int col, const char *prompt, char *buf, size_t bufsz, int len, int echo) EXCLUDES_ABORT_BLOCK;
int  getdata_str_sz(int line, int col, const char *prompt, char *buf, size_t bufsz, int len, int echo, const char *defaultstr) EXCLUDES_ABORT_BLOCK;
int  getdata_buf_sz(int line, int col, const char *prompt, char *buf, size_t bufsz, int len, int echo) EXCLUDES_ABORT_BLOCK;
int  getdata(int line, int col, const char *prompt, char *buf, int len, int echo) EXCLUDES_ABORT_BLOCK;
int  get_new_passwd(int y, const char *userid, char *out_passwd, size_t out_size) EXCLUDES_ABORT_BLOCK;
int  set_user_new_passwd(int y, userec_t *u) EXCLUDES_ABORT_BLOCK;
int  getdata_str(int line, int col, const char *prompt, char *buf, int len, int echo, const char *defaultstr) EXCLUDES_ABORT_BLOCK;
int  getdata_buf(int line, int col, const char *prompt, char *buf, int len, int echo) EXCLUDES_ABORT_BLOCK;
#define getdata(line, col, prompt, buf, len, echo) \
    getdata_sz((line), (col), (prompt), (buf), __builtin_object_size((buf), 1), (len), (echo))
#define getdata_str(line, col, prompt, buf, len, echo, defaultstr) \
    getdata_str_sz((line), (col), (prompt), (buf), __builtin_object_size((buf), 1), (len), (echo), (defaultstr))
#define getdata_buf(line, col, prompt, buf, len, echo) \
    getdata_buf_sz((line), (col), (prompt), (buf), __builtin_object_size((buf), 1), (len), (echo))
int ParseDate(const char *date, int *year, int *month, int *day);
int ParseDateTime(const char *date, int *year, int *month, int *day,
		  int *hour, int *min, int *sec);

#if !IS_ENABLED(CONFIG_CRITICAL_MEMORY)
    #define MALLOC(p)  malloc(p)
    #define FREE(p)    free(p)
#else
    void *MALLOC(int size);
    void FREE(void *ptr);
#endif

/* syspost */
int post_msg(const char* bname, const char* title, const char *msg, const char* author);
int post_msg2(const char* bname, const char* title, const char *msg,
              const char* author, const char *attach_file);
int post_file(const char *bname, const char *title, const char *filename, const char *author);
void post_newboard(const char *bgroup, const char *bname, const char *bms);
void violatelaw_post(const char *userid, const char *police, const char *reason, const char *result, const char *memo);
int violatelaw_ticket(const char *userid, const char *police, const char *reason, const char *memo);
int save_violatelaw(void);
void post_change_perm(int oldperm, int newperm, const char *sysopid, const char *userid);
void post_auto_enable_perm(const char *userid, int perm_bit, const char *brdname);
void post_policelog(const char *bname, const char *atitle, const char *action,
                    const char *reason, const int toggle);
void post_policelog2(const char *bname, const char *atitle, const char *action,
                     const char *reason, const int toggle, const char *attach_file);
void post_policelog_spam(const char *bname, const char *attach_file, const char *reporter);

/* tag */
struct TagItem;
struct TagItem *FindTaggedItem(const fileheader_t *fh);
struct TagItem *RemoveTagItem(const fileheader_t *fh);
struct TagItem *AddTagItem(const fileheader_t *fh);
struct TagItem *ToggleTagItem(const fileheader_t *fh);
int IsEmptyTagList();
void ClearTagList();
int TagCount();

/* talk */
#define iswritable(uentp)    \
        (iswritable_stat(uentp, friend_stat(currutmp, uentp)))
#define isvisible(me, uentp) \
        (isvisible_stat(currutmp, uentp, friend_stat(me, uentp)))
     
int iswritable_stat(const userinfo_t *uentp, int fri_stat);
int can_send_wmsg(void);
int isvisible_stat(const userinfo_t * me, const userinfo_t * uentp, int fri_stat);
int cmpwatermtime(const void *a, const void *b);
void ofo_my_write(void);
void check_water_init(void);
const char *modestring(const userinfo_t * uentp, int simple);
int t_users(void);
int my_write(pid_t pid, const char *hint, const char *id, int flag, userinfo_t *) EXCLUDES_ABORT_BLOCK;
void talkreply(void);
int wmsg_toggle_mode(void);
int t_query(void);
int t_talk(void);
int t_chat(void);
int wmsg_show_log(void);
int my_query(const char *uident);
int isvisible_uid(int tuid);
int friend_stat(const userinfo_t *me, const userinfo_t * ui);
int call_in(const userinfo_t *uentp, int fri_stat);
int make_connection_to_somebody(userinfo_t *uin, int timeout);
int query_online(const char *userid);

/* term */
void init_tty(void);
int  term_init(void);
int  term_set_size(int w, int h);
void term_resize(int w, int h);
void bell(void);
void term_enable_mouse(int mode);
void term_disable_mouse(void);
int  term_get_mouse_mode(void);
void term_uninit(void);

/* ordersong */
int  ordersong(void);
int  topsong(void);

/* uquery */
int u_query_records(void);

/* user */
int kill_user(int num, const char *userid);
int kill_user_as(int num, const char *userid, const char *tag);
bool is_new_account(const userec_t *u);
int u_set_mind();
void user_display(const userec_t *u, int real);
int isvalidemail(char *email);
void uinfo_query(const char *uid, int real, int unum);
int showsignature(char *fname, int *j, SigInfo *psi);
int u_cancelbadpost(void);
void kick_all(const char *user);
void violate_law(userec_t * u, int unum);
int u_info(void);
int reauth_password_and_2fa(const char *nochange);
void showplans(const char *uid);
void showplans_userec(userec_t *u);
int u_loginview(void);
int u_editplan(void);
int u_editsig(void);
int u_cloak(void);
int u_list(void);

/* verifydb */
#ifdef USE_VERIFYDB
int verifydb_count_by_verify(int32_t vmethod, const char *vkey,
    int *count_self, int *count_other);
int verifydb_set(const char *userid, int64_t generation,
    int32_t vmethod, const char *vkey, int64_t timestamp);
int verifydb_change_userid(const char *from_userid, const char *to_userid,
    int64_t generation);
bool verifydb_check_vmethod_unused(const char *userid, int64_t generation,
                                   int32_t vmethod);
void verify_info(const userec_t *u, int adminmode);
int verifydb_admin_search_display();

# ifndef USE_MBBSD_CXX
#   error "USE_VERIFYDB requires USE_MBBSD_CXX"
# endif
#endif

/* vote */
void b_suckinfile(FILE *fp, const char *fname);
void b_suckinfile_invis(FILE * fp, const char *fname, const char *boardname);
int b_poll_results(void);
int b_poll(void);
int poll_has_unvoted(const char *bname);
void poll_remove_board(int bid);
int b_notes_poll(void);
int b_poll_maintain(void);
void auto_close_polls(void);

/* petition */
#define PETITION_LIMITS_NOTICE "※ 目前看板所有進行中投票跟連署會一起改變"
int do_petition(int);
void do_petition_reply(const fileheader_t *fhdr);

/* xyz */
int x_login(void);
int x_week(void);
int x_issue(void);
int x_today(void);
int x_yesterday(void);
int x_user100(void);
int x_history(void);
int Goodbye(void);

/* BBS-LUA */
int bbslua(const char *fpath);
int bbslua_isHeader(const char *ps, const char *pe);


/* recycle */
// public
int RcyAddFile(const fileheader_t *fhdr, int bid, const char *fpath);
int RcyAddDir (const fileheader_t *fhdr, int bid, const char *direct);
int RcyRecycleBin(void);

/* passwd */
int  initcuser		(const char *userid);
void passwd_force_update(int flag);
int  passwd_sync_update (int num, userec_t * buf);
int  passwd_sync_query  (int num, userec_t * buf);

// current user help utilities
#define reload_money()  pwcuReloadMoney()
#define demoney(money)  pwcuDeMoney(money)
int pwcuBitEnableLevel	(unsigned int mask);
int pwcuBitDisableLevel	(unsigned int mask);
int pwcuIncNumPost	(void);
int pwcuDecNumPost	(void);
int pwcuSetGoodPost	(unsigned int newgp);
int pwcuViolateLaw	(void);
int pwcuSaveViolateLaw	(void);
int pwcuCancelBadpost	(void);
int pwcuAddExMailBox	(int m);
int pwcuToggleOutMail	(void);
int pwcuSetLoginView	(unsigned int bits);
int pwcuSetMyAngel	(const char *angel_uid);
int pwcuPlayAngel	(void);
int pwcuSetNickname	(const char *nickname);
int pwcuChessResult	(int sigType, ChessGameResult);
int pwcuSetChessEloRating(uint16_t elo_rating);
int pwcuSaveUserFlags	(void);
int pwcuSetEmail        (const char *email);
int pwcuRegCompleteEmailJustify(const char *email, const char *justify);
int pwcuRegCompleteJustify    (const char *justify);
int pwcuRegSetTemporaryJustify(const char *justify, const char *email);
int pwcuRegisterSetInfo (const char *rname,
			 const char *addr,
			 const char *career,
			 const char *email,
			 uint8_t     is_foreign);
int pwcuSetUserAgreementVersion(uint8_t version);

// non-important based variables (only save on exit)
int pwcuSetSignature	(unsigned char newsig);
int pwcuToggleSortBoard (void);
int pwcuToggleFriendList(void);
int pwcuToggleUserFlag	(unsigned int mask);	// not saved until pwcuSaveUserFlags
int pwcuToggleUserFlag2	(unsigned int mask);	// not saved until pwcuSaveUserFlags
int pwcuSet2FA		(uint8_t val);
int pwcuSetCommentTheme	(uint8_t theme);

// session management
int pwcuLoginSave	(void);
int pwcuExitSave	(void);
int pwcuReload		(void);
int pwcuReloadMoney	(void);
int pwcuDeMoney		(int money);

// initialization
void pwcuInitZero	(void);

int verify_captcha(const char *reason) EXCLUDES_ABORT_BLOCK;
const char *remote_captcha();

int u_setup_2fa(void);
int u_admin_disable_2fa(void);

#endif
