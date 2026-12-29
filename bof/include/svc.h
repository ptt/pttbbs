/*
 * svc.h - connections to the services over UNIX domain sockets.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#ifndef INCLUDE_SVC_H
#define INCLUDE_SVC_H

#include <stddef.h>

#define SVC_CONNECT_TIMEOUT_US  10000  /* 10ms */
#define SVC_READ_TIMEOUT_MS     50     /* 50ms */

int svc_connect(const char *sock_path);
int svc_write(int fd, const void *buf, size_t len);
int svc_read(int fd, void *buf, size_t maxlen, int timeout_ms);
int svc_request(const char *sock_path, const char *req, char *resp, size_t resp_size);

#endif
