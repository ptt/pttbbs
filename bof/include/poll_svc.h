/*
 * poll_svc.h - the client of poll.svc (bof/service/poll), which keeps the board
 * polls. See bof/service/poll/daemon/server.go for the protocol.
 *
 * Strings are in the encoding of mbbsd (titles, options, IPs) or of the
 * files (bodies, comments: they may carry ANSI); the client converts them
 * from and to the UTF-8 of the service. Persons are person IDs (0:
 * nobody).
 *
 * Calls return 0 (or a count) on success and -1 on failure;
 * pollsvc_last_error() is then the error of poll.svc ("already_voted", ...)
 * or of the connection ("bbs_poll_unavailable").
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#ifndef INCLUDE_POLLSVC_H
#define INCLUDE_POLLSVC_H

#include <stddef.h>
#include <stdint.h>

#include "bof.h"

#define POLLSVC_ERR_NOT_FOUND     "couldnt_find_poll"
#define POLLSVC_ERR_CLOSED        "poll_closed"
#define POLLSVC_ERR_ALREADY_VOTED "already_voted"
#define POLLSVC_ERR_BAD_CHOICE    "bbs_poll_bad_choice"
#define POLLSVC_ERR_UNAVAILABLE   "bbs_poll_unavailable"

#define POLLSVC_TITLE_SIZE  (128)
#define POLLSVC_IP_SIZE     (64)

/* A poll as listed; voted and skipped are those of the person asked. */
typedef struct pollsvc_brief_t {
    int64_t id;
    int64_t close_at;
    int     max_choices;
    int32_t post_id;
    uint8_t voted, skipped, is_private;
    char    title[POLLSVC_TITLE_SIZE];
} pollsvc_brief_t;

typedef struct pollsvc_option_t {
    int64_t id;
    int     votes;          /* pollsvc_results() only */
    char    text[POLLSVC_TITLE_SIZE];
} pollsvc_option_t;

/* A ballot as the poll logs it: what it does not log is 0 or empty. */
typedef struct pollsvc_voter_t {
    uint64_t person;
    int64_t  time;
    char     ip[POLLSVC_IP_SIZE];
    int      nchoices;
    int64_t *choices;       /* option IDs */
} pollsvc_voter_t;

typedef struct pollsvc_comment_t {
    uint64_t person;
    char    *text;
} pollsvc_comment_t;

typedef struct pollsvc_poll_t {
    pollsvc_brief_t b;
    int32_t  community_id;
    char     board[BOF_COMMUNITY_NAME_MAX];   /* its name when opened */
    uint64_t creator;
    uint8_t  closed_status;     /* 0 open, 1 closed */
    uint8_t  removed;
    int64_t  published, closed;
    int64_t  registered_before;
    int      min_login_days;
    int      max_badpost;       /* -1: unlimited */
    char     kind[16];          /* "" / "poll" or "petition" */
    char     petition_type[32];
    uint8_t  log_voter, log_ip, log_time, log_choice;
    int      noptions;
    pollsvc_option_t *options;
    int      voters;            /* pollsvc_results(): how many voted */
    int      nlogged;
    pollsvc_voter_t *logged;    /* pollsvc_results(): if the poll logs */
    int      ncomments;
    pollsvc_comment_t *comments;
    char    *body;              /* NUL terminated */
} pollsvc_poll_t;

/* What pollsvc_create() takes. */
typedef struct pollsvc_new_t {
    const char  *board;         /* the name of the board */
    const char  *title;
    const char  *body;
    size_t       body_len;
    int64_t      close_at;
    int          max_choices;
    int          is_private;
    int64_t      registered_before;
    int          min_login_days;
    int          has_max_badpost, max_badpost;
    int32_t      post_id;
    const char  *kind;          /* NULL / "poll" or "petition" */
    const char  *petition_type;
    int          log_voter, log_ip, log_time, log_choice;
    int          noptions;
    const char *const *options;
} pollsvc_new_t;

/* Talks to poll.svc at path (NULL: $BBSHOME/run/poll.svc.sock), e.g. tests. */
void pollsvc_set_socket(const char *path);

/* The last error ("" if none), and whether it has the code. */
const char *pollsvc_last_error(void);
int pollsvc_last_error_is(const char *code);

/* Opens a poll on the board community (its bid); its ID in *id. */
int pollsvc_create(int32_t community, uint64_t creator, const pollsvc_new_t *p,
                   int64_t *id);

/* Cancels the open polls of community (its board deleted); how many. */
int pollsvc_remove_community(int32_t community);

/* Records the post announcing the poll. */
int pollsvc_set_post(int64_t id, int32_t post_id);

/* Up to max open polls of community, oldest first; returns how many. */
int pollsvc_list(int32_t community, uint64_t person, pollsvc_brief_t *out,
                 int max);

/* 1 if person has neither voted in nor skipped some open poll of community,
 * 0 if not, -1 on failure. */
int pollsvc_has_unvoted(int32_t community, uint64_t person);

/* A poll with its options and body (without counts); free with
 * pollsvc_poll_free(). */
int pollsvc_get(int64_t id, uint64_t person, pollsvc_poll_t *out);

/* The newest poll or petition attached to post_id, with option counts. */
int pollsvc_get_by_post(int32_t post_id, uint64_t person, pollsvc_poll_t *out);

/* A poll with its counts, what it logs of the ballots, and the comments. */
int pollsvc_results(int64_t id, pollsvc_poll_t *out);

void pollsvc_poll_free(pollsvc_poll_t *p);

/* Casts the ballot of person: n option IDs, once. ip and comment may be
 * NULL. */
int pollsvc_vote(int64_t id, uint64_t person, const int64_t *choices, int n,
                 const char *ip, const char *comment);

/* Not to ask person about the poll again. */
int pollsvc_skip(int64_t id, uint64_t person);

/* Closes a poll early (its report is then due), or removes (cancels) it. */
int pollsvc_close(int64_t id);
int pollsvc_remove(int64_t id);

/* Up to max closed polls whose report is not posted; returns how many. */
int pollsvc_due_reports(int64_t *ids, int max);

/* Records that the report of a poll was posted. */
int pollsvc_ack_report(int64_t id, int32_t post_id);

#endif
