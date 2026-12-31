/*
 * mail.c - bof (Birds Of Feather): the files backend of the mailboxes
 * (bof_mailbox_files).
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 * The files of a mailbox (home/<c>/<id>/.DIR, M.*) are all there is, as
 * mbbsd wrote them before. The trash is the time capsule of the mailbox
 * (deleted mails archived as deleted posts are, see site/adapter/files/record.c).
 * Mails have no IDs here, and their mailbox is taken as the recipient.
 */

#include "../files_int.h"

static bof_error_t
fs_create_private_message(void *ctx GCC_UNUSED,
                              const bof_actor_t *actor GCC_UNUSED,
                              const bof_create_private_message_t *req,
                              bof_private_message_t *out)
{
    char buf[8192], src[PATHLEN] = "";
    home_mail_t hm;
    char owner[sizeof(hm.fh.owner)] = "";
    char title[sizeof(hm.fh.title)] = "";
    FILE *fp, *in = NULL;
    size_t n;

    if (req->bbs_copy_of)
        sethomefile(src, req->bbs_copy_of->bbs_mailbox,
                    req->bbs_copy_of->bbs_filename);
    else if (req->bbs_file)
        strlcpy(src, req->bbs_file, sizeof(src));
    if (src[0] && !(in = fopen(src, "r")))
        return BOF_ERR_COULDNT_CREATE_PRIVATE_MESSAGE;
    if (!(fp = home_mail_begin(&hm, req->recipient))) {
        if (in)
            fclose(in);
        return BOF_ERR_COULDNT_CREATE_PRIVATE_MESSAGE;
    }
    if (in) {
        while ((n = fread(buf, 1, sizeof(buf), in)) > 0)
            if (fwrite(buf, 1, n, fp) != n)
                break;
        int bad = ferror(in) || n > 0;
        fclose(in);
        if (bad) {
            fclose(fp);
            unlink(hm.fpath);
            return BOF_ERR_COULDNT_CREATE_PRIVATE_MESSAGE;
        }
    } else if (req->content_len &&
               fwrite(req->content, 1, req->content_len, fp) !=
                   req->content_len) {
        fclose(fp);
        unlink(hm.fpath);
        return BOF_ERR_COULDNT_CREATE_PRIVATE_MESSAGE;
    }
    bof_text_export(owner, sizeof(owner),
                    req->bbs_owner ? req->bbs_owner : "", 0);
    bof_text_export(title, sizeof(title),
                    req->bbs_title ? req->bbs_title : "", 0);
    if (home_mail_end(&hm, owner, title, req->bbs_filemode) < 0)
        return BOF_ERR_COULDNT_CREATE_PRIVATE_MESSAGE;
    if (out) {
        out->id = 0;
        strlcpy(out->creator, req->bbs_creator, sizeof(out->creator));
        strlcpy(out->recipient, req->bbs_recipient, sizeof(out->recipient));
        out->published = time4_to_time(hm.fh.modified);
        out->read = (hm.fh.filemode & FILE_READ) ? 1 : 0;
        strlcpy(out->bbs_path, hm.fpath, sizeof(out->bbs_path));
        if (out->bbs_header)
            bof_post_import(out->bbs_header, &hm.fh);
    }
    return BOF_OK;
}

// The index of a mail in .DIR, or 0.
static int
find_mail(const bof_private_message_ref_t *pm, char *dir, size_t sz)
{
    bof_post_t post;

    return bof_find_mail_record(pm, dir, sz, &post);
}

static bof_error_t
fs_edit_private_message(void *ctx GCC_UNUSED,
                            const bof_actor_t *actor GCC_UNUSED,
                            const bof_edit_private_message_t *req)
{
    const bof_private_message_ref_t *pm = &req->private_message;
    char dir[PATHLEN], path[PATHLEN];
    int idx;

    if (!(idx = find_mail(pm, dir, sizeof(dir))))
        return BOF_ERR_COULDNT_FIND_PRIVATE_MESSAGE;
    sethomefile(path, pm->bbs_mailbox, pm->bbs_filename);
    if (req->bbs_file) {
        if (strcmp(req->bbs_file, path) != 0 && Copy(req->bbs_file, path) != 0)
            return BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE;
    } else {
        FILE *fp = fopen(path, "w");
        int bad = !fp || (req->content_len &&
                          fwrite(req->content, 1, req->content_len, fp) !=
                              req->content_len);
        if (fp && fclose(fp) != 0)
            bad = 1;
        if (bad)
            return BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE;
    }
    if (req->bbs_title && *req->bbs_title &&
        bof_files_modify_record(dir, idx, pm->bbs_filename, 0, req->bbs_title,
                                NULL, NULL, 0, 0, NULL, 0, 0, NULL) != 0)
        return BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE;
    return BOF_OK;
}

static bof_error_t
update_modes(const bof_private_message_ref_t *pm, uint16_t set, uint16_t clear,
             bof_post_t *out)
{
    char dir[PATHLEN];
    fileheader_t fh;
    int idx = find_mail(pm, dir, sizeof(dir));

    if (!idx)
        return BOF_ERR_COULDNT_FIND_PRIVATE_MESSAGE;
    if (bof_files_modify_record(dir, idx, pm->bbs_filename, 0, NULL, NULL, NULL,
                                0, 0, NULL, set, clear, &fh) != 0)
        return BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE;
    if (out)
        bof_post_import(out, &fh);
    return BOF_OK;
}

static bof_error_t
fs_mark_private_message_as_read(void *ctx GCC_UNUSED,
                                    const bof_actor_t *actor GCC_UNUSED,
                                    const bof_private_message_ref_t *pm,
                                    int read)
{
    return update_modes(pm, read ? FILE_READ : 0, read ? 0 : FILE_READ, NULL);
}

static bof_error_t
fs_mark_all_private_messages_as_read(void *ctx GCC_UNUSED,
                                             const bof_actor_t *actor GCC_UNUSED,
                                             const char *mailbox)
{
    char dir[PATHLEN];
    fileheader_t fh;
    off_t i, num;
    int fd;

    sethomedir(dir, mailbox);
    if ((fd = open(dir, O_RDWR)) < 0)
        return BOF_OK;
    num = lseek(fd, 0, SEEK_END);
    num = num < 0 ? 0 : num / (off_t)sizeof(fileheader_t);
    for (i = 0; i < num; i++) {
        if (pread(fd, &fh, sizeof(fh), i * (off_t)sizeof(fh)) != sizeof(fh))
            break;
        if (fh.filemode & FILE_READ)
            continue;
        fh.filemode |= FILE_READ;
        if (pwrite(fd, &fh, sizeof(fh), i * (off_t)sizeof(fh)) != sizeof(fh))
            break;
    }
    close(fd);
    return BOF_OK;
}

static bof_error_t
fs_set_private_message_modes(void *ctx GCC_UNUSED,
                                     const bof_actor_t *actor GCC_UNUSED,
                                     const bof_private_message_ref_t *pm,
                                     uint16_t set, uint16_t clear,
                                     bof_post_t *bbs_header)
{
    return update_modes(pm, set, clear, bbs_header);
}

static bof_error_t
fs_delete_private_message(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                              const bof_private_message_ref_t *pm, int deleted)
{
    char dir[PATHLEN];
    fileheader_t fh;
    int idx;

    if (!deleted) {
        sethomedir(dir, pm->bbs_mailbox);
        if (!bof_files_find_archived(dir, pm->bbs_filename, &fh))
            return BOF_ERR_COULDNT_FIND_PRIVATE_MESSAGE;
        // The archive keeps no modes; a deleted mail was seen.
        switch (bof_files_restore_content(dir, &fh, FILE_READ,
                                          bof_actor_name(actor),
                                          actor ? actor->from : NULL, NULL)) {
        case RESTORE_FILE_CONTENT_SUCCESS:
            return BOF_OK;
        case RESTORE_FILE_CONTENT_NOT_FOUND:
            return BOF_ERR_COULDNT_FIND_PRIVATE_MESSAGE;
        default:
            return BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE;
        }
    }
    if (!(idx = find_mail(pm, dir, sizeof(dir))) ||
        get_fileheader(dir, &fh, idx) != 1)
        return BOF_ERR_COULDNT_FIND_PRIVATE_MESSAGE;
    if (delete_fileheader(dir, &fh, idx) != 0)
        return BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE;
    // To the time capsule, the recycle bin of the files.
    bof_files_delete_content(dir, &fh, dir, NULL, 0, NULL,
                             bof_actor_name(actor), actor ? actor->from : NULL);
    return BOF_OK;
}

typedef struct {
    int (*selected)(const bof_post_t *fh, int index, void *ctx);
    void (*removed)(const bof_post_t *fh, void *ctx);
    void *ctx;
    const char *dir;
    const bof_actor_t *actor;
} prune_ctx_t;

// Picked mails go to the time capsule before bof_files_prune() unlinks them.
static int
prune_selected(const fileheader_t *fh, int index, void *vctx)
{
    prune_ctx_t *c = vctx;
    if (!c->selected(BOF_POST(fh), index, c->ctx))
        return 0;
    bof_files_delete_content(c->dir, fh, c->dir, NULL, 0, NULL,
                             bof_actor_name(c->actor),
                             c->actor ? c->actor->from : NULL);
    return 1;
}

static void
prune_removed(const fileheader_t *fh, void *vctx)
{
    prune_ctx_t *c = vctx;
    if (c->removed)
        c->removed(BOF_POST(fh), c->ctx);
}

static bof_error_t
fs_delete_private_messages(
    void *ctx GCC_UNUSED, const bof_actor_t *actor, const char *mailbox,
    uint16_t bbs_keep_modes,
    int (*bbs_selected)(const bof_post_t *fh, int index, void *sctx),
    void (*bbs_removed)(const bof_post_t *fh, void *sctx), void *sctx,
    int *deleted)
{
    char dir[PATHLEN];
    int n;

    sethomedir(dir, mailbox);
    prune_ctx_t c = { bbs_selected, bbs_removed, sctx, dir, actor };
    n = bof_files_prune(dir, bbs_keep_modes, 0, 0, prune_selected,
                        prune_removed, &c, bof_actor_name(actor));
    if (n < 0)
        return BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE;
    if (deleted)
        *deleted = n;
    return BOF_OK;
}

// fh as stored.
static void
from_record(bof_private_message_t *out, const char *mailbox,
            const fileheader_t *fh, const char *path, int64_t deleted_at)
{
    time4_t stamp = get_fhdr_stamp_ts(fh->filename);

    memset(out->creator, 0, sizeof(out->creator));
    if (is_validuserid(fh->owner))
        strlcpy(out->creator, fh->owner, sizeof(out->creator));
    strlcpy(out->recipient, mailbox, sizeof(out->recipient));
    out->id = 0;
    out->published = time4_to_time(time4_is_valid(stamp) ? stamp :
                                   fh->modified);
    out->updated = 0;
    out->read = (fh->filemode & FILE_READ) ? 1 : 0;
    out->deleted = deleted_at != 0;
    out->bbs_deleted_at = deleted_at;
    out->bbs_deleted_by[0] = '\0';
    out->bbs_bytes = dashs(path) > 0 ? (uint64_t)dashs(path) : 0;
    out->bbs_path[0] = '\0';
    if (!deleted_at)
        strlcpy(out->bbs_path, path, sizeof(out->bbs_path));
    if (out->bbs_header)
        bof_post_import_stored(out->bbs_header, fh);
}

// The trash: what the time capsule archived and is not back, the last
// deleted first, with its last revision.
static int
list_trash(const bof_get_private_messages_t *req, bof_private_message_t *out,
           int *total)
{
    char dir[PATHLEN], path[PATHLEN], rev[PATHLEN];
    fileheader_t *ar;
    int n, i, j, k, count = 0, all = 0;

    sethomedir(dir, req->bbs_mailbox);
    n = timecapsule_get_max_archive_number(dir, sizeof(fileheader_t));
    if (n <= 0 || !(ar = calloc(n, sizeof(*ar))))
        return n <= 0 ? 0 : -1;
    if (!timecapsule_get_archive_blobs(dir, 0, n, ar, sizeof(*ar))) {
        free(ar);
        return -1;
    }
    for (i = n - 1; i >= 0; i--) {
        int maxrev;

        if (!ar[i].filename[0] || ar[i].filename[0] == '.' ||
            strchr(ar[i].filename, '/'))
            continue;
        // Archived again later.
        for (k = 0, j = i + 1; j < n && !k; j++)
            k = strcmp(ar[j].filename, ar[i].filename) == 0;
        setdirpath(path, dir, ar[i].filename);
        if (k || dashf(path) ||
            (maxrev = timecapsule_get_max_revision_number(path)) < 1 ||
            !timecapsule_get_by_revision(path, maxrev, rev, sizeof(rev)) ||
            !dashf(rev))
            continue;
        if (all++ < req->offset || (req->limit && count >= req->limit))
            continue;
        if (req->limit) {
            time4_t at = dasht4(rev);
            from_record(&out[count], req->bbs_mailbox, &ar[i], rev,
                        time4_is_valid(at) ? time4_to_time(at) : 1);
            count++;
        }
    }
    free(ar);
    if (total)
        *total = all;
    return count;
}

// The mailbox: its .DIR.
static int
list_mails(const bof_get_private_messages_t *req, bof_private_message_t *out,
           int *total)
{
    char dir[PATHLEN], path[PATHLEN];
    fileheader_t *fhs = NULL;
    int n, i, count = 0, all = 0;

    sethomedir(dir, req->bbs_mailbox);
    n = get_num_records(dir, sizeof(fileheader_t));
    if (n > 0 && !(fhs = calloc(n, sizeof(*fhs))))
        return -1;
    if (n > 0 && (n = get_records(dir, fhs, sizeof(*fhs), 1, n)) < 0) {
        free(fhs);
        return -1;
    }
    for (i = 0; i < n; i++) {
        if (!fhs[i].filename[0] || fhs[i].filename[0] == '.' ||
            (req->unread_only && (fhs[i].filemode & FILE_READ)))
            continue;
        if (all++ < req->offset || (req->limit && count >= req->limit))
            continue;
        if (req->limit) {
            sethomefile(path, req->bbs_mailbox, fhs[i].filename);
            from_record(&out[count++], req->bbs_mailbox, &fhs[i], path, 0);
        }
    }
    free(fhs);
    if (total)
        *total = all;
    return count;
}

static bof_error_t
fs_get_private_messages(void *ctx GCC_UNUSED,
                            const bof_get_private_messages_t *req,
                            bof_private_message_t *out, int *count, int *total)
{
    int n;

    if (total)
        *total = 0;
    n = req->bbs_trash ? list_trash(req, out, total)
                       : list_mails(req, out, total);
    if (n < 0)
        return BOF_ERR_UNKNOWN;
    if (count)
        *count = n;
    return BOF_OK;
}

static bof_error_t
fs_get_mailbox_counts(void *ctx GCC_UNUSED, const char *mailbox,
                              int *mails, int *unread, int *trash)
{
    // .DIR as it is (records, as the limits always counted).
    bof_get_private_messages_t req = { .bbs_mailbox = mailbox };
    if (mails) {
        char dir[PATHLEN];
        int n;
        sethomedir(dir, mailbox);
        n = get_num_records(dir, sizeof(fileheader_t));
        *mails = n > 0 ? n : 0;
    }
    req.unread_only = 1;
    if (unread && list_mails(&req, NULL, unread) < 0)
        return BOF_ERR_UNKNOWN;
    req.unread_only = 0;
    if (trash && list_trash(&req, NULL, trash) < 0)
        return BOF_ERR_UNKNOWN;
    return BOF_OK;
}

static bof_error_t
fs_get_private_message_file(void *ctx GCC_UNUSED,
                                    const bof_private_message_ref_t *pm,
                                    const char *path)
{
    char src[PATHLEN], rev[PATHLEN];
    int maxrev;

    sethomefile(src, pm->bbs_mailbox, pm->bbs_filename);
    // Of the trash: its last revision in the time capsule.
    if (!dashf(src) &&
        (maxrev = timecapsule_get_max_revision_number(src)) > 0 &&
        timecapsule_get_by_revision(src, maxrev, rev, sizeof(rev)))
        strlcpy(src, rev, sizeof(src));
    return Copy(src, path) == 0 ? BOF_OK : BOF_ERR_COULDNT_FIND_PRIVATE_MESSAGE;
}

static bof_error_t
fs_rebuild_mailbox(void *ctx GCC_UNUSED,
                           const bof_actor_t *actor GCC_UNUSED,
                           const char *mailbox)
{
    char home[PATHLEN], cmd[PATHLEN * 2];

    sethomepath(home, mailbox);
    snprintf(cmd, sizeof(cmd), "bin/buildir '%s' > /dev/null", home);
    return system(cmd) == 0 ? BOF_OK : BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE;
}

const bof_mailbox_ops_t bof_mailbox_files = {
    .name = "files",
    .create_private_message = fs_create_private_message,
    .edit_private_message = fs_edit_private_message,
    .mark_private_message_as_read = fs_mark_private_message_as_read,
    .mark_all_private_messages_as_read = fs_mark_all_private_messages_as_read,
    .set_private_message_modes = fs_set_private_message_modes,
    .delete_private_message = fs_delete_private_message,
    .delete_private_messages = fs_delete_private_messages,
    .get_private_messages = fs_get_private_messages,
    .get_mailbox_counts = fs_get_mailbox_counts,
    .get_private_message_file = fs_get_private_message_file,
    .rebuild_mailbox = fs_rebuild_mailbox,
    // Nothing kept of a mailbox but its files, which go with the home.
};
