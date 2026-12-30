/*
 * client_int.h - what the C clients of the services (bof/service) include.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 * They are built into libcmbbs (common/bbs/Makefile), whose other parts use
 * them.
 */

#ifndef BOF_CLIENT_INT_H
#define BOF_CLIENT_INT_H

#include "bof_config.h"

#include <assert.h>
#include <ctype.h>
#include <errno.h>
#include <fcntl.h>
#include <limits.h>
#include <poll.h>
#include <signal.h>
#include <stdarg.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <strings.h>
#include <time.h>
#include <unistd.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/time.h>
#include <sys/types.h>

#include "bof_charset.h"
#include "bof_const.h"
#include "bof_site.h"
#include "bof_util.h"
#include "cleanup.h"
#include "friend_svc.h"
#include "person_shm.h"
#include "person_svc.h"
#include "register_svc.h"
#include "svc.h"

#endif
