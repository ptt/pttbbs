/*
 * ipc.h - the protocol of ipc.svc (site/service/ipc).
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#ifndef _IPC_H_
#define _IPC_H_

#include <stdint.h>
#include <sys/types.h>
#include "bof_const.h"

#define IPC_MAGIC           0x49504356  /* 'IPCV' */
#define IPC_VERSION         1

#define IPC_USERID_SIZE      16
#define IPC_TOPIC_LEN       64
#define IPC_TEXT_SIZE        128

#ifndef IPC_XCHAT_SOCK_PATH
#define IPC_XCHAT_SOCK_PATH (BBSHOME "/run/xchat.ipc.sock")
#endif

#ifndef IPC_CHESS_SOCK_PATH
#define IPC_CHESS_SOCK_PATH (BBSHOME "/run/chess.ipc.sock")
#endif

enum {
    /* 0x0001 - 0x000F: Lifecycle & Control */
    IPC_TYPE_REGISTER       = 0x0001,   /* Client -> Service (Register session) */
    IPC_TYPE_UNREGISTER     = 0x0002,   /* Client -> Service (Clean disconnect) */
    IPC_TYPE_ACK            = 0x0003,   /* Service -> Client (Command Ack/Nack) */
    IPC_TYPE_PING           = 0x0004,   /* Heartbeat ping */
    IPC_TYPE_PONG           = 0x0005,   /* Heartbeat pong */
    IPC_TYPE_STATS_REQ      = 0x0006,   /* Query service stats */
    IPC_TYPE_STATS_RESP     = 0x0007,   /* Service stats response */

    /* 0x0010 - 0x001F: chatmsg */
    IPC_TYPE_CHATMSG_SEND   = 0x0010,   /* Client -> Service (Send chatmsg) */
    IPC_TYPE_CHATMSG_DELIVER = 0x0011,  /* Service -> Target Client (Deliver chatmsg) */

    /* 0x0020 - 0x002F: PubSub (Live Post & Channels) */
    IPC_TYPE_SUB            = 0x0020,   /* Client -> Service (Subscribe to topic) */
    IPC_TYPE_UNSUB          = 0x0021,   /* Client -> Service (Unsubscribe from topic) */
    IPC_TYPE_PUB            = 0x0022,   /* Client -> Service (Publish to topic) */
    IPC_TYPE_LIVE_COMMENT   = 0x0023,   /* Service -> Subscribers (Deliver live comment) */

    /* 0x0030 - 0x003F: Two-Way Sessions, Talk & Chess */
    IPC_TYPE_TALK_REQ       = 0x0030,   /* Talk / Page request */
    IPC_TYPE_TALK_CANCEL    = 0x0031,   /* Talk request cancel */
    IPC_TYPE_SESSION_REQ    = 0x0030,   /* Request session (alias) */
    IPC_TYPE_SESSION_RESP   = 0x0031,   /* Accept/Reject session (alias) */
    IPC_TYPE_SESSION_DATA   = 0x0032,   /* Streaming session data */
    IPC_TYPE_SESSION_CLOSE  = 0x0033,   /* Terminate session */
    IPC_TYPE_CHESS_REQ      = 0x0034,   /* Chess invite request */
    IPC_TYPE_CHESS_RESP     = 0x0035,   /* Chess invite response */
    IPC_TYPE_CHESS_MOVE     = 0x0036,   /* Chess move */

    /* 0x0040 - 0x004F: XChat / Chat Room */
    IPC_TYPE_CHAT_MSG       = 0x0040,   /* Chat message */
    IPC_TYPE_CHAT_ROOM      = 0x0041,   /* Room join/switch/query */
    IPC_TYPE_CHAT_SYS       = 0x0042,   /* Chat system notification */

    /* 0x0050 - 0x005F: Broadcast */
    IPC_TYPE_SYS_BROADCAST  = 0x0050,   /* System-wide announcement */
};

/* Common header for all IPC messages (16 bytes) */
typedef struct {
    uint32_t magic;         /* IPC_MAGIC */
    uint16_t version;       /* IPC_VERSION */
    uint16_t type;          /* IPC_TYPE_* */
    uint32_t seq;           /* Sequence number */
    uint32_t len;           /* Payload length in bytes */
} __attribute__((packed)) ipc_hdr_t;

/* Register payload (IPC_TYPE_REGISTER) */
typedef struct {
    char     userid[IPC_USERID_SIZE];
    uint32_t pid;
    int32_t  uslot;
} __attribute__((packed)) ipc_register_t;

/* ACK payload (IPC_TYPE_ACK) */
typedef struct {
    int32_t  code;          /* 0 = success, <0 = error */
    char     message[64];
} __attribute__((packed)) ipc_ack_t;

/* chatmsg payload (IPC_TYPE_CHATMSG_SEND, IPC_TYPE_CHATMSG_DELIVER): the whole
 * message, routed to the session of to_pid (or all sessions of to_userid
 * if to_pid == 0). ipc.svc ACKs immediately once enqueued to the target
 * session (0), or returns IPC_CHATMSG_OFFLINE / IPC_CHATMSG_FAILED. */
typedef struct {
    char     from_userid[IPC_USERID_SIZE];
    char     to_userid[IPC_USERID_SIZE];
    uint32_t from_pid;
    int32_t  from_uslot;
    int32_t  msgmode;
    uint32_t timestamp;
    char     text[IPC_TEXT_SIZE];
    uint32_t to_pid;
    uint32_t to_person;
    uint32_t flags;         /* IPC_CHATMSG_ALERT */
} __attribute__((packed)) ipc_chatmsg_t;

#define IPC_CHATMSG_OFFLINE (-2)    /* no such session registered */
#define IPC_CHATMSG_FULL    (-3)    /* target queue is full */
#define IPC_CHATMSG_FAILED  (-5)    /* not delivered */

/* ipc_chatmsg_t.flags: not a chat message but alerts (ALERT_* in msgmode, no
 * text) for every session of to_userid but from_pid's. */
#define IPC_CHATMSG_ALERT      (0x01)

#define ALERT_NEW_MAIL         0x01
#define ALERT_PWD_PERM         0x02

/* PubSub payload (IPC_TYPE_SUB, IPC_TYPE_UNSUB, IPC_TYPE_PUB, IPC_TYPE_LIVE_COMMENT) */
typedef struct {
    uint32_t bid;
    uint32_t timestamp;
    uint64_t aid;
    char     text[IPC_TEXT_SIZE];
    uint64_t fsize;         /* PUB/LIVE_COMMENT: article size right after this
                             * comment was appended (0: unknown). Lets live
                             * readers skip comments they already read from
                             * the file. */
} __attribute__((packed)) ipc_pubsub_t;

/* Talk payload (IPC_TYPE_TALK_REQ) */
typedef struct {
    char     to_userid[IPC_USERID_SIZE];
    char     from_userid[IPC_USERID_SIZE];
    uint32_t from_pid;
    int32_t  from_uslot;
    int32_t  sig;
    int32_t  is_urgent;
    char     pad[24];
} __attribute__((packed)) ipc_talk_t;

/* Chat payload (IPC_TYPE_CHAT_MSG) */
typedef struct {
    char     room[32];
    char     userid[IPC_USERID_SIZE];
    char     chatid[IPC_USERID_SIZE];
    uint32_t timestamp;
    char     text[IPC_TEXT_SIZE];
} __attribute__((packed)) ipc_chat_t;

/* Session payload (IPC_TYPE_SESSION_*) */
typedef struct {
    uint32_t session_id;
    char     from_userid[IPC_USERID_SIZE];
    char     to_userid[IPC_USERID_SIZE];
    uint16_t session_type;          /* e.g. 1=TALK, 2=CHC, 3=GOMO */
    uint16_t data_len;
    char     data[256];
} __attribute__((packed)) ipc_session_t;

/* Broadcast payload (IPC_TYPE_SYS_BROADCAST) */
typedef struct {
    char     from_userid[IPC_USERID_SIZE];
    uint32_t timestamp;
    char     text[IPC_TEXT_SIZE];
} __attribute__((packed)) ipc_broadcast_t;

/* Service stats payload (IPC_TYPE_STATS_RESP) */
typedef struct {
    uint32_t active_clients;    /* Current active connected clients (sockets) */
    uint32_t registered_users;  /* Unique registered userids */
    uint32_t active_sessions;   /* Registered user sessions (by pid) */
    uint32_t active_topics;     /* Active pubsub topics */
    uint32_t active_chess;      /* Active chess games */
    uint32_t active_xchat;      /* Active xchat bridge connections */
    uint64_t total_chatmsg;     /* Total chatmsgs routed */
    uint64_t total_talk;        /* Total talk requests routed */
    uint64_t total_live;        /* Total live comments delivered */
    uint32_t uptime_sec;        /* Service uptime in seconds */
    char     pad[24];
} __attribute__((packed)) ipc_stats_t;

#ifdef __cplusplus
extern "C" {
#endif

typedef void (*ipc_reconnect_cb_t)(int new_fd);

/* The directory of the sockets of ipc.svc, for tests. */
void ipc_set_socket_dir(const char *dir);
int  ipc_connect(void);
void ipc_disconnect(void);
int  ipc_is_connected(void);
int  ipc_get_fd(void);
void ipc_set_reconnect_callback(ipc_reconnect_cb_t cb);
int  ipc_reconnect_enabled(void);
int  ipc_try_reconnect(void);
int  ipc_check_reconnect(void);
int  ipc_register(const char *userid, pid_t pid, int uslot);
int  ipc_has_pending(void);
int  ipc_chatmsg_send(const char *to_userid, pid_t to_pid, uint32_t to_person,
                      uint32_t flags, const char *from_userid, pid_t from_pid, int from_uslot,
                      int msgmode, const char *text);
int  ipc_alert_send(const char *to_userid, int alert, pid_t from_pid);
int  ipc_talk_send(const char *to_userid, const char *from_userid,
                   pid_t from_pid, int from_uslot, int sig, int is_urgent);
int  ipc_sub(uint32_t bid, uint64_t aid);
int  ipc_unsub(uint32_t bid, uint64_t aid);
int  ipc_pub(uint32_t bid, uint64_t aid, const char *text, uint64_t fsize);
int  ipc_broadcast(const char *from_userid, const char *text);
int  ipc_read_packet(int fd, ipc_hdr_t *hdr, void *payload_buf, size_t bufsz);
int  ipc_read_ack(int fd, uint32_t expected_seq, int timeout_ms);
int  ipc_query_stats(ipc_stats_t *stats);

int  ipc_chess_create_session(const char *caller, const char *callee, int sig);
int  ipc_chess_join_session(const char *callee, const char *caller);

#ifdef __cplusplus
}
#endif

/* The client (common/bbs/ipc.c). */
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
int  ipc_sub(uint32_t bid, uint64_t aid);
int  ipc_unsub(uint32_t bid, uint64_t aid);
int  ipc_pub(uint32_t bid, uint64_t aid, const char *text, uint64_t fsize);
int  ipc_chess_create_session(const char *caller, const char *callee, int sig);
int  ipc_chess_join_session(const char *callee, const char *caller);
int  ipc_read_packet(int fd, ipc_hdr_t *hdr, void *payload_buf, size_t bufsz);
int  ipc_has_pending(void);

#endif /* _IPC_H_ */
