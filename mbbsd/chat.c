/*
 * chat.c - Unified Chat Module (chat messages, chatroom)
 *
 * One storage model (tmp/<pid>/chat_<key>) and one full-screen CCW window
 * UI for the real-time chats:
 *   - CHAT_MSG     (UI: chat message) - 1:1 chat messages (chatmsg, water balls)
 *   - CHATROOM_MSG (UI: chatroom)     - multi-user chatroom (xchatd)
 * talk opens the chat message UI on one peer; it has no socket session
 * (the paging handshake is left to the games).
 *
 * Based on Common Chat Window (CCW) by Hung-Te Lin (piaip) and chat.c.
 */

#include "bbs.h"
#include "chat.h"
#include "content.h"

/* ------------------------------------------------------------------------- */
/* Constants & Formatting Helpers                                            */
/* ------------------------------------------------------------------------- */

/* Match comment length: 60 chars + NUL (also fits HH:MM userid: msg in 80 cols). */
#define CHAT_INPUT_SIZE     (61)

#define PROMPT_STD          "傳給%s:"
#define PROMPT_VERIFY       "傳給%s: %s [Y/n]: "
#define ERR_TARGET_NOT_ONLINE "對方已不在站上了。"

#define CHAT_CAP_MESSAGE    "聊天訊息"
#define CHAT_CAP_CHAT       "聊天室"
#define CHAT_CAP_CHATROOM   "聊天室"

#define CHAT_KEY_ALL        "_all"
#define CHAT_KEY_ROOM       "_room"
#define CHAT_MAX_PEERS      16

#define CCW_MAX_INPUT_LEN   (STRLEN)
#define CCW_INIT_LINE       (2)
#define CCW_STOP_LINE       (t_lines - 3)

#define CHAT_ID_LEN         (8)
#define CHAT_CMD_PREFIX     '/'
#define CHAT_ROOM_LEN       (IDLEN)
#define CHAT_TOPIC_LEN      (48)


#ifndef MSG_NOSIGNAL
#define MSG_NOSIGNAL 0x00
#endif

static const char *
get_writelog_path(char *path)
{
    setuserfile(path, fn_writelog);
    return path;
}

/* ------------------------------------------------------------------------- */
/* Resolver Registry (e.g. angel.c)                                          */
/* ------------------------------------------------------------------------- */

#define CHAT_MAX_RESOLVERS 4
static const chat_resolver_t *chat_resolvers[CHAT_MAX_RESOLVERS];
static int chat_nresolvers = 0;

void
chat_register_resolver(const chat_resolver_t *r)
{
    assert(chat_nresolvers < CHAT_MAX_RESOLVERS);
    chat_resolvers[chat_nresolvers++] = r;
}

static const chat_resolver_t *
resolver_by_flag(int flag)
{
    for (int i = 0; i < chat_nresolvers; i++)
        if (chat_resolvers[i]->flag_msgmode(flag) >= 0)
            return chat_resolvers[i];
    return NULL;
}

static const chat_resolver_t *
resolver_by_msgmode(int msgmode)
{
    for (int i = 0; i < chat_nresolvers; i++)
        if (chat_resolvers[i]->owns_msgmode(msgmode))
            return chat_resolvers[i];
    return NULL;
}

static inline int
chatmsg_flag_to_msgmode(int flag)
{
    const chat_resolver_t *r = resolver_by_flag(flag);
    if (r)
        return r->flag_msgmode(flag);
    return flag == CHATMSG_SEND_ALOHA ? MSGMODE_ALOHA : MSGMODE_WRITE;
}

/* ------------------------------------------------------------------------- */
/* Scratch-Backed Storage Model (tmp/<pid>/chat_<key>)                       */
/* ------------------------------------------------------------------------- */

static void
chat_sanitize_key(const char *src, char *dst, size_t sz)
{
    size_t i = 0;
    if (!src || !*src) {
        strlcpy(dst, "_unknown", sz);
        return;
    }
    for (; src[i] && i + 1 < sz; i++) {
        unsigned char c = (unsigned char)src[i];
        if (isalnum(c) || c == '_' || c == '-')
            dst[i] = (char)tolower(c);
        else
            dst[i] = '_';
    }
    dst[i] = '\0';
}

static int
chat_peer_msgmode(int msgmode, bool is_incoming)
{
    const chat_resolver_t *r = resolver_by_msgmode(msgmode);
    if (r && r->peer_msgmode)
        return r->peer_msgmode(msgmode, is_incoming);
    return msgmode;
}

static void
chat_make_peer_key(int peer_msgmode, const char *userid, pid_t pid,
                   char *key, size_t sz)
{
    const chat_resolver_t *r = resolver_by_msgmode(peer_msgmode);
    char raw[CHAT_KEY_SIZE];
    if (r && r->peer_key) {
        r->peer_key(peer_msgmode, userid, raw, sizeof(raw));
    } else {
        STRLCPY(raw, userid ? userid : "");
    }
    if (pid > 0) {
        char with_pid[CHAT_KEY_SIZE];
        snprintf(with_pid, sizeof(with_pid), "%s_%ld", raw, (long)pid);
        chat_sanitize_key(with_pid, key, sz);
        return;
    }
    chat_sanitize_key(raw, key, sz);
}

static void
chat_store_path(const char *key, char *path, size_t sz)
{
    char fname[CHAT_KEY_SIZE + 8];
    snprintf(fname, sizeof(fname), "chat_%s", key);
    scratch_path(path, sz, fname);
}

static unsigned chat_msg_seq = 0;

static int
chat_store_append(const char *key, const chat_rec_t *rec)
{
    char path[PATHLEN];
    chat_store_path(key, path, sizeof(path));
    FILE *fp = fopen(path, "ab");
    if (!fp)
        return -1;
    size_t n = fwrite(rec, sizeof(*rec), 1, fp);
    fclose(fp);
    if (n == 1 && strcmp(key, CHAT_KEY_ALL) == 0)
        chat_msg_seq++;
    return n == 1 ? 0 : -1;
}

/* chat_<key>.mark: the record count already mailed by Ctrl-S. */
static void
chat_mark_path(const char *key, char *path, size_t sz)
{
    char fname[CHAT_KEY_SIZE + 16];
    snprintf(fname, sizeof(fname), "chat_%s.mark", key);
    scratch_path(path, sz, fname);
}

static int
chat_mark_get(const char *key)
{
    char path[PATHLEN];
    int n = 0;
    chat_mark_path(key, path, sizeof(path));
    FILE *fp = fopen(path, "r");
    if (fp) {
        if (fscanf(fp, "%d", &n) != 1 || n < 0)
            n = 0;
        fclose(fp);
    }
    return n;
}

static void
chat_mark_set(const char *key, int n)
{
    char path[PATHLEN];
    chat_mark_path(key, path, sizeof(path));
    FILE *fp = fopen(path, "w");
    if (fp) {
        fprintf(fp, "%d\n", n);
        fclose(fp);
    }
}

static void
chat_store_clear(const char *key)
{
    char path[PATHLEN];
    chat_store_path(key, path, sizeof(path));
    unlink(path);
    chat_mark_path(key, path, sizeof(path));
    unlink(path);
}

static int
chat_store_count(const char *key)
{
    char path[PATHLEN];
    struct stat st;
    chat_store_path(key, path, sizeof(path));
    if (stat(path, &st) < 0 || st.st_size <= 0)
        return 0;
    return (int)(st.st_size / (off_t)sizeof(chat_rec_t));
}

static int
chat_store_read(const char *key, int start_idx, chat_rec_t *out, int max_n)
{
    if (start_idx < 0 || max_n <= 0)
        return 0;
    char path[PATHLEN];
    chat_store_path(key, path, sizeof(path));
    FILE *fp = fopen(path, "rb");
    if (!fp)
        return 0;
    if (fseeko(fp, (off_t)start_idx * (off_t)sizeof(chat_rec_t), SEEK_SET) != 0) {
        fclose(fp);
        return 0;
    }
    size_t n = fread(out, sizeof(*out), (size_t)max_n, fp);
    fclose(fp);
    return (int)n;
}

static void
chat_format_rec_text(const chat_rec_t *rec, char *buf, size_t sz)
{
    time_t ts = rec->published ? rec->published : time4_to_time(now);
    if (rec->type == CHATROOM_MSG || (rec->flags & CHAT_REC_SYSTEM)) {
        snprintf(buf, sz, "%s", rec->content);
    } else if (rec->flags & CHAT_REC_OUTGOING) {
        if (rec->recipient[0])
            snprintf(buf, sz, "[%s] To %s: %s",
                     Cdatelite(ts), rec->recipient, rec->content);
        else
            snprintf(buf, sz, "[%s] %s: %s",
                     Cdatelite(ts), cuser.userid, rec->content);
    } else {
        snprintf(buf, sz, "[%s] %s: %s",
                 Cdatelite(ts), rec->creator, rec->content);
    }
}

static int
chat_store_export_text(const char *key, int start, const char *out_fpath,
                       const char *header_line)
{
    char src_path[PATHLEN];
    chat_store_path(key, src_path, sizeof(src_path));
    FILE *in = fopen(src_path, "rb");
    if (!in)
        return -1;
    if (start > 0 &&
        fseeko(in, (off_t)start * (off_t)sizeof(chat_rec_t), SEEK_SET) != 0) {
        fclose(in);
        return -1;
    }
    FILE *out = fopen(out_fpath, "w");
    if (!out) {
        fclose(in);
        return -1;
    }
    if (header_line && *header_line)
        fprintf(out, "%s\n", header_line);

    chat_rec_t rec;
    char line[ANSILINELEN];
    while (fread(&rec, sizeof(rec), 1, in) == 1) {
        if (rec.flags & CHAT_REC_TRANSIENT)
            continue;
        chat_format_rec_text(&rec, line, sizeof(line));
        fprintf(out, "%s\n", line);
    }
    fclose(in);
    fclose(out);
    return 0;
}

static int
chat_log_close_prompt(const char *key, const char *header_line,
                      const char *mail_subj, bool force_decide,
                      bool unlink_store)
{
    char tmp_fpath[PATHLEN];
    scratch_path(tmp_fpath, sizeof(tmp_fpath), "chat_export");
    if (chat_store_export_text(key, 0, tmp_fpath, header_line) < 0)
        return 0;

    more(tmp_fpath, NA);

    char ans[3];
    while (1) {
        char c;
        getdata(b_lines - 1, 0,
                force_decide ? "清除(C) 移至備忘錄(M)? [c/m]: " :
                               "清除(C) 移至備忘錄(M)? [C/m]",
                ans, sizeof(ans), LCECHO);

        c = *ans;
        if (c != 'c' && c != 'm') {
            if (!force_decide)
                c = 'c';
        }
        if (c == 'c')
            break;
        if (c == 'm') {
            if (mail_send_file(cuser.userid, mail_subj, tmp_fpath,
                               "[備.忘.錄]") < 0)
                vmsg("錯誤: 備忘錄儲存失敗。");
            break;
        }
        move(b_lines - 2, 0);
        clrtobot();
        prints(ANSI_COLOR(0;1;3%d) "請正確輸入 c 或 m 的指令。" ANSI_RESET,
               (int)(((uint32_t)now % 7) + 1));
        if (c == 0)
            outs("為避免誤按所以只按 ENTER 是不行的。");
    }
    unlink(tmp_fpath);
    if (unlink_store)
        chat_store_clear(key);
    return 1;
}

/* ------------------------------------------------------------------------- */
/* Lightweight MRU Peer Index (No Message Buffers Pre-Allocated)             */
/* ------------------------------------------------------------------------- */

typedef struct chat_peer_t {
    char    key[CHAT_KEY_SIZE];
    char    userid[IDLEN + 1];
    pid_t   pid;
    int     uslot;
    int     msgmode;
    int     unread;
} chat_peer_t;

static chat_peer_t *chat_peers = NULL;
static int chat_peer_count = 0;

/* Non-modal chat message state (used by livepost.c and the message UI) */
static bool     chat_nonmodal = false;
static bool     in_msg_ui = false;
static bool     in_msg_alert = false;
static char     active_msg_key[CHAT_KEY_SIZE] = "";
static char     last_msg_key[CHAT_KEY_SIZE] = "";
static char     last_incoming_key[CHAT_KEY_SIZE] = "";

static chat_peer_t *
chat_peer_touch(const char *key, const char *userid, pid_t pid,
                int uslot, int msgmode, bool is_incoming)
{
    if (!chat_peers) {
        chat_peers = (chat_peer_t *)calloc(CHAT_MAX_PEERS, sizeof(chat_peer_t));
        if (!chat_peers)
            return NULL;
    }
    int idx = -1;
    for (int i = 0; i < chat_peer_count; i++) {
        if (strcmp(chat_peers[i].key, key) == 0) {
            idx = i;
            break;
        }
    }

    chat_peer_t entry;
    if (idx >= 0) {
        entry = chat_peers[idx];
        memmove(&chat_peers[1], &chat_peers[0],
                (size_t)idx * sizeof(chat_peer_t));
    } else {
        memset(&entry, 0, sizeof(entry));
        STRLCPY(entry.key, key);
        int shift = (chat_peer_count < CHAT_MAX_PEERS)
                        ? chat_peer_count
                        : (CHAT_MAX_PEERS - 1);
        if (shift > 0) {
            memmove(&chat_peers[1], &chat_peers[0],
                    (size_t)shift * sizeof(chat_peer_t));
        }
        if (chat_peer_count < CHAT_MAX_PEERS)
            chat_peer_count++;
    }

    if (userid && *userid)
        STRLCPY(entry.userid, userid);
    if (pid > 0)
        entry.pid = pid;
    if (uslot >= 0)
        entry.uslot = uslot;
    if (msgmode > 0)
        entry.msgmode = msgmode;
    if (is_incoming) {
        STRLCPY(last_incoming_key, key);
        bool viewing = in_msg_ui &&
                       (strcmp(active_msg_key, CHAT_KEY_ALL) == 0 ||
                        strcmp(active_msg_key, key) == 0);
        if (!viewing)
            entry.unread++;
    }

    chat_peers[0] = entry;
    return &chat_peers[0];
}

static void
chat_peer_tab_name(const chat_peer_t *p, char *buf, size_t sz)
{
    const chat_resolver_t *r = resolver_by_msgmode(p->msgmode);
    if (r && r->tab_name) {
        r->tab_name(p->key, p->userid, buf, sz);
        return;
    }
    strlcpy(buf, p->userid, sz);
}

/* ------------------------------------------------------------------------- */
/* CHAT_MSG Permissions, Formatting, Delivery & Sync Log                    */
/* ------------------------------------------------------------------------- */

int
can_send_chatmsg(void)
{
    if (HasUserPerm(PERM_SYSOP))
        return 1;
    return HasBasicUserPerm(PERM_ACCEPTED) && !HasUserPerm(PERM_VIOLATELAW);
}

int
chatmsg_writable_stat(const userinfo_t *uentp, int fri_stat)
{
    if (uentp == currutmp)
        return 0;
    if (HasUserPerm(PERM_SYSOP))
        return 1;
    if (!can_send_chatmsg())
        return 0;
    return CHATMSG_ACCEPTS(uentp->chatmsg, fri_stat);
}

static void
format_msg_alert(char *buf, size_t sz, const char *sender,
                   const char *text, int msgmode)
{
    const chat_resolver_t *r = resolver_by_msgmode(msgmode);
    const char *color = r ? r->color(msgmode) : NULL;
    snprintf(buf, sz, "%s★%s" ANSI_COLOR(37;45) " %s " ANSI_RESET,
             color ? color : ANSI_COLOR(1;33;46),
             sender, text);
}

void
show_msg(int save, const msgque_t *msg)
{
    char buf[ANSILINELEN];
    format_msg_alert(buf, sizeof(buf), msg->userid, msg->last_call_in,
                       msg->msgmode);
    if (!chat_nonmodal)
        outmsg(buf);

    if (save && msg->msgmode != MSGMODE_ALOHA) {
        char fpath[PATHLEN];
        file_appendf(get_writelog_path(fpath), "%s [%s]\n",
                     buf, Cdatelite4(&now));
    }
}

static userinfo_t *
resolve_peer_userinfo(const chat_peer_t *p)
{
    if (!p)
        return NULL;
    const chat_resolver_t *r = resolver_by_msgmode(p->msgmode);
    const char *uid = p->userid;
    if (r) {
        msgque_t tmp;
        memset(&tmp, 0, sizeof(tmp));
        STRLCPY(tmp.userid, p->userid);
        tmp.msgmode = p->msgmode;
        tmp.pid = p->pid;
        tmp.uslot = p->uslot;
        uid = r->sender_userid(&tmp);
    }
    if (!uid || !*uid)
        return NULL;

    if (VALID_USHM_ENTRY(p->uslot)) {
        userinfo_t *u = &UTMP->uinfo[p->uslot];
        if ((p->pid <= 0 || u->pid == p->pid) &&
            strcasecmp(u->userid, uid) == 0)
            return u;
    }
    if (p->pid > 0)
        return search_ulist_userid_pid(uid, p->pid);
    return search_ulist_userid(uid);
}

static void
record_incoming_msg(const ipc_chatmsg_t *w)
{
    syncnow();
    int pmode = chat_peer_msgmode(w->msgmode, true);
    char key[CHAT_KEY_SIZE];
    chat_make_peer_key(pmode, w->from_userid, (pid_t)w->from_pid,
                       key, sizeof(key));

    chat_rec_t rec;
    memset(&rec, 0, sizeof(rec));
    rec.published = time4_to_time(now);
    rec.peer_pid = (pid_t)w->from_pid;
    rec.type = CHAT_MSG;
    rec.flags = CHAT_REC_INCOMING;
    rec.msgmode = (int16_t)w->msgmode;
    STRLCPY(rec.creator, w->from_userid);
    STRLCPY(rec.content, w->text);

    chat_store_append(CHAT_KEY_ALL, &rec);
    chat_store_append(key, &rec);

    chat_peer_touch(key, w->from_userid, (pid_t)w->from_pid, w->from_uslot,
                    pmode, true);

    if (w->msgmode != MSGMODE_ALOHA) {
        char alert[ANSILINELEN], fpath[PATHLEN];
        format_msg_alert(alert, sizeof(alert), w->from_userid, w->text,
                           w->msgmode);
        file_appendf(get_writelog_path(fpath), "%s [%s]\n",
                     alert, Cdatelite4(&now));
    }
}

static void
record_outgoing_msg(const char *destid, pid_t pid, int uslot,
                     int msgmode, const char *text)
{
    syncnow();
    int pmode = chat_peer_msgmode(msgmode, false);
    char key[CHAT_KEY_SIZE];
    chat_make_peer_key(pmode, destid, pid, key, sizeof(key));

    chat_rec_t rec;
    memset(&rec, 0, sizeof(rec));
    rec.published = time4_to_time(now);
    rec.peer_pid = pid;
    rec.type = CHAT_MSG;
    rec.flags = CHAT_REC_OUTGOING;
    rec.msgmode = (int16_t)msgmode;
    STRLCPY(rec.creator, cuser.userid);
    STRLCPY(rec.recipient, destid);
    STRLCPY(rec.content, text);

    chat_store_append(CHAT_KEY_ALL, &rec);
    chat_store_append(key, &rec);

    chat_peer_touch(key, destid, pid, uslot, pmode, false);
}

static void
chatmsg_restore_state(unsigned char cs0, unsigned char mode0, int currstat0)
{
    currutmp->chat_state = cs0;
    currutmp->mode = mode0;
    currstat = currstat0;
}

static bool
chatmsg_check_own_pager(bool quiet_prompt)
{
    switch (currutmp->chatmsg) {
    case CHATMSG_OFF:
        if (HasUserPerm(PERM_SYSOP | PERM_ACCOUNTS | PERM_BOARDS)) {
            if (!quiet_prompt) {
                move(1, 0);
                clrtoeol();
                outs(ANSI_COLOR(1;31)
                     "你的呼叫器目前不接受別人傳訊息，對方可能無法回話。"
                     ANSI_RESET);
            }
        } else if (!quiet_prompt) {
            if ('n' == vans("您的呼叫器目前設定為關閉。要打開它嗎?[Y/n]:"))
                return false;
            currutmp->chatmsg = CHATMSG_ON;
        }
        break;

    case CHATMSG_FRIENDONLY:
        if (!quiet_prompt) {
            move(1, 0);
            clrtoeol();
            outs(ANSI_COLOR(1;31)
                 "你的呼叫器目前只接受好友傳訊息，若對方非好友則可能無法回話。"
                 ANSI_RESET);
        }
        break;
    }
    return true;
}

static bool
chatmsg_confirm_send(int flag, const char *destid, const char *msg,
                     userinfo_t *uin)
{
    bool is_confirm_needed = (flag == CHATMSG_SEND_GENERAL || flag == CHATMSG_SEND_CONFIRM ||
                              resolver_by_flag(flag));

    if (is_confirm_needed && uin && *uin->userid) {
        char trunc[STRLEN], genbuf[2];
        STRLCPY(trunc, msg);
        trunc[STRLEN - strlen(PROMPT_VERIFY) - IDLEN - 2] = '\0';
        mbs_safe_trim(trunc);
        if (strlen(trunc) != strlen(msg))
            STRLCAT(trunc, "...");
        getdata(0, 0, TEMPFORMAT(STRLEN, PROMPT_VERIFY, destid, trunc),
                genbuf, sizeof(genbuf), LCECHO);
        if (genbuf[0] == 'n')
            return false;
    }
    return true;
}

static bool
chatmsg_validate_recipient(int flag, const char *destid,
                           const userinfo_t *uin)
{
    if (!uin || !*uin->userid)
        return false;
    const chat_resolver_t *r = resolver_by_flag(flag);
    if (r)
        return r->valid(flag, destid, uin);
    return strcasecmp(destid, uin->userid) == 0;
}

static bool
chatmsg_log_to_file(const char *destid, const char *msg)
{
    char fpath[PATHLEN];
    if (file_appendf(get_writelog_path(fpath), "To %s: %s [%s]\n",
                     destid, msg, Cdatelite4(&now)) < 0) {
        vmsg("抱歉，目前系統異常，暫時無法傳送資料。");
        return false;
    }
    return true;
}

static bool
chatmsg_is_rejected(int flag, userinfo_t *uin, int fri_stat)
{
    if (flag == CHATMSG_SEND_ALOHA)
        return false;
    const chat_resolver_t *r = resolver_by_flag(flag);
    if (r)
        return r->rejected(flag, uin);
    if (HasUserPerm(PERM_SYSOP))
        return false;
    // On the recipient's reject list: the user list hides them, but a
    // reply (Ctrl-R) to their earlier water ball comes here too.
    if (fri_stat & HRM)
        return true;
    return !CHATMSG_ACCEPTS(uin->chatmsg, fri_stat);
}

/*
 * Core CHAT_MSG delivery. Returns 0 on success, <0 on error.
 * If errbuf is provided, writes a human-readable error message instead of
 * calling outmsg() directly (used by the full-screen message UI).
 */
static int
chat_msg_deliver(int flag, const char *destid, const char *msg,
                   userinfo_t *uin, char *errbuf, size_t errsz)
{
    if (!uin) {
        if (errbuf)
            strlcpy(errbuf, ERR_TARGET_NOT_ONLINE, errsz);
        return -1;
    }

    int uslot = get_utmp_slot(uin);
    if (uslot < 0) {
        if (errbuf)
            strlcpy(errbuf, ERR_TARGET_NOT_ONLINE, errsz);
        return -1;
    }

    char from_id[IDLEN + 1];
    const chat_resolver_t *r = resolver_by_flag(flag);
    /* Fail closed so an angel reply never falls back to cuser.userid. */
    if (!r && (flag == CHATMSG_SEND_ANSWER || flag == CHATMSG_SEND_CONFIRM_ANSWER))
        return IPC_CHATMSG_FAILED;
    if (r)
        r->from_id(flag, from_id, sizeof(from_id));
    else
        STRLCPY(from_id, cuser.userid);

    int my_slot = currutmp ? get_utmp_slot(currutmp) : -1;
    int msgmode = chatmsg_flag_to_msgmode(flag);
    int res = chatmsg_send_full(uslot, uin->pid, currpid, my_slot,
                                from_id, msg, msgmode);

    if (flag == CHATMSG_SEND_ALOHA)
        return res;

    if (r)
        r->sent(flag, uin, res);

    if (res < 0) {
        const char *emsg;
        if (res == -5 || !ipc_is_connected())
            emsg = MSG_IPC_ERR;
        else if (res == -3)
            emsg = "糟糕! 對方不行了! (收到太多訊息) @_@";
        else
            emsg = "糟糕! 沒送到! ~>_<~";
        if (errbuf)
            strlcpy(errbuf, emsg, errsz);
        else
            outmsg(TEMPFORMAT(ANSILINELEN, ANSI_COLOR(1;33;41) "%s" ANSI_RESET,
                              emsg));
        return res;
    }

    record_outgoing_msg(destid, uin->pid, uslot, msgmode, msg);

    if (!errbuf)
        outmsg(ANSI_COLOR(1;33;44) "訊息送出去了! " ANSI_COLOR(37) "*^o^*" ANSI_RESET);
    return 0;
}

int
chatmsg_write(pid_t pid, const char *prompt, const char *id, int flag,
              userinfo_t *puin)
{
    userinfo_t *uin = puin;
    const chat_resolver_t *r = resolver_by_flag(flag);
    if (!uin && r)
        uin = r->find(flag, pid);
    if (!uin && id && *id)
        uin = search_ulist_userid_pid(id, pid);

    char destid[IDLEN + 1];
    STRLCPY(destid, id ? id : "");

    bool is_interactive = (flag == CHATMSG_SEND_GENERAL || (r && r->interactive(flag)));

    if (is_interactive &&
        !ipc_is_connected() && ipc_check_reconnect() < 0) {
        vmsg(MSG_IPC_ERR);
        return 0;
    }

    if (!uin || !*uin->userid) {
        vmsg(ERR_TARGET_NOT_ONLINE);
        return 0;
    }

    if (is_interactive && content_precheck(CONTENT_KIND_CHATMSG, destid))
        return 0;

    int currstat0 = currstat;
    unsigned char cs0 = currutmp->chat_state;
    unsigned char mode0 = currutmp->mode;

    currutmp->mode = 0;
    currutmp->chat_state = CHAT_STATE_WRITING;
    currstat = DBACK;

    char msg[STRLEN];
    if (is_interactive) {
        if (!chatmsg_check_own_pager(false)) {
            chatmsg_restore_state(cs0, mode0, currstat0);
            return 0;
        }
        int len = getdata(0, 0, prompt, msg, CHAT_INPUT_SIZE, DOECHO);
        if (!len) {
            chatmsg_restore_state(cs0, mode0, currstat0);
            return 0;
        }
    } else {
        STRLCPY(msg, prompt);
    }

    strip_control_sequence(msg, msg);

    if (!chatmsg_confirm_send(flag, destid, msg, uin)) {
        chatmsg_restore_state(cs0, mode0, currstat0);
        return 0;
    }

    if (!chatmsg_validate_recipient(flag, destid, uin)) {
        bell();
        vmsg(ERR_TARGET_NOT_ONLINE);
        chatmsg_restore_state(cs0, mode0, currstat0);
        return 0;
    }

    int fri_stat = friend_stat(currutmp, uin);

    if (content_check(CONTENT_KIND_CHATMSG, destid,
                      (fri_stat & HFM) ? CONTENT_F_FRIEND : 0, 0, NULL, NULL,
                      msg)) {
        chatmsg_restore_state(cs0, mode0, currstat0);
        return 0;
    }

    if (flag != CHATMSG_SEND_ALOHA) {
        if (!chatmsg_log_to_file(destid, msg)) {
            chatmsg_restore_state(cs0, mode0, currstat0);
            return 0;
        }
    }

    if (chatmsg_is_rejected(flag, uin, fri_stat)) {
        outmsg(ANSI_COLOR(1;33;41) "糟糕! 對方拒收了! " ANSI_COLOR(37) "~>_<~" ANSI_RESET);
    } else {
        chat_msg_deliver(flag, destid, msg, uin, NULL, 0);
    }

    clrtoeol();
    chatmsg_restore_state(cs0, mode0, currstat0);
    return 1;
}

int
call_in(const userinfo_t *uentp, int fri_stat)
{
    if (chatmsg_writable_stat(uentp, fri_stat)) {
        chatmsg_write(uentp->pid, TEMPFORMAT(STRLEN, PROMPT_STD, uentp->userid),
                      uentp->userid, CHATMSG_SEND_GENERAL, NULL);
        return 1;
    }
    return 0;
}

int
chat_toggle_mode(void)
{
    currutmp->chatmsg = CHATMSG_NEXT(currutmp->chatmsg);
    return 0;
}

int
chat_show_log(void)
{
    char ans[4], fpath[PATHLEN];
    get_writelog_path(fpath);
    if (more(fpath, YEA) == -1) {
        vmsg("暫無訊息記錄");
        return FULLUPDATE;
    }
    grayout(0, b_lines - 5, GRAYOUT_DARK);
    move(b_lines - 4, 0);
    clrtobot();
    outs(ANSI_COLOR(1;33;45) "★訊息記錄 " ANSI_RESET "\n");

    getdata(b_lines - 1, 0, "清除(C) 存入信箱(M) 保留(R) (C/M/R)?[R]",
            ans, sizeof(ans), LCECHO);
    if (*ans == 'm') {
        if (mail_send_file(cuser.userid, "訊息記錄", fpath, "[備.忘.錄]") == 0)
            unlink(fpath);
        else
            vmsg("信箱儲存失敗。");
    } else if (*ans == 'c') {
        getdata(b_lines - 1, 0, "確定清除？(y/N) [N] ",
                ans, sizeof(ans), LCECHO);
        if (*ans == 'Y' || *ans == 'y')
            unlink(fpath);
        else
            vmsg("取消清除。");
    }
    return FULLUPDATE;
}

/* ------------------------------------------------------------------------- */
/* Request Handlers (talk_request, IPC delivery, non-modal)                  */
/* ------------------------------------------------------------------------- */

void
talk_request(int sig GCC_UNUSED)
{
    STATINC(STAT_TALKREQUEST);
    if (currutmp->msgcount) {
        move(0, 0);
        clrtoeol();
        const char *sender_name = VALID_USHM_ENTRY(talk_req_uslot) ?
            UTMP->uinfo[talk_req_uslot].userid :
            (chat_peer_count > 0 ? chat_peers[0].userid : "");
        prints(ANSI_COLOR(33;41) "★%s" ANSI_COLOR(34;47) " [%s] %s " ANSI_RESET,
               sender_name, Cdatelite4(&now), "呼叫、呼叫，聽到請回答");
        refresh();
    } else {
        unsigned char   mode0 = currutmp->mode;
        unsigned char   cs0 = currutmp->chat_state;
        screen_backup_t old_screen;

        currutmp->mode = 0;
        currutmp->chat_state = CHAT_STATE_REPLYING;
        scr_dump(&old_screen);
        talkreply();
        currutmp->mode = mode0;
        currutmp->chat_state = cs0;
        scr_restore(&old_screen);
    }
    bell();
    bell();
}

void
chat_queue_clear(void)
{
    if (currutmp)
        currutmp->msgcount = 0;
}

static inline int
can_pop_msg_ui(void)
{
    return currutmp->mode != 0 &&
           cuser.userlevel != 0 &&
           currutmp->mode != CHATMSG &&
           currutmp->mode != EDITING &&
           currutmp->mode != CHATING &&
           currutmp->mode != PAGE &&
           currutmp->mode != IDLE &&
           currutmp->mode != MAILALL &&
           currutmp->mode != MONITOR;
}

bool
chat_set_nonmodal(bool on)
{
    bool prev = chat_nonmodal;
    chat_nonmodal = on;
    return prev;
}

unsigned
chat_history_seq(void)
{
    return chat_msg_seq;
}

bool
chat_history_next(unsigned *seq, char *buf, size_t sz)
{
    while (*seq < chat_msg_seq) {
        chat_rec_t rec;
        if (chat_store_read(CHAT_KEY_ALL, (int)*seq, &rec, 1) != 1) {
            *seq = chat_msg_seq;
            return false;
        }
        (*seq)++;
        if (rec.flags & CHAT_REC_INCOMING) {
            format_msg_alert(buf, sz, rec.creator, rec.content, rec.msgmode);
            return true;
        }
    }
    return false;
}

int
chat_on_msg_deliver(const ipc_chatmsg_t *w)
{
    if (!currutmp || !w)
        return 0;
    if (w->flags & IPC_CHATMSG_ALERT) {
        // sendalert() already set the sender's own.
        if (w->from_pid != (uint32_t)currpid)
            alerts_add(w->msgmode);
        return 0;
    }
    if (w->to_pid && w->to_pid != (uint32_t)currpid)
        return 0;

    STATINC(STAT_WRITEREQUEST);
    record_incoming_msg(w);

    if (chat_nonmodal) {
        bell();
        vkey_post_event(VKEY_EV_CHATMSG);
        return 1;
    }

    char buf[ANSILINELEN];
    format_msg_alert(buf, sizeof(buf), w->from_userid, w->text, w->msgmode);
    outmsg(buf);
    bell();

    /* Already sitting in an unacknowledged alert waiting for any user key:
     * bump our own msgcount (shown as "收到N則訊息" in userlist) without
     * nesting vkey(). */
    if (in_msg_alert) {
        if (currutmp->msgcount < 99)
            currutmp->msgcount++;
        refresh();
        return 1;
    }

    if (!can_pop_msg_ui()) {
        refresh();
        return 1;
    }

    unsigned char cs0 = currutmp->chat_state;
    int currstat0 = currstat;
    unsigned char mode0 = currutmp->mode;

    in_msg_alert = true;
    currutmp->mode = 0;
    currutmp->chat_state = CHAT_STATE_HIT;
    currutmp->msgcount = 1;
    currstat = HIT;

    /* Wait for any user input; while idle here, userlist shows "收到N則訊息". */
    vkey();

    currutmp->msgcount = 0;
    currutmp->chat_state = cs0;
    currutmp->mode = mode0;
    currstat = currstat0;
    in_msg_alert = false;
    return 1;
}

/* ------------------------------------------------------------------------- */
/* Unified Full-Screen Chat Window Engine (chat message / chatroom)          */
/* ------------------------------------------------------------------------- */

typedef struct CHAT_UI_CTX {
    chat_msg_type_t type;
    int  abort;
    int  abort_vget;
    void *arg;

    /* storage */
    char store_key[CHAT_KEY_SIZE];
    int  scroll_offset;         /* 0 = at bottom (live), >0 = scrolled up */
    int  view_floor;            /* first record index shown (set by /clear) */
    int  selected_idx;          /* >=0: highlighted record index in store_key */
    int  shown_count;           /* record count in store_key last drawn */
    bool rendering_selected;
    bool input_empty;           /* true if vget input buffer is currently empty */

    /* display */
    int  line;                  /* next row to append in streaming mode */
    int  reset_scr;
    const char *sep_msg;
    int  sep_msg_width;

    /* input */
    const int MAX_INPUT_LEN;
    int  vget_flags;
    bool exit_on_empty;         /* true for the message UI */
    bool confirm_ctrl_c;        /* true for chatroom */

    /* network & identities */
    int  local_echo;
    int  fd;                    /* -1 for the message UI */
    char *remote_id;
    char *local_id;

    /* callbacks */
    void (*header)      (struct CHAT_UI_CTX *);
    void (*top_bar)     (struct CHAT_UI_CTX *); /* row 1 (tabs or separator) */
    void (*prompt)      (struct CHAT_UI_CTX *);
    void (*footer)      (struct CHAT_UI_CTX *);
    int  (*peek_key)    (struct CHAT_UI_CTX *, int key);
    int  (*peek_cmd)    (struct CHAT_UI_CTX *, const char *buf, int is_local);
    void (*render_rec)  (struct CHAT_UI_CTX *, const chat_rec_t *rec);
    void (*on_input)    (struct CHAT_UI_CTX *, const char *buf);
    void (*init_session)(struct CHAT_UI_CTX *);
    void (*end_session) (struct CHAT_UI_CTX *);
} CHAT_UI_CTX;

static int
chat_partial_match(const char *buf, const char *cmd)
{
    int i = 0;
    while (*buf && *cmd && tolower((unsigned char)*buf) == tolower((unsigned char)*cmd)) {
        buf++;
        cmd++;
        i++;
    }
    if (i > 0 && (*buf == 0 || *buf == ' '))
        return i;
    return 0;
}

static void
chat_ui_header(CHAT_UI_CTX *ctx)
{
    move(0, 0);
    clrtoeol();
    if (ctx->header)
        ctx->header(ctx);
}

static void
chat_ui_footer(CHAT_UI_CTX *ctx)
{
    move(b_lines, 0);
    clrtoeol();
    if (ctx->footer)
        ctx->footer(ctx);
}

static void
chat_ui_separators(CHAT_UI_CTX *ctx)
{
    /* Row 1: custom top bar (e.g. peer tabs) or standard separator */
    move(CCW_INIT_LINE - 1, 0);
    clrtoeol();
    if (ctx->top_bar) {
        ctx->top_bar(ctx);
    } else {
        vpad(t_columns - 2, "─");
    }
    outc('\n');

    /* Row CCW_STOP_LINE (t_lines - 3): footer separator */
    move(CCW_STOP_LINE, 0);
    clrtoeol();
    if (ctx->scroll_offset > 0) {
        char scrmsg[64];
        snprintf(scrmsg, sizeof(scrmsg),
                 " [回顧模式: 往上 %d 筆，PgDn 回最新] ",
                 ctx->scroll_offset);
        int w = (int)stream_width(scrmsg);
        vpad(t_columns - 2 - w, "─");
        outs(scrmsg);
    } else {
        int w = ctx->sep_msg_width ? ctx->sep_msg_width :
                ctx->sep_msg ? (int)stream_width(ctx->sep_msg) : 0;
        vpad(t_columns - 2 - w, "─");
        if (w)
            outs(ctx->sep_msg);
    }
    outc('\n');
}

static void
chat_ui_prompt(CHAT_UI_CTX *ctx)
{
    move(t_lines - 2, 0);
    clrtoeol();
    if (ctx->prompt) {
        ctx->prompt(ctx);
    } else {
        prints("%s: ", ctx->local_id);
    }
}

static void
chat_ui_default_render_rec(CHAT_UI_CTX *ctx, const chat_rec_t *rec)
{
    time_t ts = rec->published ? rec->published : time4_to_time(now);
    struct tm tm;
    char tbuf[8];
    localtime_r(&ts, &tm);
    snprintf(tbuf, sizeof(tbuf), "%02d:%02d", tm.tm_hour, tm.tm_min);

    if (rec->flags & CHAT_REC_SYSTEM) {
        prints(ANSI_COLOR(1;30) "%s " ANSI_RESET "%s", tbuf, rec->content);
    } else if (rec->flags & CHAT_REC_OUTGOING) {
        bool show_target = (ctx && strcmp(ctx->store_key, CHAT_KEY_ALL) == 0 &&
                            rec->recipient[0]);
        char disp_target[IDLEN + 16] = "";
        if (show_target) {
            int pmode = chat_peer_msgmode(rec->msgmode, false);
            const chat_resolver_t *r = resolver_by_msgmode(pmode);
            if (r && r->display_name)
                r->display_name(pmode, rec->recipient, disp_target, sizeof(disp_target));
            else
                STRLCPY(disp_target, rec->recipient);
        }
        int w = (int)stream_width(rec->content) + 6; /* " HH:MM" */
        if (show_target)
            w += 2 + (int)stream_width(disp_target) + 2; /* "→target: " */
        int col = t_columns - 1 - w;
        if (col < 0)
            col = 0;

        int y, x;
        getyx(&y, &x);
        (void)x;
        move(y, col);
        if (show_target) {
            outs(ANSI_COLOR(0;36) "→");
            outs(disp_target);
            outs(": ");
        }
        outs(ANSI_COLOR(1;37));
        outs(rec->content);
        prints(ANSI_COLOR(1;30) " %s" ANSI_RESET, tbuf);
    } else {
        int pmode = chat_peer_msgmode(rec->msgmode, true);
        const chat_resolver_t *r = resolver_by_msgmode(pmode);
        char disp_sender[IDLEN + 16];
        if (r && r->display_name)
            r->display_name(pmode, rec->creator, disp_sender, sizeof(disp_sender));
        else
            STRLCPY(disp_sender, rec->creator);

        if (ctx && ctx->rendering_selected) {
            outs(ANSI_COLOR(7));
            prints("%s %s: %s", tbuf, disp_sender, rec->content);
            outs(ANSI_RESET);
        } else {
            const char *color = (rec->type == CHAT_MSG && r && r->chat_color)
                                    ? r->chat_color(pmode) : NULL;
            prints(ANSI_COLOR(1;30) "%s ", tbuf);
            outs(color ? color : ANSI_COLOR(1;33));
            outs(disp_sender);
            outs(": " ANSI_RESET);
            outs(rec->content);
            outs(ANSI_RESET);
        }
    }
}

static void
chat_ui_redraw_history(CHAT_UI_CTX *ctx)
{
    int max_rows = CCW_STOP_LINE - CCW_INIT_LINE;
    if (max_rows <= 0)
        return;

    for (int r = CCW_INIT_LINE; r < CCW_STOP_LINE; r++) {
        move(r, 0);
        clrtoeol();
    }
    ctx->line = CCW_INIT_LINE;

    if (!ctx->store_key[0])
        return;

    chat_rec_t *recs = (chat_rec_t *)malloc((size_t)max_rows * sizeof(chat_rec_t));
    if (!recs)
        return;

    int total = chat_store_count(ctx->store_key);
    ctx->shown_count = total;
    int floor = ctx->view_floor;
    if (floor < 0)
        floor = 0;
    if (floor > total)
        floor = total;
    int vis = total - floor;
    int off = ctx->scroll_offset;
    if (off < 0)
        off = 0;
    if (vis > 0 && off >= vis)
        off = vis - 1;
    int end = total - off;
    int start = end - max_rows;
    if (start < floor)
        start = floor;

    int n = chat_store_read(ctx->store_key, start, recs, end - start);
    for (int i = 0; i < n; i++) {
        move(ctx->line, 0);
        ctx->line++;
        ctx->rendering_selected = (ctx->selected_idx >= 0 &&
                                   ctx->selected_idx == start + i);
        if (ctx->render_rec)
            ctx->render_rec(ctx, &recs[i]);
        else
            chat_ui_default_render_rec(ctx, &recs[i]);
    }
    ctx->rendering_selected = false;
    free(recs);
}

static void
chat_ui_print_rec(CHAT_UI_CTX *ctx, const chat_rec_t *rec)
{
    int y, x;
    getyx(&y, &x);

    if (ctx->line < CCW_STOP_LINE) {
        move(ctx->line, 0);
        clrtoeol();
        ctx->line++;
        if (ctx->render_rec)
            ctx->render_rec(ctx, rec);
        else
            chat_ui_default_render_rec(ctx, rec);
        if (ctx->store_key[0])
            ctx->shown_count = chat_store_count(ctx->store_key);
    } else {
        chat_ui_redraw_history(ctx);
    }

    move(y, x);
}

static void
chat_ui_print_sysmsg(CHAT_UI_CTX *ctx, const char *text, bool store)
{
    chat_rec_t rec;
    memset(&rec, 0, sizeof(rec));
    rec.published = time4_to_time(now);
    rec.type = (uint8_t)ctx->type;
    rec.flags = CHAT_REC_SYSTEM | (store ? 0 : CHAT_REC_TRANSIENT);
    STRLCPY(rec.content, text);

    if (ctx->store_key[0])
        chat_store_append(ctx->store_key, &rec);
    if (ctx->scroll_offset == 0)
        chat_ui_print_rec(ctx, &rec);
}

static void
chat_ui_reset_scr(CHAT_UI_CTX *ctx)
{
    clear();
    chat_ui_header(ctx);
    chat_ui_separators(ctx);
    chat_ui_redraw_history(ctx);
    chat_ui_footer(ctx);
    chat_ui_prompt(ctx);
    ctx->reset_scr = 0;
}

static void
chat_ui_scroll(CHAT_UI_CTX *ctx, int delta)
{
    /* /clear only cleared the screen: scrolling back shows it all again. */
    bool unclear = (delta > 0 && ctx->view_floor > 0);
    if (unclear)
        ctx->view_floor = 0;

    int total = chat_store_count(ctx->store_key);
    int floor = ctx->view_floor;
    if (floor < 0)
        floor = 0;
    if (floor > total)
        floor = total;
    int vis = total - floor;
    int max_rows = CCW_STOP_LINE - CCW_INIT_LINE;
    int max_off = (vis > max_rows) ? (vis - max_rows) : 0;

    int next = ctx->scroll_offset + delta;
    if (next < 0)
        next = 0;
    if (next > max_off)
        next = max_off;

    if (next == ctx->scroll_offset && !unclear)
        return;

    int y, x;
    getyx(&y, &x);
    ctx->scroll_offset = next;
    chat_ui_separators(ctx);
    chat_ui_redraw_history(ctx);
    move(y, x);
}

/* Ctrl-S: mail what came since the last Ctrl-S (/clear or not) to ourselves. */
static void
chat_ui_save_mail(CHAT_UI_CTX *ctx)
{
    if (!ctx->store_key[0])
        return;
    int total = chat_store_count(ctx->store_key);
    int start = chat_mark_get(ctx->store_key);
    if (start > total)
        start = 0;
    /* Transient notices (help, our own "saved") don't count as new. */
    bool any = false;
    chat_rec_t rec;
    for (int i = start; !any && i < total; i++)
        any = chat_store_read(ctx->store_key, i, &rec, 1) == 1 &&
              !(rec.flags & CHAT_REC_TRANSIENT);
    if (!any) {
        chat_ui_print_sysmsg(ctx, "◆ 上次存檔後沒有新的對話。", false);
        return;
    }

    char name[IDLEN + 16] = "", subj[STRLEN], header[STRLEN];
    if (ctx->type == CHATROOM_MSG) {
        snprintf(subj, sizeof(subj), CHAT_CAP_CHATROOM "記錄 [%s]",
                 ctx->remote_id ? ctx->remote_id : "");
    } else {
        for (int i = 0; i < chat_peer_count; i++) {
            if (strcmp(chat_peers[i].key, ctx->store_key) == 0) {
                chat_peer_tab_name(&chat_peers[i], name, sizeof(name));
                break;
            }
        }
        snprintf(subj, sizeof(subj), CHAT_CAP_MESSAGE "記錄 (%s)",
                 name[0] ? name : "全部");
    }
    syncnow();
    snprintf(header, sizeof(header), "[%s] %s", Cdatelite4(&now), subj);

    char fpath[PATHLEN];
    scratch_path(fpath, sizeof(fpath), "chat_export");
    int r = chat_store_export_text(ctx->store_key, start, fpath, header);
    if (r == 0)
        r = mail_send_file(cuser.userid, subj, fpath, "[備.忘.錄]");
    unlink(fpath);
    if (r == 0)
        chat_mark_set(ctx->store_key, total);
    chat_ui_print_sysmsg(ctx, r == 0 ? "◆ 對話內容已存入信箱。" :
                                       "◆ 錯誤: 無法存入信箱。", false);
}

static int
chat_ui_vgetcb_peek(int key, VGET_RUNTIME *prt, void *instance)
{
    CHAT_UI_CTX *ctx = (CHAT_UI_CTX *)instance;
    assert(ctx);
    ctx->input_empty = (!prt || prt->iend == 0);

    if (ctx->peek_key && ctx->peek_key(ctx, key))
        return (ctx->abort_vget || ctx->abort) ? VGETCB_ABORT : VGETCB_NEXT;

    if (ctx->abort_vget || ctx->abort)
        return VGETCB_ABORT;

    int page = (CCW_STOP_LINE - CCW_INIT_LINE) / 2;
    if (page < 1)
        page = 1;

    switch (key) {
    case KEY_PGUP:
        chat_ui_scroll(ctx, page);
        return VGETCB_NEXT;

    case KEY_PGDN:
        chat_ui_scroll(ctx, -page);
        return VGETCB_NEXT;

    case Ctrl('S'):
        chat_ui_save_mail(ctx);
        return VGETCB_NEXT;

    case Ctrl('C'):
        if (!ctx->confirm_ctrl_c) {
            ctx->abort = 1;
            return VGETCB_ABORT;
        } else {
            VREFSCR scr = vscr_save();
            int saved_fd = (ctx->fd >= 0) ? vkey_detach() : -1;

            if (vans("確定要離開嗎? [y/N]: ") == 'y')
                ctx->abort = YEA;

            if (saved_fd >= 0)
                vkey_attach(saved_fd);
            vscr_restore(scr);
        }
        if (ctx->abort_vget || ctx->abort)
            return VGETCB_ABORT;
        return VGETCB_NEXT;
    }

    return VGETCB_NONE;
}

static int
chat_ui_run(CHAT_UI_CTX *ctx)
{
    char inbuf[STRLEN];
    VGET_CALLBACKS vgetcb = { chat_ui_vgetcb_peek };

    assert(ctx->MAX_INPUT_LEN > 2 && ctx->MAX_INPUT_LEN <= CCW_MAX_INPUT_LEN);

    if (ctx->init_session)
        ctx->init_session(ctx);
    chat_ui_reset_scr(ctx);

    while (!ctx->abort) {
        if (ctx->reset_scr) {
            chat_ui_reset_scr(ctx);
        } else {
            chat_ui_footer(ctx);
            chat_ui_prompt(ctx);
            if (ctx->reset_scr)
                chat_ui_reset_scr(ctx);
        }

        ctx->abort_vget = 0;
        vgetstring(inbuf, ctx->MAX_INPUT_LEN, ctx->vget_flags, "",
                   &vgetcb, ctx);

        if (ctx->abort)
            break;
        if (ctx->abort_vget)
            continue;

        trim(inbuf);
        if (!*inbuf) {
            if (ctx->exit_on_empty) {
                ctx->abort = 1;
                break;
            }
            continue;
        }

        if (ctx->peek_cmd && ctx->peek_cmd(ctx, inbuf, 1))
            continue;

        if (ctx->on_input)
            ctx->on_input(ctx, inbuf);
    }

    if (ctx->end_session)
        ctx->end_session(ctx);

    return 0;
}

/* ------------------------------------------------------------------------- */
/* UI 1: chat message (CHAT_MSG) - Full-Screen Multi-Peer Window            */
/* ------------------------------------------------------------------------- */

typedef struct chat_msg_ext_t {
    int      tab_idx;           /* 0 = _all, 1..chat_peer_count = peer */
    char     selected_key[CHAT_KEY_SIZE]; /* Ctrl-R selected peer in [all] */
    bool     ofo_selecting;     /* UF_CHAT_OFO: picking the target, not typing */
} chat_msg_ext_t;

static chat_peer_t *
msg_ui_active_peer(const chat_msg_ext_t *ext)
{
    if (chat_peer_count <= 0)
        return NULL;
    if (ext->tab_idx <= 0) {
        if (ext->selected_key[0]) {
            for (int i = 0; i < chat_peer_count; i++) {
                if (strcmp(chat_peers[i].key, ext->selected_key) == 0)
                    return &chat_peers[i];
            }
        }
        return &chat_peers[0]; /* On _all tab, default to most recent peer */
    }
    if (ext->tab_idx > chat_peer_count)
        return &chat_peers[0];
    return &chat_peers[ext->tab_idx - 1];
}

/* The uid shown with CHATMSG in the user list; never an angel's. */
static int
msg_ui_peer_person(const chat_peer_t *p)
{
    if (!p || !p->userid[0] || resolver_by_msgmode(p->msgmode))
        return 0;
    return searchuser(p->userid, NULL);
}

static void
msg_ui_sync_tab(CHAT_UI_CTX *ctx)
{
    chat_msg_ext_t *ext = (chat_msg_ext_t *)ctx->arg;
    if (ext->tab_idx > chat_peer_count)
        ext->tab_idx = chat_peer_count;
    if (ext->tab_idx <= 0) {
        STRLCPY(ctx->store_key, CHAT_KEY_ALL);
        STRLCPY(active_msg_key, CHAT_KEY_ALL);
    } else {
        chat_peer_t *p = &chat_peers[ext->tab_idx - 1];
        p->unread = 0;
        STRLCPY(ctx->store_key, p->key);
        STRLCPY(active_msg_key, p->key);
    }
    currutmp->destperson = ext->tab_idx > 0 ?
        msg_ui_peer_person(&chat_peers[ext->tab_idx - 1]) : 0;
    ctx->view_floor = 0;
    ctx->scroll_offset = 0;
    ctx->selected_idx = -1;
    ext->selected_key[0] = '\0';
}

static void
msg_ui_header(CHAT_UI_CTX *ctx)
{
    chat_msg_ext_t *ext = (chat_msg_ext_t *)ctx->arg;
    char right[64];
    if (ext->tab_idx <= 0) {
        snprintf(right, sizeof(right), "%s → 全部 (%d 位對象)",
                 cuser.userid, chat_peer_count);
    } else {
        chat_peer_t *p = &chat_peers[ext->tab_idx - 1];
        const chat_resolver_t *r = resolver_by_msgmode(p->msgmode);
        if (!r || !r->title ||
            !r->title(p->msgmode, p->userid, right, sizeof(right))) {
            char name[IDLEN + 16];
            chat_peer_tab_name(p, name, sizeof(name));
            snprintf(right, sizeof(right), "%s → %s", cuser.userid, name);
        }
    }
    vs_draw_hdr2(CHAT_CAP_MESSAGE, right);
}

static void
msg_ui_top_bar(CHAT_UI_CTX *ctx)
{
    chat_msg_ext_t *ext = (chat_msg_ext_t *)ctx->arg;
    int col = 0;

    /* Tab 0: 全部 */
    if (ext->tab_idx == 0)
        outs(ANSI_COLOR(1;33;44) "[全部]" ANSI_RESET " ");
    else
        outs(ANSI_COLOR(0;37;40) " 全部 " ANSI_RESET " ");
    col += 7;

    for (int i = 0; i < chat_peer_count && col < t_columns - 14; i++) {
        char name[IDLEN + 16];
        chat_peer_tab_name(&chat_peers[i], name, sizeof(name));
        bool sel = (ext->tab_idx == i + 1);
        const char *mark = chat_peers[i].unread > 0 ? "*" : "";
        char item[IDLEN + 24];
        snprintf(item, sizeof(item), sel ? "[%s%s]" : " %s%s ", name, mark);
        int w = (int)stream_width(item);
        if (col + w + 1 >= t_columns)
            break;
        if (sel)
            outs(ANSI_COLOR(1;33;44));
        else if (chat_peers[i].unread > 0)
            outs(ANSI_COLOR(1;37;45));
        else
            outs(ANSI_COLOR(0;36));
        outs(item);
        outs(ANSI_RESET " ");
        col += w + 1;
    }
}

static void
msg_ui_footer(CHAT_UI_CTX *ctx)
{
    chat_msg_ext_t *ext = (chat_msg_ext_t *)ctx->arg;
    if (ext->ofo_selecting) {
        vs_footer(CHAT_CAP_MESSAGE,
                  " (^R/↓)下一位 (^T/↑)上一位 (Enter)開始輸入\t(←/^C)離開 ");
        return;
    }
    vs_footer(CHAT_CAP_MESSAGE,
              " (Tab/S-Tab)切換對象 (PgUp/PgDn)回顧 (^Z)說明\t(^C/空行)離開 ");
}

static void
msg_ui_prompt(CHAT_UI_CTX *ctx)
{
    chat_msg_ext_t *ext = (chat_msg_ext_t *)ctx->arg;
    chat_peer_t *p = msg_ui_active_peer(ext);
    if (!p) {
        outs("無對話對象: ");
        return;
    }
    const chat_resolver_t *r = resolver_by_msgmode(p->msgmode);
    if (r) {
        const char *prompt_str = NULL;
        r->reply(p->msgmode, p->userid, false, &prompt_str);
        outs(prompt_str ? prompt_str : "訊息: ");
    } else {
        prints(PROMPT_STD " ", p->userid);
    }
}

static void
msg_ui_switch_tab(CHAT_UI_CTX *ctx, int delta)
{
    chat_msg_ext_t *ext = (chat_msg_ext_t *)ctx->arg;
    int total_tabs = chat_peer_count + 1;
    if (total_tabs <= 1)
        return;
    ext->tab_idx = (ext->tab_idx + delta + total_tabs) % total_tabs;
    msg_ui_sync_tab(ctx);
    ctx->reset_scr = 1;
    ctx->abort_vget = 1;
}

static void
msg_ui_handle_incoming(CHAT_UI_CTX *ctx)
{
    chat_msg_ext_t *ext = (chat_msg_ext_t *)ctx->arg;

    /* Preserve selected peer across MRU reorder if we were on a specific peer */
    char prev_key[CHAT_KEY_SIZE];
    STRLCPY(prev_key, ctx->store_key);
    if (strcmp(prev_key, CHAT_KEY_ALL) != 0) {
        for (int i = 0; i < chat_peer_count; i++) {
            if (strcmp(chat_peers[i].key, prev_key) == 0) {
                ext->tab_idx = i + 1;
                chat_peers[i].unread = 0;
                break;
            }
        }
    }

    int y, x;
    getyx(&y, &x);
    /* Redraw header and top tab bar to reflect any new peer or unread mark */
    chat_ui_header(ctx);
    move(1, 0);
    clrtoeol();
    msg_ui_top_bar(ctx);

    /* If we are at the bottom, display newly arrived records for active view */
    bool active_updated = false;
    if (ctx->scroll_offset == 0) {
        int cur_total = chat_store_count(ctx->store_key);
        if (cur_total != ctx->shown_count) {
            chat_ui_redraw_history(ctx);
            active_updated = true;
        }
    }

    /* When viewing a specific peer tab and a message arrives from another tab,
     * show the standard 1-line alert at the bottom without switching. */
    if (!active_updated && ext->tab_idx > 0 && last_incoming_key[0] &&
        strcmp(last_incoming_key, ctx->store_key) != 0) {
        int n = chat_store_count(last_incoming_key);
        chat_rec_t rec;
        if (n > 0 && chat_store_read(last_incoming_key, n - 1, &rec, 1) == 1 &&
            (rec.flags & CHAT_REC_INCOMING)) {
            char alert[ANSILINELEN];
            format_msg_alert(alert, sizeof(alert), rec.creator, rec.content,
                               rec.msgmode);
            outmsg(alert);
        }
    }

    /* On [全部] without a pinned Ctrl-R target, refresh the prompt if the
     * input buffer is empty so it matches the new most-recent peer. */
    if (ext->tab_idx == 0 && !ext->selected_key[0] && ctx->input_empty)
        ctx->abort_vget = 1;

    move(y, x);
}

static void
msg_ui_select_prev_incoming(CHAT_UI_CTX *ctx)
{
    chat_msg_ext_t *ext = (chat_msg_ext_t *)ctx->arg;
    int total = chat_store_count(CHAT_KEY_ALL);
    if (total <= 0)
        return;

    int start_from = (ctx->selected_idx >= 0) ? (ctx->selected_idx - 1) : (total - 1);
    int found = -1;
    chat_rec_t rec;

    for (int pass = 0; pass < 2 && found < 0; pass++) {
        int i = (pass == 0) ? start_from : (total - 1);
        int stop = (pass == 0) ? 0 : (start_from + 1);
        for (; i >= stop; i--) {
            if (chat_store_read(CHAT_KEY_ALL, i, &rec, 1) == 1 &&
                (rec.flags & CHAT_REC_INCOMING)) {
                found = i;
                break;
            }
        }
    }
    if (found < 0)
        return;

    ctx->selected_idx = found;
    chat_make_peer_key(chat_peer_msgmode(rec.msgmode, true),
                       rec.creator, rec.peer_pid,
                       ext->selected_key, sizeof(ext->selected_key));

    int max_rows = CCW_STOP_LINE - CCW_INIT_LINE;
    if (max_rows > 0) {
        int win_end = total - ctx->scroll_offset;
        int win_start = win_end - max_rows;
        if (win_start < 0)
            win_start = 0;
        if (found < win_start) {
            ctx->scroll_offset = total - (found + max_rows);
            if (ctx->scroll_offset < 0)
                ctx->scroll_offset = 0;
        } else if (found >= win_end) {
            ctx->scroll_offset = total - 1 - found;
            if (ctx->scroll_offset < 0)
                ctx->scroll_offset = 0;
        }
    }

    chat_ui_separators(ctx);
    chat_ui_redraw_history(ctx);
    ctx->abort_vget = 1;
}

static void
msg_ui_ofo_switch(CHAT_UI_CTX *ctx, int delta)
{
    chat_msg_ext_t *ext = (chat_msg_ext_t *)ctx->arg;
    if (chat_peer_count <= 0)
        return;
    int i = ext->tab_idx > 0 ? ext->tab_idx - 1 : 0;
    ext->tab_idx = (i + delta + chat_peer_count) % chat_peer_count + 1;
    msg_ui_sync_tab(ctx);
    ctx->reset_scr = 1;
    ctx->abort_vget = 1;
}

static void
msg_ui_ofo_done(CHAT_UI_CTX *ctx)
{
    chat_msg_ext_t *ext = (chat_msg_ext_t *)ctx->arg;
    int y, x;
    ext->ofo_selecting = false;
    getyx(&y, &x);
    chat_ui_footer(ctx);
    move(y, x);
}

/* Like the old OFO UI: ^R and arrows pick the peer, Enter starts typing. */
static int
msg_ui_ofo_peek_key(CHAT_UI_CTX *ctx, int key)
{
    switch (key) {
    case Ctrl('R'):
    case KEY_DOWN:
        msg_ui_ofo_switch(ctx, 1);
        return 1;

    case Ctrl('T'):
    case KEY_UP:
        msg_ui_ofo_switch(ctx, -1);
        return 1;

    case KEY_LEFT:
        ctx->abort = 1;
        return 1;

    case KEY_ENTER:
        msg_ui_ofo_done(ctx);
        return ctx->input_empty;
    }
    if (vkey_isprint(key))
        msg_ui_ofo_done(ctx);
    return 0;
}

static int
msg_ui_peek_key(CHAT_UI_CTX *ctx, int key)
{
    chat_msg_ext_t *ext = (chat_msg_ext_t *)ctx->arg;
    if (ext->ofo_selecting && key != I_EV_CHATMSG &&
        msg_ui_ofo_peek_key(ctx, key))
        return 1;

    switch (key) {
    case I_EV_CHATMSG:
        msg_ui_handle_incoming(ctx);
        return 1;

    case Ctrl('R'):
        if (ext->tab_idx <= 0) {
            msg_ui_select_prev_incoming(ctx);
        } else if (last_incoming_key[0]) {
            for (int i = 0; i < chat_peer_count; i++) {
                if (strcmp(chat_peers[i].key, last_incoming_key) == 0) {
                    if (ext->tab_idx != i + 1) {
                        ext->tab_idx = i + 1;
                        msg_ui_sync_tab(ctx);
                        ctx->reset_scr = 1;
                        ctx->abort_vget = 1;
                    }
                    break;
                }
            }
        }
        return 1;

    case KEY_TAB:
    case Ctrl('F'):
        msg_ui_switch_tab(ctx, 1);
        return 1;

    case KEY_STAB:
    case Ctrl('G'):
        msg_ui_switch_tab(ctx, -1);
        return 1;

    case Ctrl('Z'):
    case KEY_F1:
        chat_ui_print_sysmsg(ctx,
            "◆ 【說明】分頁：[全部] 彙整所有訊息，其餘分頁為各對話對象(未讀標示 *)。",
            false);
        chat_ui_print_sysmsg(ctx,
            "◆ 開啟時若有未讀訊息會先切到該分頁，否則回到上次離開的分頁。",
            false);
        chat_ui_print_sysmsg(ctx,
            "◆ 切頁：Tab / Shift-Tab (^F / ^G) 切換分頁；新來訊會移到分頁最前。",
            false);
        chat_ui_print_sysmsg(ctx,
            "◆ Ctrl-R：[全部] 往前回選訊息並指定回覆對象；其他分頁切至最新來訊。",
            false);
        chat_ui_print_sysmsg(ctx,
            "◆ 捲動：訊息超過一頁時按 PageUp / PageDown 可以捲動。",
            false);
        chat_ui_print_sysmsg(ctx,
            "◆ 通知：在[全部]或對話對象來訊會直接顯示，其它對象訊息顯示在底部。",
            false);
        chat_ui_print_sysmsg(ctx,
            "◆ /clear (/c) 清除畫面 (PgUp 可再看到)；Ctrl-S 把上次存後的對話寄回信箱。",
            false);
        chat_ui_print_sysmsg(ctx,
            "◆ 離開：輸入空行（直接按Enter）就可以離開，或是按 Ctrl-C。",
            false);
        return 1;
    }
    return 0;
}

/* /clear (/c, /cls) only hides what is on screen; the store is kept. */
static int
msg_ui_peek_cmd(CHAT_UI_CTX *ctx, const char *buf, int is_local GCC_UNUSED)
{
    if (buf[0] != CHAT_CMD_PREFIX)
        return 0;
    buf++;
    if (chat_partial_match(buf, "clear") || chat_partial_match(buf, "cls")) {
        ctx->view_floor = chat_store_count(ctx->store_key);
        ctx->scroll_offset = 0;
        ctx->reset_scr = 1;
        return 1;
    }
    return 0;
}

static void
msg_ui_on_input(CHAT_UI_CTX *ctx, const char *buf)
{
    chat_msg_ext_t *ext = (chat_msg_ext_t *)ctx->arg;
    chat_peer_t *p = msg_ui_active_peer(ext);
    if (!p) {
        chat_ui_print_sysmsg(ctx, "◆ 目前沒有可回覆的對象。", false);
        return;
    }

    if (!ipc_is_connected() && ipc_check_reconnect() < 0) {
        chat_ui_print_sysmsg(ctx, "◆ " MSG_IPC_ERR, false);
        return;
    }

    if (!chatmsg_check_own_pager(true))
        return;

    const chat_resolver_t *r = resolver_by_msgmode(p->msgmode);
    const char *unused_prompt = NULL;
    int flag = r ? r->reply(p->msgmode, p->userid, false, &unused_prompt)
                 : CHATMSG_SEND_GENERAL;

    userinfo_t *uin = resolve_peer_userinfo(p);
    if (!chatmsg_validate_recipient(flag, p->userid, uin)) {
        bell();
        chat_ui_print_sysmsg(ctx, "◆ " ERR_TARGET_NOT_ONLINE, false);
        return;
    }

    char msg[STRLEN];
    STRLCPY(msg, buf);
    strip_control_sequence(msg, msg);
    if (!*msg)
        return;

    int fri_stat = friend_stat(currutmp, uin);
    if (content_check(CONTENT_KIND_CHATMSG, p->userid,
                      (fri_stat & HFM) ? CONTENT_F_FRIEND : 0, 0, NULL, NULL,
                      msg)) {
        ctx->reset_scr = 1;
        return;
    }

    if (chatmsg_is_rejected(flag, uin, fri_stat)) {
        chat_ui_print_sysmsg(ctx, "◆ 對方拒收。", false);
        return;
    }

    if (!chatmsg_log_to_file(p->userid, msg)) {
        ctx->reset_scr = 1;
        return;
    }

    char errbuf[128] = "";
    char destid[IDLEN + 1];
    STRLCPY(destid, p->userid);
    int res = chat_msg_deliver(flag, destid, msg, uin,
                                 errbuf, sizeof(errbuf));
    if (res < 0) {
        chat_ui_print_sysmsg(ctx, errbuf[0] ? errbuf : "◆ 傳送失敗。", false);
        return;
    }

    /* Clear Ctrl-R selection after replying in [all] */
    if (ctx->selected_idx >= 0) {
        ctx->selected_idx = -1;
        ext->selected_key[0] = '\0';
        ctx->scroll_offset = 0;
        ctx->reset_scr = 1;
        return;
    }

    /* Print the outgoing record immediately if at bottom */
    if (ctx->scroll_offset == 0) {
        chat_rec_t rec;
        memset(&rec, 0, sizeof(rec));
        rec.published = time4_to_time(now);
        rec.peer_pid = uin->pid;
        rec.type = CHAT_MSG;
        rec.flags = CHAT_REC_OUTGOING;
        rec.msgmode = (int16_t)chatmsg_flag_to_msgmode(flag);
        STRLCPY(rec.creator, cuser.userid);
        STRLCPY(rec.recipient, destid);
        STRLCPY(rec.content, msg);
        chat_ui_print_rec(ctx, &rec);
    }

    /* Re-sync tab index in case peer moved to MRU slot 0 */
    if (ext->tab_idx > 0) {
        ext->tab_idx = 1;
        msg_ui_sync_tab(ctx);
        move(1, 0);
        clrtoeol();
        msg_ui_top_bar(ctx);
    }
}

/* focus_key: open on that peer's tab (talk), else on unread or last tab. */
static void
chat_ui_message_run(const char *focus_key)
{

    in_msg_ui = true;
    unsigned char mode0 = currutmp->mode;
    int currstat0 = currstat, destmode0 = currutmp->destmode;
    uint32_t destperson0 = currutmp->destperson;
    setutmpmode(CHATMSG);
    VREFSCR scr = vscr_save();
    int saved_fd = vkey_detach();
    bool prev_nonmodal = chat_set_nonmodal(true);

    char local_id[IDLEN + 1];
    STRLCPY(local_id, cuser.userid);

    int init_tab = (chat_peer_count > 0) ? 1 : 0;
    bool has_unread = false;
    for (int i = 0; focus_key && i < chat_peer_count; i++) {
        if (strcmp(chat_peers[i].key, focus_key) == 0) {
            init_tab = i + 1;
            has_unread = true; /* skip the fallbacks below */
            break;
        }
    }
    for (int i = 0; !has_unread && i < chat_peer_count; i++) {
        if (chat_peers[i].unread > 0) {
            init_tab = i + 1;
            has_unread = true;
            break;
        }
    }
    if (!has_unread && last_msg_key[0]) {
        if (strcmp(last_msg_key, CHAT_KEY_ALL) == 0) {
            init_tab = 0;
        } else {
            for (int i = 0; i < chat_peer_count; i++) {
                if (strcmp(chat_peers[i].key, last_msg_key) == 0) {
                    init_tab = i + 1;
                    break;
                }
            }
        }
    }

    bool ofo = HasUserFlag(UF_CHAT_OFO) && chat_peer_count > 0;
    if (ofo && !has_unread)
        init_tab = 1;   /* the most recent peer, as the old OFO UI */

    chat_msg_ext_t ext = {
        .tab_idx  = init_tab,
        .ofo_selecting = ofo,
    };

    CHAT_UI_CTX ctx = {
        .type           = CHAT_MSG,
        .selected_idx   = -1,
        .arg            = &ext,
        .MAX_INPUT_LEN  = CHAT_INPUT_SIZE,
        .vget_flags     = VGET_TRANSPARENT | VGET_EV_CHATMSG,
        .exit_on_empty  = true,
        .confirm_ctrl_c = false,
        .local_echo     = YEA,
        .fd             = -1,
        .local_id       = local_id,
        .sep_msg        = " ^Z 說明 ^C 離開 ",

        .header         = msg_ui_header,
        .top_bar        = msg_ui_top_bar,
        .footer         = msg_ui_footer,
        .prompt         = msg_ui_prompt,
        .peek_key       = msg_ui_peek_key,
        .peek_cmd       = msg_ui_peek_cmd,
        .on_input       = msg_ui_on_input,
    };

    msg_ui_sync_tab(&ctx);
    chat_ui_run(&ctx);

    STRLCPY(last_msg_key, ctx.store_key);
    active_msg_key[0] = '\0';
    chat_set_nonmodal(prev_nonmodal);
    if (saved_fd >= 0)
        vkey_attach(saved_fd);
    vscr_restore(scr);
    currutmp->destperson = destperson0;
    currutmp->destmode = destmode0;
    currutmp->mode = mode0;
    currstat = currstat0;
    in_msg_ui = false;
}

void
chat_ui_message(void)
{
    if (in_msg_ui || !currutmp || !can_send_chatmsg())
        return;
    if (chat_peer_count == 0 && chat_store_count(CHAT_KEY_ALL) == 0)
        return;
    chat_ui_message_run(NULL);
}

/*
 * talk: the message UI on uin's session, under the chat message pager
 * rules. Unlike the old talk there is no request to accept and no
 * session: it works as any other chat message.
 */
int
chat_ui_talk(userinfo_t *uin)
{
    if (in_msg_ui || !currutmp)
        return 0;
    if (!uin || !uin->pid || !*uin->userid) {
        vmsg(ERR_TARGET_NOT_ONLINE);
        return 0;
    }
    if (!ipc_is_connected() && ipc_check_reconnect() < 0) {
        vmsg(MSG_IPC_ERR);
        return 0;
    }
    int fri_stat = friend_stat(currutmp, uin);
    if (!chatmsg_writable_stat(uin, fri_stat) ||
        chatmsg_is_rejected(CHATMSG_SEND_GENERAL, uin, fri_stat)) {
        vmsg("對方不接受訊息。");
        return 0;
    }
    if (content_precheck(CONTENT_KIND_CHATMSG, uin->userid))
        return 0;
    if (!chatmsg_check_own_pager(false))
        return 0;

    char userid[IDLEN + 1], key[CHAT_KEY_SIZE];
    STRLCPY(userid, uin->userid);
    chat_make_peer_key(MSGMODE_WRITE, userid, uin->pid, key, sizeof(key));
    chat_peer_touch(key, userid, uin->pid, get_utmp_slot(uin), MSGMODE_WRITE,
                    false);

    STATINC(STAT_DOTALK);
    chat_ui_message_run(key);
    return 1;
}

/* ------------------------------------------------------------------------- */
/* Global Key Hook (Ctrl-R -> chat message UI)                               */
/* ------------------------------------------------------------------------- */

static int
chat_global_key_hook(int ch)
{
    if (ch != Ctrl('R'))
        return ch;

    if (!is_login_ready || !currutmp || in_msg_ui || !can_send_chatmsg())
        return ch;

    if (chat_peer_count == 0 && chat_store_count(CHAT_KEY_ALL) == 0)
        return ch;

    chat_ui_message();
    return KEY_INCOMPLETE;
}

void
chat_init_hooks(void)
{
    vkey_register_hook(VKEY_HOOK_PRIO_CHATMSG, chat_global_key_hook);
}

/* ------------------------------------------------------------------------- */
/* UI 3: chatroom (CHATROOM_MSG) - Multi-User Chatroom (xchatd)              */
/* ------------------------------------------------------------------------- */

typedef struct chatroom_ext_t {
    int     newmail;
    int     old_rows, old_cols;
    int     flood;
    time4_t lasttime;
    int     buf_remains;
    char    buf[128];
    char    topic[CHAT_TOPIC_LEN + 1];
} chatroom_ext_t;

static chatroom_ext_t *
chatroom_get_ext(CHAT_UI_CTX *ctx)
{
    assert(ctx->arg);
    return (chatroom_ext_t *)ctx->arg;
}

static void
chatroom_check_newmail(CHAT_UI_CTX *ctx)
{
    chatroom_ext_t *ext = chatroom_get_ext(ctx);
    if (ISNEWMAIL(currutmp)) {
        if (!ext->newmail) {
            chat_ui_print_sysmsg(ctx, "◆ 您有未讀的新信件。", false);
            ext->newmail = 1;
        }
    } else if (ext->newmail) {
        ext->newmail = 0;
    }
}

static void
chatroom_check_term_resize(CHAT_UI_CTX *ctx)
{
    chatroom_ext_t *ext = chatroom_get_ext(ctx);
    if (ext->old_rows != t_lines || ext->old_cols != t_columns) {
        ext->old_rows = t_lines;
        ext->old_cols = t_columns;
        ctx->reset_scr = YEA;
    }
}

static int
chatroom_send_raw(CHAT_UI_CTX *ctx, const char *buf)
{
    char genbuf[200];
    int len = SNPRINTF(genbuf, "%s\n", buf);
    assert(len < (int)sizeof(genbuf));
    if (len > (int)sizeof(genbuf))
        len = sizeof(genbuf);
    return (tosend(ctx->fd, genbuf, len, MSG_NOSIGNAL) == len);
}

static void
chatroom_end_session(CHAT_UI_CTX *ctx)
{
    chatroom_send_raw(ctx, "/bye");
}

static void
chatroom_header(CHAT_UI_CTX *ctx)
{
    vs_draw_hdr2(TEMPFORMAT(64, CHAT_CAP_CHATROOM " [%s]", ctx->remote_id),
                 TEMPFORMAT(STRLEN, "話題: %s",
                            chatroom_get_ext(ctx)->topic));
}

static void
chatroom_footer(CHAT_UI_CTX *ctx)
{
    chatroom_check_term_resize(ctx);

    if (ZA_Waiting()) {
        VREFSCR scr = vscr_save();
        vkey_detach();
        ZA_Enter();
        vkey_attach(ctx->fd);
        vscr_restore(scr);
    }

    vs_footer("聊天大廳",
              " (PgUp/PgDn)回顧" CHAT_CAP_CHAT "記錄 "
              "(Ctrl-Z)快速切換\t(Ctrl-C)離開" CHAT_CAP_CHAT);
}

static void
chatroom_prompt(CHAT_UI_CTX *ctx)
{
    prints("%-*s》", CHAT_ID_LEN, ctx->local_id);
}

#ifdef EXP_CHAT_HIGHLIGHTS
static int
word_match_index(const char *buf, const char *pattern, size_t szpat)
{
    const char *p = buf;
    if (!szpat)
        szpat = strlen(pattern);

    while ((p = mbs_strcasestr(p, pattern)) != NULL) {
        if (p > buf && isascii((unsigned char)*(p - 1)) &&
            isalnum((unsigned char)*(p - 1))) {
            p++;
            continue;
        }
        p += szpat;
        if (isascii((unsigned char)*p) && isalnum((unsigned char)*p)) {
            p++;
            continue;
        }
        return (int)(p - buf - (ptrdiff_t)szpat);
    }
    return -1;
}

static void
chatroom_print_highlights(CHAT_UI_CTX *ctx, const char *s)
{
    int m = -1, n;
    n = (int)strlen(cuser.userid);
    if (n > 2)
        m = word_match_index(s, cuser.userid, (size_t)n);
    if (m < 0) {
        n = (int)strlen(ctx->local_id);
        if (n > 2 || !isascii((unsigned char)ctx->local_id[0]))
            m = word_match_index(s, ctx->local_id, (size_t)n);
    }

    if (m >= 0) {
        outns(s, m);
        outs(ANSI_COLOR(1;33));
        outns(s + m, n);
        outs(ANSI_RESET);
        outs(s + m + n);
    } else {
        outs(s);
    }
}
#endif /* EXP_CHAT_HIGHLIGHTS */

static void
chatroom_render_rec(CHAT_UI_CTX *ctx GCC_UNUSED, const chat_rec_t *rec)
{
    const char *buf = rec->content;
#ifdef EXP_CHAT_HIGHLIGHTS
    size_t szid;
    if ((rec->flags & CHAT_REC_SYSTEM) || buf[0] == ' ' ||
        strchr(buf, ESC_CHR) || !strchr(buf, ':')) {
        outs(buf);
    } else if ((szid = strlen(ctx->local_id)) &&
               strncmp(buf, ctx->local_id, szid) == 0 &&
               buf[szid] == ':') {
        outs(ANSI_COLOR(1));
        outs(ctx->local_id);
        outs(ANSI_RESET);
        outs(buf + szid);
    } else {
        chatroom_print_highlights(ctx, buf);
    }
#else
    outs(buf);
#endif
    outs(ANSI_RESET);
}

static int
chatroom_recv(CHAT_UI_CTX *ctx)
{
    chatroom_ext_t *ext = chatroom_get_ext(ctx);
    int len = (int)sizeof(ext->buf) - ext->buf_remains - 1;
    int c = recv(ctx->fd, ext->buf + ext->buf_remains, len, 0);
    if (c <= 0)
        return -1;

    c += ext->buf_remains;
    char *bptr = ext->buf;

    while (c > 0) {
        len = (int)strlen(bptr) + 1;
        if (len > c && (size_t)len < (sizeof(ext->buf) / 2))
            break;

        if (*bptr != '/') {
            if (*bptr != '>' || PERM_HIDE(currutmp)) {
                chat_rec_t rec;
                memset(&rec, 0, sizeof(rec));
                rec.published = time4_to_time(now);
                rec.type = CHATROOM_MSG;
                rec.flags = CHAT_REC_INCOMING;
                STRLCPY(rec.content, bptr);
                chat_store_append(ctx->store_key, &rec);
                if (ctx->scroll_offset == 0)
                    chat_ui_print_rec(ctx, &rec);
            }
        } else switch (bptr[1]) {
        case 'c':
            chat_ui_reset_scr(ctx);
            break;

        case 'n':
            strlcpy(ctx->local_id, bptr + 2, CHAT_ID_LEN + 1);
            mbs_safe_trim(ctx->local_id);
            chat_ui_prompt(ctx);
            break;

        case 'r':
            strlcpy(ctx->remote_id, bptr + 2, CHAT_ROOM_LEN + 1);
            mbs_safe_trim(ctx->remote_id);
            chat_ui_header(ctx);
            break;

        case 't':
            strlcpy(ext->topic, bptr + 2, CHAT_TOPIC_LEN + 1);
            mbs_safe_trim(ext->topic);
            chat_ui_header(ctx);
            break;

        default:
            if (IS_ENABLED(CONFIG_DEBUG))
                assert(!"unknown xchatd response.");
            break;
        }

        c -= len;
        bptr += len;
    }

    if (c > 0) {
        memmove(ext->buf, bptr, sizeof(ext->buf) - (size_t)(bptr - ext->buf));
        ext->buf_remains = len - 1;
    } else {
        ext->buf_remains = 0;
    }
    return 0;
}

#ifdef EXP_ANTIFLOOD
static int
chatroom_anti_flood(CHAT_UI_CTX *ctx)
{
    chatroom_ext_t *ext = chatroom_get_ext(ctx);

    syncnow();
    if (time4_diff(now, ext->lasttime) < 3) {
        if (++ext->flood > 10) {
            const char *alert_msg = "請勿大量剪貼或造成洗板面的效果。";
            move(b_lines, 0);
            clrtoeol();
            bell();
            outs(alert_msg);
            doupdate();
            vkey_purge();
            while (vkey_poll(1 * MILLISECONDS))
                vkey_purge();
            vmsg(alert_msg);
            sleep(2);
            vkey_purge();
            return 1;
        }
    } else {
        ext->lasttime = now;
        ext->flood = 0;
    }
    return 0;
}
#endif

static int
chatroom_peek_cmd(CHAT_UI_CTX *ctx, const char *buf, int is_local GCC_UNUSED)
{
    chatroom_check_newmail(ctx);
#ifdef EXP_ANTIFLOOD
    if (chatroom_anti_flood(ctx))
        return 1;
#endif

    if (buf[0] != '/')
        return 0;
    buf++;
    /* xchatd's nextword() skips blanks after the '/'. */
    buf += strspn(buf, str_space);

    if (chat_partial_match(buf, "help")) {
        static const char * const hlp_op[] = {
            "[/f]lag [+-][ls]", "設定鎖定、秘密狀態",
            "[/i]nvite <id>", "邀請 <id> 加入" CHAT_CAP_CHATROOM,
            "[/o]perator <id>", "提昇或解除 <id> 的管理員(op)權限",
            "[/t]opic <text>", "換個話題",
            " /kick <id>", "將 <id> 踢出" CHAT_CAP_CHATROOM,
            " /wall", "廣播 (站長專用)",
            " /ban <userid>", "拒絕 <userid> 再次進入此" CHAT_CAP_CHATROOM " (加入黑名單)",
            " /unban <userid>", "把 <userid> 移出黑名單",
            NULL,
        }, * const hlp[] = {
            " /help op", CHAT_CAP_CHAT "管理員專用指令",
            "[//]help", "MUD-like 社交動詞",
            "[/a]ct <msg>", "做一個動作",
            "[/b]ye [msg]", "道別",
            "[/c]lear", "清除畫面",
            " Ctrl-S", "把上次存後的對話寄回信箱",
            "[/j]oin <room>", "建立或加入" CHAT_CAP_CHATROOM,
            "[/l]ist [room]", "列出" CHAT_CAP_CHATROOM "使用者",
            "[/m]sg <id> <msg>", "跟 <id> 說悄悄話",
            "[/n]ick <id>", "將暱稱換成 <id>",
            "[/p]ager", "切換呼叫器",
            "[/q]uery <id>", "查詢使用者 <id>",
            "[/r]oom ", "列出一般" CHAT_CAP_CHATROOM,
            "[/w]ho", "列出本" CHAT_CAP_CHATROOM "使用者",
            " /whoin <room>", "列出" CHAT_CAP_CHAT " <room> 的使用者",
            " /ignore <userid>", "忽略指定使用者的訊息",
            " /unignore <userid>", "停止忽略指定使用者的訊息",
            NULL,
        };

        const char * const *p = hlp;
        char msg[STRLEN];

        if (strcasestr(buf, " op")) {
            p = hlp_op;
            chat_ui_print_sysmsg(ctx, CHAT_CAP_CHAT "管理員專用指令", false);
        }
        while (*p) {
            SNPRINTF(msg, "  %-20s- %s", p[0], p[1]);
            chat_ui_print_sysmsg(ctx, msg, false);
            p += 2;
        }
        return 1;
    }
    if (chat_partial_match(buf, "clear") ||
        chat_partial_match(buf, "cls")) {
        ctx->view_floor = chat_store_count(ctx->store_key);
        ctx->scroll_offset = 0;
        ctx->reset_scr = 1;
        return 1;
    }
    if (chat_partial_match(buf, "date")) {
        char genbuf[STRLEN];
        syncnow();
        SNPRINTF(genbuf, "◆ " BBSNAME "標準時間: %s", Cdate4(&now));
        chat_ui_print_sysmsg(ctx, genbuf, true);
        return 1;
    }
    if (chat_partial_match(buf, "pager")) {
        char genbuf[STRLEN];
        currutmp->chatmsg = CHATMSG_NEXT(currutmp->chatmsg);
        SNPRINTF(genbuf, "◆ 您的呼叫器已設為: [%s]",
                 str_pager_modes[currutmp->chatmsg]);
        chat_ui_print_sysmsg(ctx, genbuf, true);
        return 1;
    }
    if (chat_partial_match(buf, "bye")) {
        ctx->abort = 1;
        return 1;
    }
    return 0;
}

static void
chatroom_on_input(CHAT_UI_CTX *ctx, const char *buf)
{
    ctx->abort = (chatroom_send_raw(ctx, buf) <= 0);
}

static int
chatroom_peek_key(CHAT_UI_CTX *ctx, int key)
{
    switch (key) {
    case I_OTHERDATA:
        if (chatroom_recv(ctx) == -1) {
            ctx->abort = YEA;
            return 1;
        }
        chatroom_check_newmail(ctx);
        return 1;

    case Ctrl('Z'):
        {
            VREFCUR cur = vcur_save();
            vkey_detach();
            int za = ZA_Select();
            chat_ui_footer(ctx);
            vkey_attach(ctx->fd);
            vcur_restore(cur);
            if (za)
                ctx->abort_vget = 1;
        }
        return 1;
    }
    return 0;
}

int
chat_ui_chatroom(int fd)
{
    char chatid[CHAT_ID_LEN + 1]   = "myid",
         roomid[CHAT_ROOM_LEN + 1] = "room";
    chatroom_ext_t ext = {
        .old_rows = t_lines,
        .old_cols = t_columns,
    };
    CHAT_UI_CTX ctx = {
        .type           = CHATROOM_MSG,
        .selected_idx   = -1,
        .fd             = fd,
        .local_echo     = NA,
        .MAX_INPUT_LEN  = STRLEN - CHAT_ID_LEN - 3,
        .vget_flags     = VGET_TRANSPARENT,
        .exit_on_empty  = false,
        .confirm_ctrl_c = true,
        .remote_id      = roomid,
        .local_id       = chatid,
        .arg            = &ext,
        .sep_msg        = " " ANSI_COLOR(1;33) "/h" ANSI_RESET
                          " 查詢指令 " ANSI_COLOR(1;33) "/b"
                          ANSI_RESET " 離開 ",
        .sep_msg_width  = 21,

        .header         = chatroom_header,
        .footer         = chatroom_footer,
        .prompt         = chatroom_prompt,
        .render_rec     = chatroom_render_rec,
        .peek_key       = chatroom_peek_key,
        .peek_cmd       = chatroom_peek_cmd,
        .on_input       = chatroom_on_input,
        .end_session    = chatroom_end_session,
    };

    while (1) {
        const char *err = "無法使用此代號";
        char cmd[200];

        getdata(b_lines - 1, 0, "請輸入想在" CHAT_CAP_CHAT
                "使用的暱稱 (輸入 /b 可離開): ",
                chatid, sizeof(chatid), DOECHO);

        if (strcmp(chatid, "*") == 0 || strcasecmp(chatid, "/b") == 0) {
            close(fd);
            return 0;
        }

        if (!chatid[0])
            STRLCPY(chatid, cuser.userid);
        mbs_safe_trim(chatid);

        // xchatd reads the account of the person ID (see login_user()).
        SNPRINTF(cmd, "/! %s %s %d", cuser.userid, chatid, usernum);
        chatroom_send_raw(&ctx, cmd);
        if (recv(ctx.fd, cmd, 3, 0) != 3) {
            close(ctx.fd);
            vmsg("系統錯誤。");
            return 0;
        }

        if (strcmp(cmd, CHAT_LOGIN_OK) == 0)
            break;
        else if (!strcmp(cmd, CHAT_LOGIN_EXISTS))
            err = "這個代號已經有人用了";
        else if (!strcmp(cmd, CHAT_LOGIN_INVALID))
            err = "這個代號是錯誤的";
        else if (!strcmp(cmd, CHAT_LOGIN_BOGUS))
            err = "請勿派遣分身進入!!";

        move(b_lines - 2, 0);
        outs(err);
        clrtoeol();
        bell();
    }

    setutmpmode(CHATING);
    STRLCPY(currutmp->chatid, chatid);

    STRLCPY(ctx.store_key, CHAT_KEY_ROOM);
    chat_store_clear(ctx.store_key);

    char banner[128];
    syncnow();
    snprintf(banner, sizeof(banner), "[%s] 進入" CHAT_CAP_CHAT ":",
             Cdatelite4(&now));

    vkey_attach(fd);
    chat_ui_run(&ctx);

    vkey_detach();
    close(fd);
    currutmp->chatid[0] = 0;

    chat_log_close_prompt(ctx.store_key, banner, "會議記錄", false, true);
    return 0;
}

// vim:sw=4:ts=8:et
