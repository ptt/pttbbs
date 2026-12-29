/*
 * svcmsg.h - the messages of services over their UNIX domain sockets, for
 * requests and replies alike (bof/lib/svcmsg is the same in Go):
 *
 *	<head> <size>\n
 *	<key> <length>\n<value>\n
 *	...
 *
 * The head is a command, or OK or ERR; size is that of all the fields.
 * Values are any bytes; a key may repeat, and unknown ones are passed over.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#ifndef _SVCMSG_H_
#define _SVCMSG_H_

#include <stddef.h>
#include <stdint.h>

/* The fields of a message; { 0 } is none. */
typedef struct svcmsg_t {
    char  *buf;
    size_t len, cap;
    int    failed;      /* out of memory: it will not be sent */
} svcmsg_t;

void svcmsg_add(svcmsg_t *m, const char *key, const void *value, size_t len);
void svcmsg_add_str(svcmsg_t *m, const char *key, const char *value);
void svcmsg_add_int(svcmsg_t *m, const char *key, int64_t value);
void svcmsg_free(svcmsg_t *m);

/* The field at *pos (from 0), and *pos moved past it: its value (with a NUL
 * after it) and, if not NULL, its key and length. NULL at the end. */
const char *svcmsg_next(const svcmsg_t *m, size_t *pos, const char **key,
                        size_t *len);
/* The (first) value of a key, or NULL. */
const char *svcmsg_get(const svcmsg_t *m, const char *key, size_t *len);
/* The same as a number; fallback if it is not there. */
int64_t svcmsg_get_int(const svcmsg_t *m, const char *key, int64_t fallback);

/* Sends a command with the fields of req (freed), and reads the reply into
 * reply (to free): its head goes to head. The reply must be there within
 * timeout_ms.
 * Returns 0, or -1 if there was no proper reply, when what was asked may have
 * been done all the same, or -2 if the service could not be reached. */
int svcmsg_call(const char *socket, const char *command, svcmsg_t *req,
                char *head, size_t head_sz, svcmsg_t *reply, int timeout_ms);

/* Keeps text, cut to fit, in *kept, which starts as svc_nothing. Its buffer is
 * only made when needed: mbbsd has many processes, most without any error. */
#define SVC_KEPT_SIZE 256
extern const char svc_nothing[];
void svc_keep(const char **kept, const char *text);

/* The same as svcmsg_call(), returning 0 only if the reply is OK. Else -1, nothing to free,
 * and the name of its error kept in *error ("" if there was no proper reply).
 * reply and error may be NULL. */
int svcmsg_ask(const char *socket, const char *command, svcmsg_t *req,
               svcmsg_t *reply, const char **error, int timeout_ms);

#endif
