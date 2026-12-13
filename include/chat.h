#ifndef _CHAT_H_
#define _CHAT_H_

#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>
#include <sys/types.h>
#include "pttstruct.h"
#include "ipc.h"

/*
 * Unified Chat Module (chat.c)
 *
 * Three chat message types, sharing one scratch-backed storage model
 * (tmp/<pid>/chat_<key>) and one full-screen CCW window UI:
 *   - WRITE_MSG    (UI: write)    - real-time instant messages (waterballs)
 *   - TALK_MSG     (UI: talk)     - 1-on-1 interactive dialog
 *   - CHATROOM_MSG (UI: chatroom) - multi-user chatroom (xchatd)
 */

typedef enum {
    WRITE_MSG    = 0,
    TALK_MSG     = 1,
    CHATROOM_MSG = 2,
} chat_msg_type_t;

#define CHAT_KEY_SIZE    (IDLEN + 24)
#define CHAT_TEXT_SIZE   128

enum {
    CHAT_REC_INCOMING  = 0x01,
    CHAT_REC_OUTGOING  = 0x02,
    CHAT_REC_SYSTEM    = 0x04,
    CHAT_REC_TRANSIENT = 0x08, /* UI-only notice (omitted from exported logs) */
};

typedef struct chat_rec_t {
    time4_t ts;
    pid_t   peer_pid;          /* peer session pid (for WRITE_MSG) */
    uint8_t type;              /* WRITE_MSG / TALK_MSG / CHATROOM_MSG */
    uint8_t flags;             /* CHAT_REC_* */
    int16_t msgmode;           /* MSGMODE_* (for WRITE_MSG) */
    char    sender[IDLEN + 1]; /* sender userid or chatid */
    char    target[IDLEN + 1]; /* recipient userid (for outgoing recs) */
    char    text[CHAT_TEXT_SIZE];
} chat_rec_t;

/*
 * Extension hook for a special WRITE_MSG peer kind (e.g. angel.c).
 * It owns its WMSG_* flags and MSGMODE_* values; chat.c asks it before
 * falling back to normal userid rules.
 */
typedef struct chat_resolver_t {
    int  (*flag_msgmode)(int flag);          /* < 0: not owned */
    bool (*owns_msgmode)(int msgmode);
    bool (*interactive)(int flag);
    int  (*reply)(int msgmode, const char *userid, bool confirm,
                  const char **prompt);
    const char *(*sender_userid)(const msgque_t *msg);
    const char *(*color)(int msgmode);       /* 1-line alert color; NULL: default */
    const char *(*chat_color)(int peer_msgmode); /* full-screen ID color; NULL: default */
    int  (*peer_msgmode)(int msgmode, bool is_incoming);
    void (*peer_key)(int peer_msgmode, const char *userid, char *buf, size_t sz);
    void (*tab_name)(const char *key, const char *userid, char *buf, size_t sz);
    void (*display_name)(int peer_msgmode, const char *userid, char *buf, size_t sz);
    userinfo_t *(*find)(int flag, pid_t pid);
    bool (*valid)(int flag, const char *destid, const userinfo_t *uin);
    bool (*rejected)(int flag, userinfo_t *uin);
    void (*from_id)(int flag, char *buf, size_t sz);
    void (*sent)(int flag, userinfo_t *uin, int res);
} chat_resolver_t;

void chat_register_resolver(const chat_resolver_t *r);

/* Global key hooks (Ctrl-R -> write UI) */
void chat_init_hooks(void);

/* Unified full-screen UIs: write, talk, chatroom */
void chat_ui_write(void) EXCLUDES_ABORT_BLOCK;
int  chat_ui_talk(int fd, int destunum) EXCLUDES_ABORT_BLOCK;
int  chat_ui_chatroom(int fd) EXCLUDES_ABORT_BLOCK;

/* WRITE_MSG send / receive / status / log */
int  can_send_wmsg(void);
int  iswritable_stat(const userinfo_t *uentp, int fri_stat);
int  call_in(const userinfo_t *uentp, int fri_stat) EXCLUDES_ABORT_BLOCK;
int  my_write(pid_t pid, const char *hint, const char *id, int flag,
              userinfo_t *puin) EXCLUDES_ABORT_BLOCK;
int  chat_toggle_mode(void);
int  chat_show_log(void) EXCLUDES_ABORT_BLOCK;

void show_msg(int save, const msgque_t *msg);
void talk_request(int sig);
/* The utmp slot of who paged us last (ipc_talk_t.from_uslot), or -1. */
extern int talk_req_uslot;
int  chat_on_write_deliver(const ipc_wmsg_t *w);
void chat_queue_clear(void);

/* Non-modal WRITE_MSG stream (used by livepost.c and write UI) */
bool chat_set_nonmodal(bool on);
unsigned chat_history_seq(void);
bool chat_history_next(unsigned *seq, char *buf, size_t sz);

#endif /* _CHAT_H_ */
