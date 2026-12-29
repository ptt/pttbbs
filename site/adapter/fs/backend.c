/*
 * backend.c - bof (Birds Of Feather), the files backend: its operations.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 * bof_community_files keeps everything in the files of a classic BBS (.DIR,
 * boards/, the time capsule). bof_site gives it to bof: as the backend, or
 * as the cache of nest.svc.
 */

#include "../files_int.h"
#include "fs.h"

const bof_community_ops_t bof_community_files = {
    .name = "files",
    .bbs_lists_files = 1,
    .create_post = bof_fs_create_post,
    .edit_post = bof_fs_edit_post,
    .delete_post = bof_fs_delete_post,
    .remove_post = bof_fs_remove_post,
    .remove_posts = bof_fs_remove_posts,
    .purge_posts = bof_fs_purge_posts,
    .restore_post = bof_fs_bbs_restore_post,
    .hide_post = bof_fs_bbs_hide_post,
    .feature_post = bof_fs_feature_post,
    .set_post_modes = bof_fs_bbs_set_post_modes,
    .reset_post_score = bof_fs_bbs_reset_post_score,
    .mask_post = bof_fs_bbs_mask_post,
    .remove_crosspost = bof_fs_bbs_remove_crosspost,
    // Votes are kept only with comments in files.
    .create_post_like = NULL,
    .create_comment = bof_fs_create_comment,
    .edit_comment = bof_fs_edit_comment,
    // A comment taken out of a file could neither be restored (deleted:
    // false) nor keep its history: see bof_delete_comment_t.
    .delete_comment = NULL,
    .remove_comment = bof_fs_remove_comment,
    .create_report = bof_fs_create_report,
    .resolve_report = bof_fs_resolve_report,
    .resolve_item_reports = bof_fs_resolve_item_reports,
    .write_modlog = bof_fs_write_modlog,
    .note_modlog_edit = bof_fs_note_modlog_edit,
    .get_posts = bof_fs_get_posts,
    .get_post = bof_fs_get_post,
    .get_post_body = bof_fs_bbs_get_post_body,
    .get_comments = bof_fs_get_comments,
    // Comments in files keep no revisions of their own.
    .get_comment_revisions = NULL,
    .list_reports = bof_fs_list_reports,
    // Votes are kept only with comments in files.
    .list_post_likes = NULL,
    .list_crossposts = NULL,
    .get_crosspost_parent = NULL,
    // The files keep no crossposts to limit.
    .check_crosspost = NULL,
    .post_version_matches = bof_fs_post_version_matches,
    .refresh_post = bof_fs_refresh_post,
    // A record of the files has no room for an ID.
    .get_post_id = NULL,
    .get_post_key = NULL,
    .find_post = bof_fs_find_post,
    .get_community_id = NULL,
    .get_post_revisions = bof_fs_get_post_revisions,
    .get_post_revision_file = bof_fs_get_post_revision_file,
    .list_post_revisions = bof_fs_list_post_revisions,
    .list_archived_posts = bof_fs_list_archived_posts,
    .get_archive_years = bof_fs_get_archive_years,
    .edit_community = bof_fs_edit_community,
    .create_community = bof_fs_create_community,
    .remove_community = bof_fs_remove_community,
    .rename_community = bof_fs_rename_community,
    .ban_from_community = bof_fs_ban_from_community,
    .merge_communities = bof_fs_merge_communities,
    .rebuild_community = bof_fs_rebuild_community,
    .create_community_link = bof_fs_create_community_link,
    .delete_community_link = bof_fs_delete_community_link,
    .remove_community_links = bof_fs_remove_community_links,
};

// The records of the lists, for the backend of nest.svc.

static int
open_list(const char *dir)
{
    return open(dir, O_RDONLY);
}

static int
next_record(int fd, bof_post_t *post)
{
    fileheader_t fh;

    if (read(fd, &fh, sizeof(fh)) != (ssize_t)sizeof(fh))
        return 0;
    bof_post_import_stored(post, &fh);
    return 1;
}

static int
read_record(const char *dir, int index, bof_post_t *post)
{
    return bof_site_read_posts(dir, post, index, 1, NULL);
}

typedef struct {
    void (*change)(bof_post_t *post, const void *ctx);
    const void *ctx;
    bof_post_t *out;
} change_t;

static void
change_stored(fileheader_t *fh, const void *vctx)
{
    const change_t *c = vctx;
    bof_post_t post;

    c->change(bof_post_import_stored(&post, fh), c->ctx);
    bof_post_export_stored(fh, &post);
    if (c->out)
        bof_post_import_stored(c->out, fh);
}

static int
update_record(const char *dir, int index, const char *file,
              void (*change)(bof_post_t *post, const void *ctx),
              const void *ctx, bof_post_t *out)
{
    change_t c = { change, ctx, out };

    return bof_files_update_record(dir, index, file, change_stored, &c, NULL);
}

static void
become(bof_post_t *post, const void *ctx)
{
    *post = *(const bof_post_t *)ctx;
}

static int
replace_record(const char *dir, const bof_post_t *from, const bof_post_t *to,
               int index)
{
    return update_record(dir, index, from->bbs_post_file, become, to, NULL);
}

static int
drop_record(const char *dir, const bof_post_t *post, int index)
{
    fileheader_t fh;

    return record_of(post, &fh) ? delete_fileheader(dir, &fh, index) : -1;
}

static int
tombstone(const char *dir, int index, const bof_post_t *post,
          const char *title, const char *deleter)
{
    fileheader_t fh;

    return record_of(post, &fh) ?
        bof_files_tombstone(dir, index, &fh, title, deleter) : -1;
}

static int
put_back_record(const char *dir, const bof_post_t *post)
{
    fileheader_t fh;

    return record_of(post, &fh) ? bof_files_put_back_record(dir, &fh) : -1;
}

typedef struct {
    int (*selected)(const bof_post_t *post, int index, void *ctx);
    void (*removed)(const bof_post_t *post, void *ctx);
    void *ctx;
} prune_t;

static int
prune_selected(const fileheader_t *fh, int index, void *vctx)
{
    const prune_t *p = vctx;

    return p->selected(BOF_POST(fh), index, p->ctx);
}

static void
prune_removed(const fileheader_t *fh, void *vctx)
{
    const prune_t *p = vctx;

    p->removed(BOF_POST(fh), p->ctx);
}

int
bof_fs_prune(const char *dir, uint16_t keep_modes, int keep_records,
             int durable,
             int (*selected)(const bof_post_t *post, int index, void *ctx),
             void (*removed)(const bof_post_t *post, void *ctx),
             void *ctx, const char *deleter)
{
    prune_t p = { selected, removed, ctx };

    return bof_files_prune(dir, keep_modes, keep_records, durable,
                           prune_selected, removed ? prune_removed : NULL, &p,
                           deleter);
}

static void
list_path(char *path, const char *community)
{
    setbfile(path, community, FN_DIR);
}

#define FN_ARCHIVE FN_DIR ".a"      // and the year

static int
archive_path(char *path, const char *community, const char *file)
{
    char name[sizeof(FN_ARCHIVE) + 11];
    time4_t stamp = get_fhdr_stamp_ts(file);
    time_t t = time4_to_time(stamp);
    struct tm tm;

    if (!time4_is_valid(stamp) || !localtime_r(&t, &tm))
        return 0;
    snprintf(name, sizeof(name), FN_ARCHIVE "%d", tm.tm_year + 1900);
    setbfile(path, community, name);
    return 1;
}

static int
is_archive(const char *dir)
{
    const char *p = strrchr(dir, '/');

    p = p ? p + 1 : dir;
    return strncmp(p, FN_ARCHIVE, sizeof(FN_ARCHIVE) - 1) == 0 &&
           isdigit((unsigned char)p[sizeof(FN_ARCHIVE) - 1]);
}

static int
retire_record(const char *dir, int index, const bof_post_t *post,
              const char *title, const char *deleter)
{
    fileheader_t fh;

    return record_of(post, &fh) ?
        bof_files_retire(dir, index, &fh, title, deleter) : -1;
}

// The first year a post may be of: looking for the files of each year beats
// reading a directory with all the posts of a board.
#define FIRST_YEAR 1990

bof_error_t
bof_fs_get_archive_years(void *ctx GCC_UNUSED, const char *community,
                         bof_bbs_archive_year_t *years, int limit, int *count)
{
    time_t now = time(NULL);
    struct tm tm;
    char path[PATHLEN];

    if (!localtime_r(&now, &tm))
        return BOF_ERR_UNKNOWN;
    for (int y = FIRST_YEAR; y <= tm.tm_year + 1900 && *count < limit; y++) {
        char name[sizeof(FN_ARCHIVE) + 11];
        snprintf(name, sizeof(name), FN_ARCHIVE "%d", y);
        setbfile(path, community, name);
        off_t size = dashs(path);
        if (size >= (off_t)sizeof(fileheader_t))
            years[(*count)++] = (bof_bbs_archive_year_t){
                .year = y, .count = (int)(size / sizeof(fileheader_t)),
            };
    }
    return BOF_OK;
}

// Under boards/<c>/<community>/ (as setbpath() makes it), compared without
// making it: lists are read record by record through here.
static int
is_list_of(const char *dir, const char *community)
{
    size_t n;

    if (!community)
        return strncmp(dir, "boards/", 7) == 0;
    n = strlen(community);
    return strncasecmp(dir, "boards/", 7) == 0 &&
           tolower((unsigned char)dir[7]) ==
               tolower((unsigned char)community[0]) &&
           dir[8] == '/' && strncasecmp(dir + 9, community, n) == 0 &&
           dir[9 + n] == '/' && dir[10 + n];
}

static int
is_tombstone(const char *file)
{
    return strcmp(file, FN_SAFEDEL) == 0;
}

/* ------------------------------------------------------------------------
 * The files of posts, and texts at the paths of callers
 * ------------------------------------------------------------------------ */

static int
stat_post(const char *dir, const char *file, int64_t *size, int64_t *updated_at)
{
    char path[PATHLEN];
    struct stat st;

    setdirpath(path, dir, file);
    if (stat(path, &st) != 0 || !S_ISREG(st.st_mode))
        return 0;
    if (size)
        *size = (int64_t)st.st_size;
    if (updated_at)
        *updated_at = (int64_t)st.st_mtime;
    return 1;
}

static void
drop_post(const char *dir, const char *file)
{
    char path[PATHLEN];

    setdirpath(path, dir, file);
    unlink(path);
}

static int
copy_post(const char *dir, const char *file, char *copy)
{
    char path[PATHLEN];

    setdirpath(path, dir, file);
    scratch_path(copy, PATHLEN, "bof_deleted");
    unlink(copy);
    if (dashf(path) && Copy(path, copy) == 0)
        return 0;
    unlink(copy);
    return -1;
}

static void
aside_paths(char *path, char *aside, const char *dir, const char *file)
{
    setdirpath(path, dir, file);
    snprintf(aside, PATHLEN, "%s.stale%d", path, (int)getpid());
}

static int
set_aside(const char *dir, const char *file)
{
    char path[PATHLEN], aside[PATHLEN];

    aside_paths(path, aside, dir, file);
    return Rename(path, aside);
}

static void
end_aside(const char *dir, const char *file, int put_back)
{
    char path[PATHLEN], aside[PATHLEN];

    aside_paths(path, aside, dir, file);
    if (put_back)
        Rename(aside, path);
    else
        unlink(aside);
}

static char *
read_text(const char *path, size_t max, size_t *len)
{
    struct stat st;
    char *text = NULL;
    size_t n = 0;
    int fd = open(path, O_RDONLY);

    if (fd < 0)
        return NULL;
    if (fstat(fd, &st) == 0 && S_ISREG(st.st_mode) &&
        (!max || (uint64_t)st.st_size <= max) &&
        (text = malloc((size_t)st.st_size + 1))) {
        while (n < (size_t)st.st_size) {
            ssize_t got = read(fd, text + n, (size_t)st.st_size - n);
            if (got <= 0)
                break;
            n += (size_t)got;
        }
        if (n != (size_t)st.st_size) {
            free(text);
            text = NULL;
        } else {
            text[n] = '\0';
            *len = n;
        }
    }
    close(fd);
    return text;
}

static int
write_text(const char *path, const char *text, size_t len)
{
    FILE *fp = fopen(path, "w");
    int bad;

    if (!fp)
        return -1;
    bad = len && fwrite(text, 1, len, fp) != len;
    bad |= fclose(fp) != 0;
    return bad ? -1 : 0;
}

static void
drop_text(const char *path)
{
    unlink(path);
}

static void
work_path(char *path, const char *dir)
{
    snprintf(path, PATHLEN, "%s.note%d", dir, (int)getpid());
}

static const bof_files_ops_t files_ops = {
    .stat_post = stat_post,
    .drop_post = drop_post,
    .copy_post = copy_post,
    .set_aside = set_aside,
    .end_aside = end_aside,
    .has_list = dashf,
    .read_text = read_text,
    .write_text = write_text,
    .append_text = file_appendf_utf8,
    .drop_text = drop_text,
    .work_path = work_path,
    .list_path = list_path,
    .post_path = setdirpath,
    .mailbox_path = sethomedir,
    .mail_path = sethomefile,
    .is_list_of = is_list_of,
    .is_tombstone = is_tombstone,
    .community = &bof_community_files,
    .open_list = open_list,
    .next_record = next_record,
    .read_record = read_record,
    .find_record = bof_site_find_post,
    .update_record = update_record,
    .replace_record = replace_record,
    .drop_record = drop_record,
    .tombstone = tombstone,
    .prune = bof_fs_prune,
    .put_back_record = put_back_record,
    .archive_path = archive_path,
    .is_archive = is_archive,
    .retire_record = retire_record,
    .hide_record = bof_fs_bbs_hide_record,
    .name_post = bof_bbs_name_post,
};

const bof_site_t bof_site = {
    .community = &BOF_DEFAULT_COMMUNITY,
    .mailbox = IS_ENABLED(CONFIG_MAILBOX) ? NULL : &bof_mailbox_files,
    .files = &files_ops,
    .host = &bof_site_ops,
};
