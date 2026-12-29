/*
 * records.h - the records in the files of tests as posts of bof.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#ifndef BOF_TESTS_RECORDS_H
#define BOF_TESTS_RECORDS_H

#include "site_convert.h"
#include "files.h"
#include "fs.h"

static inline fileheader_t
stored_record(const bof_post_t *post)
{
    fileheader_t fh = { {0} };

    bof_post_export_stored(&fh, post);
    return fh;
}

static inline void
write_records(FILE *fp, const bof_post_t *posts, int n)
{
    for (int i = 0; i < n; i++) {
        fileheader_t fh = stored_record(&posts[i]);
        fwrite(&fh, sizeof(fh), 1, fp);
    }
}

static inline int
read_records(FILE *fp, bof_post_t *posts, int max)
{
    fileheader_t fh;
    int n = 0;

    while (n < max && fread(&fh, sizeof(fh), 1, fp) == 1)
        bof_post_import_stored(&posts[n++], &fh);
    return n;
}

#endif
