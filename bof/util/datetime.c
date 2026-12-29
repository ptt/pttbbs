/*
 * datetime.c - times as text, and time4_t.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include <stdio.h>
#include <time.h>

#include "bof_util.h"

static char cdate_buffer[32];

time4_t
time4(time4_t *out)
{
    time4_t now = time_to_time4(time(NULL));

    if (out)
        *out = now;
    return now;
}

struct tm*
localtime4_r(const time4_t *t, struct tm *pt)
{
    if (t)
    {
	time_t temp  = time4_to_time(*t);
	localtime_r(&temp, pt);
    }
    else
	localtime_r(NULL, pt);
    return pt;
}

const char*
Cdate(time_t clock)
{
    struct tm       mytm;

    localtime_r(&clock, &mytm);
    strftime(cdate_buffer, sizeof(cdate_buffer), "%m/%d/%Y %T %a", &mytm);
    return cdate_buffer;
}

/**
 * 19+1 bytes, "12/31/2007 00:00:00\0"
 */
const char*
Cdatelite(time_t clock)
{
    struct tm       mytm;

    localtime_r(&clock, &mytm);
    strftime(cdate_buffer, sizeof(cdate_buffer), "%m/%d/%Y %T", &mytm);
    return cdate_buffer;
}

const char*
Cdatelite4(const time4_t *clock)
{
    return Cdatelite(time4_to_time(*clock));
}

/**
 * 16+1 bytes, "12/31/2007 00:00\0"
 */
const char*
CdateHM(time_t clock)
{
    struct tm       mytm;

    localtime_r(&clock, &mytm);
    strftime(cdate_buffer, sizeof(cdate_buffer), "%m/%d/%Y %H:%M", &mytm);
    return cdate_buffer;
}

/**
 * 11+1 bytes, "12/31 10:01\0"
 */
const char*
Cdate_mdHM(time_t clock)
{
    struct tm       mytm;

    localtime_r(&clock, &mytm);
    strftime(cdate_buffer, sizeof(cdate_buffer), "%m/%d %H:%M", &mytm);
    return cdate_buffer;
}

void
bof_format_post_date(char *buf, size_t sz, int64_t t)
{
    time_t when = (time_t)t;
    struct tm tm;

    if (when > 740000000 && localtime_r(&when, &tm))
        snprintf(buf, sz, "%2d/%02d", (tm.tm_mon + 1) % 100, tm.tm_mday % 100);
    else
        snprintf(buf, sz, "%5s", "");
}
