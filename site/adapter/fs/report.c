/*
 * report.c - bof (Birds Of Feather), the files backend: reports of posts
 * and comments to the moderators of a board.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 * The reports of a board are records of a fixed size (bof_report_t) in
 * FN_REPORTS of the board directory, in the order made; a report's ID is
 * its position. New ones are appended and resolving one rewrites it in
 * place, both under the lock of the file. Reports against the rules of
 * the site are also listed (by board and ID) in FN_SITE_REPORTS, for the
 * site's admins.
 */

#include "../files_int.h"
#include "fs.h"

// On-disk report record (2008 bytes, 32-bit unsigned timestamps until 2106).
typedef struct {
    int64_t bbs_size;
    uint64_t bbs_hash;
    int32_t id;
    int32_t type;
    int32_t published;
    int32_t updated;
    int32_t resolved;
    int32_t bbs_floor;
    int32_t violates_instance_rules;
    int32_t bbs_reserved;
    char creator[16];
    char resolver[16];
    char bbs_post_file[BOF_POST_FILE_MAX];
    char original_post_name[80];
    char original_comment_text[256];
    char reason[512];
    char bbs_community[BOF_COMMUNITY_NAME_MAX];
    int32_t bbs_line_from, bbs_line_to;
    char original_post_body[1024];
} fs_report_t;

_Static_assert(sizeof(fs_report_t) == 2008, "the size of a report on disk");

// An entry of the site's list of reports.
typedef struct {
    char community[16];
    int32_t id;
    int32_t published;
} site_report_t;

static void
report_from_disk(const fs_report_t *d, bof_report_t *r)
{
    memset(r, 0, sizeof(*r));
    r->bbs_size = d->bbs_size;
    r->bbs_hash = d->bbs_hash;
    r->id = d->id;
    r->type = d->type;
    r->published = d->published ? (int64_t)time4_to_time(d->published) : 0;
    r->updated = d->updated ? (int64_t)time4_to_time(d->updated) : 0;
    r->resolved = d->resolved;
    r->bbs_floor = d->bbs_floor;
    r->violates_instance_rules = d->violates_instance_rules;
    r->bbs_reserved = d->bbs_reserved;
    memcpy(r->creator, d->creator, sizeof(r->creator));
    memcpy(r->resolver, d->resolver, sizeof(r->resolver));
    memcpy(r->bbs_post_file, d->bbs_post_file, sizeof(r->bbs_post_file));
    memcpy(r->original_post_name, d->original_post_name,
           sizeof(r->original_post_name));
    memcpy(r->original_comment_text, d->original_comment_text,
           sizeof(r->original_comment_text));
    memcpy(r->reason, d->reason, sizeof(r->reason));
    memcpy(r->bbs_community, d->bbs_community, sizeof(r->bbs_community));
    r->bbs_line_from = d->bbs_line_from;
    r->bbs_line_to = d->bbs_line_to;
    memcpy(r->original_post_body, d->original_post_body,
           sizeof(r->original_post_body));
}

static void
report_to_disk(const bof_report_t *r, fs_report_t *d)
{
    memset(d, 0, sizeof(*d));
    d->bbs_size = r->bbs_size;
    d->bbs_hash = r->bbs_hash;
    d->id = r->id;
    d->type = r->type;
    d->published = r->published ? time_to_time4((time_t)r->published) : 0;
    d->updated = r->updated ? time_to_time4((time_t)r->updated) : 0;
    d->resolved = r->resolved;
    d->bbs_floor = r->bbs_floor;
    d->violates_instance_rules = r->violates_instance_rules;
    d->bbs_reserved = r->bbs_reserved;
    memcpy(d->creator, r->creator, sizeof(d->creator));
    memcpy(d->resolver, r->resolver, sizeof(d->resolver));
    memcpy(d->bbs_post_file, r->bbs_post_file, sizeof(d->bbs_post_file));
    memcpy(d->original_post_name, r->original_post_name,
           sizeof(d->original_post_name));
    memcpy(d->original_comment_text, r->original_comment_text,
           sizeof(d->original_comment_text));
    memcpy(d->reason, r->reason, sizeof(d->reason));
    memcpy(d->bbs_community, r->bbs_community, sizeof(d->bbs_community));
    d->bbs_line_from = r->bbs_line_from;
    d->bbs_line_to = r->bbs_line_to;
    memcpy(d->original_post_body, r->original_post_body,
           sizeof(d->original_post_body));
}

// The texts of a report, in the storage encoding on disk. Those not changed
// keep the bytes of old (NULL: none), as they may be cut in UTF-8.
#define REPORT_TEXTS(F) \
    F(original_post_name) F(original_comment_text) F(reason) \
    F(original_post_body)

static void
report_texts_to_mb(bof_report_t *r)
{
#define F(f) STORAGE_TO_UTF8(r->f, r->f, sizeof(r->f));
    if (STORAGE_IS_BIG5) {
        REPORT_TEXTS(F)
    }
#undef F
}

static void
report_texts_to_storage(fs_report_t *d, const fs_report_t *old)
{
    bof_report_t was;

    if (!STORAGE_IS_BIG5)
        return;
    if (old) {
        report_from_disk(old, &was);
        report_texts_to_mb(&was);
    }
#define F(f) \
    if (old && strcmp(d->f, was.f) == 0) \
        memcpy(d->f, old->f, sizeof(d->f)); \
    else \
        UTF8_TO_STORAGE(d->f, d->f, sizeof(d->f));
    REPORT_TEXTS(F)
#undef F
}

static void
reports_path(const char *community, char *path)
{
    setbfile(path, community, FN_REPORTS);
}

// Opens the reports of community, locked; -1 if it cannot.
static int
open_reports(const char *community, int flags)
{
    char path[PATHLEN];
    int fd;

    reports_path(community, path);
    if ((fd = (flags & O_CREAT) ? OpenCreate(path, flags & ~O_CREAT) :
                                  open(path, flags)) < 0)
        return -1;
    if (flock(fd, (flags & O_ACCMODE) == O_RDONLY ? LOCK_SH : LOCK_EX) < 0) {
        close(fd);
        return -1;
    }
    return fd;
}

static void
close_reports(int fd)
{
    flock(fd, LOCK_UN);
    close(fd);
}

static int
read_report(int fd, int32_t id, bof_report_t *r)
{
    fs_report_t d;
    if (pread(fd, &d, sizeof(d), (off_t)(id - 1) * sizeof(d)) !=
        (ssize_t)sizeof(d))
        return 0;
    report_from_disk(&d, r);
    report_texts_to_mb(r);
    return 1;
}

static int
write_report(int fd, int32_t id, const bof_report_t *r)
{
    fs_report_t d, old;
    int had = pread(fd, &old, sizeof(old), (off_t)(id - 1) * sizeof(old)) ==
        (ssize_t)sizeof(old);

    report_to_disk(r, &d);
    report_texts_to_storage(&d, had ? &old : NULL);
    return pwrite(fd, &d, sizeof(d), (off_t)(id - 1) * sizeof(d)) ==
        (ssize_t)sizeof(d);
}

bof_error_t
bof_fs_create_report(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                     const bof_create_report_t *req, bof_report_t *out)
{
    const bof_post_ref_t *post = &req->post;
    const bof_post_t *fh = post->bbs_header;
    char path[PATHLEN];
    bof_report_t r, old;
    struct stat st;
    int fd, src;
    int32_t n;

    if (!post->community || !post->bbs_dir || !fh || !fh->bbs_post_file[0] ||
        !actor || !actor->name || !*actor->name || !req->reason ||
        !*req->reason || req->bbs_floor < 0 ||
        (req->bbs_floor > 0 && !req->bbs_comment_text))
        return BOF_ERR_INVALID_BODY_FIELD;

    memset(&r, 0, sizeof(r));
    r.type = req->bbs_floor > 0 ? BOF_REPORT_COMMENT : BOF_REPORT_POST;
    r.published = (int64_t)time(NULL);
    r.bbs_floor = req->bbs_floor;
    r.violates_instance_rules = req->violates_instance_rules ? 1 : 0;
    strlcpy(r.creator, actor->name, sizeof(r.creator));
    strlcpy(r.bbs_post_file, fh->bbs_post_file, sizeof(r.bbs_post_file));
    strlcpy(r.original_post_name, fh->name, sizeof(r.original_post_name));
    if (req->bbs_comment_text)
        strlcpy(r.original_comment_text, req->bbs_comment_text,
                sizeof(r.original_comment_text));
    strlcpy(r.reason, req->reason, sizeof(r.reason));
    if (!r.bbs_floor && req->bbs_line_from > 0 &&
        req->bbs_line_to >= req->bbs_line_from) {
        r.bbs_line_from = req->bbs_line_from;
        r.bbs_line_to = req->bbs_line_to;
        strlcpy(r.original_post_body, req->bbs_lines ? req->bbs_lines : "",
                sizeof(r.original_post_body));
    }
    strlcpy(r.bbs_community, post->community, sizeof(r.bbs_community));

    // The post as reported, by the version of its content.
    setdirpath(path, post->bbs_dir, fh->bbs_post_file);
    if ((src = open(path, O_RDONLY)) < 0)
        return BOF_ERR_COULDNT_FIND_POST;
    bof_post_version_t ver = { 0 };
    if (fstat(src, &st) == 0)
        bof_files_get_version(src, st.st_size, &ver);
    close(src);
    r.bbs_size = ver.size;
    r.bbs_hash = ver.hash;

    if ((fd = open_reports(post->community, O_RDWR | O_CREAT)) < 0)
        return BOF_ERR_COULDNT_CREATE_REPORT;
    if (fstat(fd, &st) != 0) {
        close_reports(fd);
        return BOF_ERR_COULDNT_CREATE_REPORT;
    }
    n = (int32_t)(st.st_size / sizeof(fs_report_t));
    // One open report per person per post or comment, and only so many
    // in a while.
    int recent = 0;
    for (int32_t id = 1; id <= n; id++) {
        if (!read_report(fd, id, &old) || strcasecmp(old.creator, r.creator))
            continue;
        if (!old.resolved && old.type == r.type &&
            old.bbs_floor == r.bbs_floor &&
            strcmp(old.bbs_post_file, r.bbs_post_file) == 0) {
            close_reports(fd);
            return BOF_ERR_BBS_ALREADY_REPORTED;
        }
        if (r.published - old.published < BOF_REPORT_RATE_WINDOW)
            recent++;
    }
    if (recent >= BOF_REPORT_RATE_MAX) {
        close_reports(fd);
        return BOF_ERR_RATE_LIMITED;
    }
    r.id = n + 1;
    if (!write_report(fd, r.id, &r)) {
        close_reports(fd);
        return BOF_ERR_COULDNT_CREATE_REPORT;
    }
    close_reports(fd);

    if (r.violates_instance_rules) {
        site_report_t e = {
            .id = r.id, .published = time_to_time4((time_t)r.published),
        };
        strlcpy(e.community, r.bbs_community, sizeof(e.community));
        if ((fd = OpenCreate(FN_SITE_REPORTS, O_WRONLY | O_APPEND)) >= 0) {
            flock(fd, LOCK_EX);
            if (write(fd, &e, sizeof(e)) != (ssize_t)sizeof(e))
                ;  // the report is still on its board
            flock(fd, LOCK_UN);
            close(fd);
        }
    }
    if (out)
        *out = r;
    return BOF_OK;
}

// The site's reports, newest first (see bof_list_reports()).
static bof_error_t
list_site_reports(const bof_list_reports_t *req,
                  bof_list_reports_response_t *out)
{
    site_report_t e;
    bof_report_t r;
    struct stat st;
    int fd, bfd;

    if ((fd = open(FN_SITE_REPORTS, O_RDONLY)) < 0)
        return BOF_OK;
    flock(fd, LOCK_SH);
    if (fstat(fd, &st) == 0) {
        for (off_t i = st.st_size / sizeof(e); i > 0; i--) {
            if (pread(fd, &e, sizeof(e), (i - 1) * sizeof(e)) !=
                (ssize_t)sizeof(e))
                continue;
            e.community[sizeof(e.community) - 1] = '\0';
            if ((bfd = open_reports(e.community, O_RDONLY)) < 0)
                continue;
            int ok = read_report(bfd, e.id, &r) && r.id == e.id;
            close_reports(bfd);
            if (!ok)
                continue;
            if (!r.resolved)
                out->bbs_unresolved++;
            if ((req->unresolved_only && r.resolved) ||
                out->count >= req->limit)
                continue;
            out->reports[out->count++] = r;
        }
    }
    flock(fd, LOCK_UN);
    close(fd);
    return BOF_OK;
}

bof_error_t
bof_fs_list_reports(void *ctx GCC_UNUSED, const bof_list_reports_t *req,
                    bof_list_reports_response_t *out)
{
    bof_report_t r;
    struct stat st;
    int fd;

    out->count = 0;
    out->bbs_unresolved = 0;
    if (!out->reports || req->limit <= 0)
        return BOF_ERR_INVALID_BODY_FIELD;
    if (!req->community)
        return list_site_reports(req, out);
    if ((fd = open_reports(req->community, O_RDONLY)) < 0)
        return BOF_OK;  // none yet
    if (fstat(fd, &st) == 0) {
        for (int32_t id = (int32_t)(st.st_size / sizeof(fs_report_t)); id > 0; id--) {
            // Those against the rules of the site are for the site only.
            if (!read_report(fd, id, &r) || r.violates_instance_rules)
                continue;
            if (!r.resolved)
                out->bbs_unresolved++;
            if ((req->unresolved_only && r.resolved) ||
                out->count >= req->limit)
                continue;
            out->reports[out->count++] = r;
        }
    }
    close_reports(fd);
    return BOF_OK;
}

bof_error_t
bof_fs_resolve_report(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                      const bof_resolve_report_t *req, bof_report_t *out)
{
    bof_report_t r;
    int fd;

    if (!req->community || req->report_id <= 0 || !actor || !actor->name)
        return BOF_ERR_INVALID_BODY_FIELD;
    if ((fd = open_reports(req->community, O_RDWR)) < 0)
        return BOF_ERR_COULDNT_RESOLVE_REPORT;
    if (!read_report(fd, req->report_id, &r) || r.id != req->report_id ||
        (req->type && r.type != req->type)) {
        close_reports(fd);
        return BOF_ERR_COULDNT_RESOLVE_REPORT;
    }
    r.resolved = req->resolved ? 1 : 0;
    r.updated = (int64_t)time(NULL);
    strlcpy(r.resolver, req->resolved ? actor->name : "", sizeof(r.resolver));
    if (!write_report(fd, r.id, &r)) {
        close_reports(fd);
        return BOF_ERR_COULDNT_RESOLVE_REPORT;
    }
    close_reports(fd);
    if (out)
        *out = r;
    return BOF_OK;
}

// Whether r is about what req names, in its post.
static int
in_items(const bof_report_t *r, const bof_bbs_resolve_item_reports_t *req)
{
    if (req->bbs_ncomments <= 0)
        return req->bbs_floor <= 0 || r->bbs_floor == req->bbs_floor;
    for (int i = 0; i < req->bbs_ncomments; i++)
        if (req->bbs_comments[i].bbs_floor == r->bbs_floor)
            return 1;
    return 0;
}

bof_error_t
bof_fs_resolve_item_reports(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                            const bof_bbs_resolve_item_reports_t *req,
                            int *count)
{
    bof_report_t r;
    struct stat st;
    int fd, n = 0;

    if (count)
        *count = 0;
    if (!req->community || !req->bbs_post_file || !actor || !actor->name)
        return BOF_ERR_INVALID_BODY_FIELD;
    if ((fd = open_reports(req->community, O_RDWR)) < 0)
        return BOF_OK;  // none
    if (fstat(fd, &st) == 0) {
        for (int32_t id = 1; id <= (int32_t)(st.st_size / sizeof(fs_report_t)); id++) {
            if (!read_report(fd, id, &r) || !r.resolved == !req->resolved ||
                strcmp(r.bbs_post_file, req->bbs_post_file) != 0 ||
                !in_items(&r, req))
                continue;
            r.resolved = req->resolved ? 1 : 0;
            r.updated = (int64_t)time(NULL);
            strlcpy(r.resolver, req->resolved ? actor->name : "",
                    sizeof(r.resolver));
            if (write_report(fd, id, &r))
                n++;
        }
    }
    close_reports(fd);
    if (count)
        *count = n;
    return BOF_OK;
}
