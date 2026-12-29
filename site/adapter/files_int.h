/*
 * files_int.h - what the files backend of bof includes.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 * It is a part of the BBS, not of bof: it uses the common libraries and the
 * API of bof, and registers itself as bof_site (fs/backend.c). Like bof, it
 * is below the user interface: no headers of mbbsd.
 */

#ifndef COMMON_BOF_FILES_INT_H
#define COMMON_BOF_FILES_INT_H

#include "bof_config.h"
#include "osdep.h"

#include <assert.h>
#include <ctype.h>
#include <errno.h>
#include <fcntl.h>
#include <stdarg.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <unistd.h>
#include <sys/file.h>
#include <sys/stat.h>
#include <sys/types.h>

#include "cmsys.h"
#include "cmbbs.h"
#include "ansi.h"
#include "struct.h"
#include "site_perm.h"
#include "site_common.h"
#include "bof.h"
#include "bof_strings.h"
#include "bof_storage.h"
#include "site_convert.h"
#include "files.h"
#include "fnv_hash.h"

/* The record of a post given by bof into fh; NULL if there is none, or if
 * its file name is not one a record can have. */
static inline const fileheader_t *
record_of(const bof_post_t *post, fileheader_t *fh)
{
    memset(fh, 0, sizeof(*fh));
    return post && !(bof_post_export(fh, post) & BOF_CUT_POST_FILE) ? fh : NULL;
}

#endif
