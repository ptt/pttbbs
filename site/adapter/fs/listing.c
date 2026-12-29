/*
 * listing.c - bof (Birds Of Feather), the files backend: reading the
 * posts of a board.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 * The posts of a board are listed in .DIR, oldest first. Featured
 * (pinned) posts are listed again after them, as PTT shows them at the
 * bottom of the board; Lemmy lists its featured posts first.
 */

#include "../files_int.h"
#include "fs.h"

// Reads number records of dir from index into posts or headers (whichever
// is not NULL) from at.
static int
read_list(const char *dir, bof_post_t *posts, fileheader_t *headers, int at,
          int index, int number, int *fd)
{
    if (!headers)
        return bof_site_read_posts(dir, &posts[at], index, number, fd);
    return fd ? get_fileheaders_keep(dir, &headers[at], index, number, fd) :
                get_fileheaders(dir, &headers[at], index, number);
}

// The posts req asks for in dir, into posts or headers. Returns how many.
static int
list_posts(const char *dir, const bof_get_posts_t *req, int total,
           bof_post_t *posts, fileheader_t *headers)
{
    int n, rv = 0, fstart, avail;

    // The posts of the list from bbs_start, as many as fit (and not after
    // the last of the list).
    n = total - req->bbs_start + 1;
    if (n >= req->limit || req->bbs_nfeatured <= 0) {
        int want = n < req->limit ? n : req->limit;
        rv = want > 0 ?
            read_list(dir, posts, headers, 0, req->bbs_start, want, NULL) : 0;
        return rv < 0 ? 0 : rv;
    }
    if (n > 0) {
        rv = read_list(dir, posts, headers, 0, req->bbs_start, n, NULL);
        if (rv < 0)
            rv = 0;
        fstart = 1;
    } else {
        fstart = 1 - n;
    }

    // Then the featured ones, as many as fit after them.
    avail = req->bbs_nfeatured - (fstart - 1);
    if (rv + avail > req->limit)
        avail = req->limit - rv;
    if (avail > 0) {
        int fd = -1;
        for (int i = 0; i < avail; i++) {
            int idx = (fstart - 1) + i;
            if (idx < 0 || idx >= req->bbs_nfeatured)
                continue;
            if (read_list(dir, posts, headers, rv, req->bbs_featured[idx], 1,
                          &fd) > 0) {
                if (headers)
                    headers[rv].filemode |= FILE_BOTTOM;
                else
                    posts[rv].bbs_modes |= FILE_BOTTOM;
                rv++;
            }
        }
        if (fd != -1)
            close(fd);
    }
    return rv;
}

static int
good_request(const bof_get_posts_t *req)
{
    return req->limit > 0 && req->bbs_start > 0 &&
           (req->bbs_nfeatured <= 0 || req->bbs_featured);
}

bof_error_t
bof_fs_get_posts(void *ctx GCC_UNUSED, const bof_get_posts_t *req,
                 bof_get_posts_response_t *out)
{
    char bdir[PATHLEN];
    const char *dir = req->bbs_dir;

    // The list of the board itself, if not given (e.g. by a gateway).
    if (!dir && req->community && is_valid_existing_brdname(req->community)) {
        setbfile(bdir, req->community, FN_DIR);
        dir = bdir;
    }

    if (!out)
        return BOF_ERR_INVALID_BODY_FIELD;
    out->count = 0;
    out->bbs_total = 0;
    if (!dir || !out->posts || !good_request(req))
        return BOF_ERR_INVALID_BODY_FIELD;
    out->bbs_total = req->bbs_total > 0 ? req->bbs_total :
        bof_site_count_posts(dir);
    out->count = list_posts(dir, req, out->bbs_total, out->posts, NULL);
    return BOF_OK;
}

int
bof_files_get_posts(const bof_get_posts_t *req, fileheader_t *headers)
{
    if (!good_request(req))
        return 0;
    if (bof_bbs_lists_files(req->community, req->bbs_dir))
        return list_posts(req->bbs_dir, req, req->bbs_total > 0 ?
                          req->bbs_total : bof_site_count_posts(req->bbs_dir),
                          NULL, headers);

    bof_get_posts_response_t res = {
        .posts = calloc(req->limit, sizeof(*res.posts)),
    };
    if (!res.posts || bof_get_posts(req, &res) != BOF_OK)
        res.count = 0;
    for (int i = 0; i < res.count; i++) {
        memset(&headers[i], 0, sizeof(headers[i]));
        bof_post_export(&headers[i], &res.posts[i]);
    }
    free(res.posts);
    return res.count;
}

int
bof_files_get_post(const bof_get_post_t *req, fileheader_t *fh)
{
    if (req->bbs_index > 0 &&
        bof_bbs_lists_files(req->community, req->bbs_dir))
        return read_list(req->bbs_dir, NULL, fh, 0, req->bbs_index, 1,
                         req->bbs_fd) > 0;

    // Not zeroed: called for each record of a list scanned one by one, and
    // bof sets all of it.
    bof_get_post_response_t res;
    bof_post_t post;
    res.bbs_header = &post;
    if (bof_get_post(req, &res) != BOF_OK)
        return 0;
    memset(fh, 0, sizeof(*fh));
    bof_post_export(fh, &post);
    return 1;
}

bof_error_t
bof_fs_get_post(void *ctx GCC_UNUSED, const bof_get_post_t *req,
                bof_get_post_response_t *out)
{
    char path[PATHLEN];
    int rv;

    if (!req->bbs_dir || req->bbs_index <= 0 || !out || !out->bbs_header)
        return BOF_ERR_INVALID_BODY_FIELD;
    rv = bof_site_read_posts(req->bbs_dir, out->bbs_header, req->bbs_index, 1,
                             req->bbs_fd);
    if (rv <= 0)
        return BOF_ERR_COULDNT_FIND_POST;
    if (out->bbs_header->bbs_post_file[0]) {
        setdirpath(path, req->bbs_dir, out->bbs_header->bbs_post_file);
        strlcpy(out->bbs_path, path, sizeof(out->bbs_path));
    } else {
        out->bbs_path[0] = '\0';
    }
    return BOF_OK;
}

bof_error_t
bof_fs_find_post(void *ctx GCC_UNUSED, const bof_post_key_t *key,
                 bof_found_post_t *out)
{
    int i, fd = -1;

    if (!is_valid_existing_brdname(key->community) ||
        strchr(key->bbs_post_file, '/'))
        return BOF_ERR_INVALID_BODY_FIELD;
    setbfile(out->bbs_dir, key->community, FN_DIR);
    if (!dashf(out->bbs_dir))
        return BOF_ERR_COULDNT_FIND_COMMUNITY;

    // By its AID (bof_site_find_post()); else one by one (names that
    // are not M. or G., e.g. locked posts).
    if ((i = bof_site_find_post(out->bbs_dir, key->bbs_post_file,
                                out->bbs_header)) > 0) {
        out->bbs_index = i;
        return BOF_OK;
    }
    for (i = 1; bof_site_read_posts(out->bbs_dir, out->bbs_header, i, 1,
                                    &fd) > 0; i++) {
        if (strcmp(out->bbs_header->bbs_post_file, key->bbs_post_file) == 0) {
            close(fd);
            out->bbs_index = i;
            return BOF_OK;
        }
    }
    if (fd != -1)
        close(fd);
    return BOF_ERR_COULDNT_FIND_POST;
}
