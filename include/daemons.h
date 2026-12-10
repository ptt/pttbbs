#ifndef BBS_DAEMONS_H
#define BBS_DAEMONS_H

#include <stddef.h>
#include "fnv_hash.h"
#include "pttstruct.h"

///////////////////////////////////////////////////////////////////////
// From Host Nick Daemon (fromd)

#ifndef FROMD_ADDR
#define FROMD_ADDR      ":5130"
#endif

///////////////////////////////////////////////////////////////////////
// Register E-Mail Database Daemon (regmaild)

#ifndef REGMAILD_ADDR
#define REGMAILD_ADDR   ":5131"
#endif

enum {
    REGMAILDB_REQ_COUNT = 1,
    REGMAILDB_REQ_SET,
    REGCHECK_REQ_AMBIGUOUS,
    VERIFYDB_MESSAGE,
};

typedef struct
{
    size_t cb;
    int  operation;
    char userid   [IDLEN+1];
    char email    [EMAILSZ];
}   regmaildb_req;

#define VERIFYDB_VKEY_SIZE (160)

// verifydb status codes.
#define VERIFYDB_OK (0)
#define VERIFYDB_ERROR (-1)

// verifydb vmethod keys. Data persisted to database. Do not change value.
typedef enum {
    VMETHOD_UNSET = 0,
    VMETHOD_EMAIL = 1,
    VMETHOD_SMS = 2
} verifydb_vmethod_t;

// Request header just to calculate offsets.
typedef struct {
    size_t cb;
    int operation;
} regmaildb_req_header;

typedef struct {
    regmaildb_req_header header;
    char message[0];
} verifydb_message_t;

///////////////////////////////////////////////////////////////////////
// Login Daemon (logind)

// Program name of the client (User-Agent or SSH identification string), at
// most LOGIN_UA_NAME_LEN - 1 bytes and a NUL.
#define LOGIN_UA_NAME_LEN (16)

typedef struct login_data
{
    // size of current structure
    size_t cb;
    void   *ack;

    // terminal information
    int  t_lines, t_cols;
    int  encoding;
    Fnv32_t client_code;

    // user authentication
    char userid[IDLEN+1];
    char hostip[IPV4LEN+1];
    char port  [IDLEN+1];

    // connection information
    uint32_t flags;

    char ua_name[LOGIN_UA_NAME_LEN]; // conn_data.ua_name, sanitized; "": none

}   login_data;

typedef struct conn_data
{
    // size of current structure
    uint32_t cb;
    uint32_t encoding;
    uint32_t raddr_len;
    uint8_t  raddr[16];
    uint16_t rport;
    uint16_t lport;
    uint32_t flags;
    // Added later: senders that predate it (bbs-sshd, older wsproxy) send
    // only the fields above, with cb = CONN_DATA_V1_SIZE.
    uint32_t client_code;   // Client known to the sender: wsproxy from the
                            // User-Agent (taken when the client sends no
                            // telnet negotiation), bbs-sshd from the SSH
                            // identification string (always taken); 0: none
    // Added later (cb = CONN_DATA_V2_SIZE without it): the program name the
    // client_code is the CRC-32 of, NUL padded; kept when telnet negotiation
    // replaces client_code.
    char     ua_name[LOGIN_UA_NAME_LEN];
} PACKSTRUCT conn_data;

#define CONN_DATA_V1_SIZE offsetof(conn_data, client_code)
#define CONN_DATA_V2_SIZE offsetof(conn_data, ua_name)

#define CONN_FLAG_SECURE    (1 << 0)
#define CONN_FLAG_WEBSOCKET (1 << 1)  // From wsproxy
#define CONN_FLAG_SSH       (1 << 2)  // From bbs-sshd

// logind continues the client code of an SSH connection without a
// client_code with this byte: the telnet negotiation is bbs-sshd's own (the
// window size), so the code tells SSH apart from a client sending the same
// bytes over WebSocket.
#define CLIENT_CODE_SSH_MARK 'S'

#ifndef GET_SVC_SOCKET
#define GET_SVC_SOCKET(name) (BBSHOME "/run/" #name ".svc.sock")
#endif

///////////////////////////////////////////////////////////////////////
// Angel Beats! Daemon

#ifndef ANGELBEATS_ADDR
#define ANGELBEATS_ADDR   ":5132"
#endif

// Merge perf in every X seconds.
#ifndef ANGELBEATS_PERF_MIN_PERIOD
#define ANGELBEATS_PERF_MIN_PERIOD  (600)
#endif

enum ANGELBEATS_OPERATIONS {
    ANGELBEATS_REQ_INVALID = 0,
    ANGELBEATS_REQ_REPORT,
    ANGELBEATS_REQ_RELOAD,
    ANGELBEATS_REQ_SUGGEST,
    ANGELBEATS_REQ_SUGGEST_AND_LINK,
    ANGELBEATS_REQ_REMOVE_LINK,
    ANGELBEATS_REQ_HEARTBEAT,
    ANGELBEATS_REQ_GET_ONLINE_LIST,
    ANGELBEATS_REQ_EXPORT_PERF,
    ANGELBEATS_REQ_REG_NEW,
    ANGELBEATS_REQ_BLAME,
    ANGELBEATS_REQ_SAVE_STATE,
    ANGELBEATS_REQ_MAX,
};

// Accounts are person IDs (userec_t.person_id) here.
typedef struct {
    short cb;           // size of current structure
    short operation;

    int angel_uid;
    int master_uid;
}   angel_beats_data;

typedef struct {
    short cb;
    short total_angels;
    short total_online_angels;
    short total_active_angels;

    short min_masters_of_online_angels;
    short max_masters_of_online_angels;
    short min_masters_of_active_angels;
    short max_masters_of_active_angels;

    short my_index;
    short my_active_index;
    short my_active_masters;
    short inactive_days;

    time4_t last_assigned;
    int     missed_assign;
    int     last_assigned_master;

}   angel_beats_report ;

#define ANGELBEATS_UID_LIST_SIZE    (20)

typedef struct {
    short cb;
    short angels;
    int uids[ANGELBEATS_UID_LIST_SIZE];
}   angel_beats_uid_list;

///////////////////////////////////////////////////////////////////////
// Comments Daemon

#ifndef COMMENTD_ADDR
#define COMMENTD_ADDR   ":5134"
#endif

#ifndef COMMENTLEN
#define COMMENTLEN (80)
#endif

enum {
    COMMENTD_REQ_ADD = 1,
    COMMENTD_REQ_QUERY_COUNT,
    COMMENTD_REQ_QUERY_BODY,
    COMMENTD_REQ_MARK_DELETED,
};

typedef struct CommentBodyReq {
    time4_t time;
    time4_t ipv4;
    uint32_t userref; /* user.ctime */
    int32_t type;
    char userid[IDLEN + 1];
    char msg[COMMENTLEN + 1];
} PACKSTRUCT CommentBodyReq;

typedef struct CommentKeyReq {
    char board[BRDNAME_SIZE];
    char file[LEGACY_FNSIZE + 1];  /* as older binaries send it */
} PACKSTRUCT CommentKeyReq;

typedef struct {
    short cb;
    short operation;
    CommentBodyReq comment;
    CommentKeyReq key;
} PACKSTRUCT CommentAddRequest;

typedef struct {
    short cb;
    short operation;
    uint32_t start;
    CommentKeyReq key;
} PACKSTRUCT CommentQueryRequest;


#endif // BBS_DAEMONS_H

// vim:et
