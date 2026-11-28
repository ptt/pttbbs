/*
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only
 */

#include "cmbbs.h"

SHM_t *SHM = NULL;
boardheader_t *bcache = NULL;
time4_t now = 0;
time4_t login_start_time = 0;
char * const str_reply = "Re:";
char * const str_forward = "Fw:";
