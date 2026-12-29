/*
 * bof_record.h - fields of fileheader_t.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#ifndef INCLUDE_BOF_RECORD_H
#define INCLUDE_BOF_RECORD_H

#include <stdio.h>
#include <time.h>

#include "struct.h"
#include "bof_util.h"

static inline void fhdr_set_date_tm(fileheader_t *fh, const struct tm *tm) {
    if (tm) {
        int m = (tm->tm_mon + 1) % 100;
        int d = tm->tm_mday % 100;
        snprintf(fh->date, sizeof(fh->date), "%2d/%02d",
                 m < 0 ? 0 : m, d < 0 ? 0 : d);
    } else {
        snprintf(fh->date, sizeof(fh->date), "%*s", (int)sizeof(fh->date) - 1, "");
    }
}

static inline void fhdr_set_date(fileheader_t *fh, time4_t ts) {
    if (time4_gt(ts, 740000000)) {
        struct tm ptime;
        localtime4_r(&ts, &ptime);
        fhdr_set_date_tm(fh, &ptime);
    } else {
        fhdr_set_date_tm(fh, NULL);
    }
}

#endif
