/*
 * mail.c - bof (Birds Of Feather): the mailbox.svc backend of the
 * mailboxes (bof_mailbox_svc, CONFIG_MAILBOX).
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 * mailbox.svc keeps the mailboxes (include/mailbox.h) and writes their
 * files (home/<c>/<id>/.DIR, M.*) as its cache, which it alone writes;
 * mails are read from that cache. Deleted mails go to its trash.
 */

#include "../bof_int.h"
#include "mailbox_svc.h"
#include "bof_storage.h"

static void
from_entry(bof_private_message_t *out, const mail_entry_t *e)
{
    if (!out)
        return;
    out->id = e->id;
    strlcpy(out->creator, e->creator, sizeof(out->creator));
    strlcpy(out->recipient, e->recipient, sizeof(out->recipient));
    out->published = e->published;
    out->updated = e->updated;
    out->read = (e->header.filemode & FILE_READ) ? 1 : 0;
    out->deleted = e->deleted_at != 0;
    out->bbs_deleted_at = e->deleted_at;
    strlcpy(out->bbs_deleted_by, e->deleted_by, sizeof(out->bbs_deleted_by));
    out->bbs_bytes = e->bytes;
    out->bbs_path[0] = '\0';
    if (out->bbs_header)
        memcpy(out->bbs_header, &e->header, sizeof(fileheader_t));
}

// The error of mailbox.svc as bof's.
static bof_error_t
svc_error(bof_error_t otherwise)
{
    if (mailbox_last_error_is(MAILBOX_ERR_NOT_FOUND) ||
        mailbox_last_error_is(MAILBOX_ERR_NO_MAILBOX))
        return BOF_ERR_COULDNT_FIND_PRIVATE_MESSAGE;
    if (mailbox_last_error_is("invalid_body_field"))
        return BOF_ERR_INVALID_BODY_FIELD;
    if (mailbox_last_error_is(MAILBOX_ERR_LOCKED))
        return BOF_ERR_BBS_MAILBOX_LOCKED;
    return otherwise;
}

// Reads a whole file into memory, to free().
static char *
slurp(const char *path, size_t *len)
{
    struct stat st;
    char *buf;
    int fd = open(path, O_RDONLY);

    if (fd < 0)
        return NULL;
    if (fstat(fd, &st) < 0 || !S_ISREG(st.st_mode) ||
        st.st_size > (64 << 20) || !(buf = malloc(st.st_size + 1))) {
        close(fd);
        return NULL;
    }
    if (read(fd, buf, st.st_size) != st.st_size) {
        free(buf);
        close(fd);
        return NULL;
    }
    close(fd);
    buf[st.st_size] = '\0';
    *len = (size_t)st.st_size;
    return buf;
}

static bof_error_t
svc_create_private_message(void *ctx GCC_UNUSED,
                            const bof_actor_t *actor GCC_UNUSED,
                            const bof_create_private_message_t *req,
                            bof_private_message_t *out)
{
    fileheader_t fh;
    mail_entry_t e;
    char *content = NULL;
    size_t len = req->content_len;
    int ret;

    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.owner, req->bbs_owner, sizeof(fh.owner));
    strlcpy(fh.title, req->bbs_title ? req->bbs_title : "", sizeof(fh.title));
    fh.filemode = req->bbs_filemode;
    if (req->bbs_copy_of) {
        ret = mailbox_create(req->recipient, req->bbs_creator,
                             req->bbs_recipient, &fh, NULL, 0,
                             req->bbs_copy_of->bbs_mailbox,
                             req->bbs_copy_of->bbs_filename, &e);
    } else {
        if (req->bbs_file && !(content = slurp(req->bbs_file, &len)))
            return BOF_ERR_COULDNT_CREATE_PRIVATE_MESSAGE;
        ret = mailbox_create(req->recipient, req->bbs_creator,
                             req->bbs_recipient, &fh,
                             content ? content : req->content, len, NULL, NULL,
                             &e);
        free(content);
    }
    if (ret < 0)
        return svc_error(BOF_ERR_COULDNT_CREATE_PRIVATE_MESSAGE);
    from_entry(out, &e);
    if (out)
        sethomefile(out->bbs_path, req->recipient, e.header.filename);
    return BOF_OK;
}

static bof_error_t
svc_edit_private_message(void *ctx GCC_UNUSED,
                          const bof_actor_t *actor GCC_UNUSED,
                          const bof_edit_private_message_t *req)
{
    const bof_private_message_ref_t *pm = &req->private_message;
    char dir[PATHLEN], *content = NULL;
    size_t len = req->content_len;
    fileheader_t fh;
    int ret;

    if (!bof_find_mail_record(pm, dir, sizeof(dir), &fh))
        return BOF_ERR_COULDNT_FIND_PRIVATE_MESSAGE;
    if (req->bbs_title)
        strlcpy(fh.title, req->bbs_title, sizeof(fh.title));
    if (req->bbs_file && !(content = slurp(req->bbs_file, &len)))
        return BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE;
    ret = mailbox_edit(pm->bbs_mailbox, pm->bbs_filename, &fh,
                       content ? content : (req->content ? req->content : ""),
                       len, NULL);
    free(content);
    return ret < 0 ? svc_error(BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE) : BOF_OK;
}

static bof_error_t
svc_mark_private_message_as_read(void *ctx GCC_UNUSED,
                                  const bof_actor_t *actor GCC_UNUSED,
                                  const bof_private_message_ref_t *pm, int read)
{
    if (mailbox_mark_read(pm->bbs_mailbox, pm->bbs_filename, read) < 0)
        return svc_error(BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE);
    return BOF_OK;
}

static bof_error_t
svc_mark_all_private_messages_as_read(void *ctx GCC_UNUSED,
                                       const bof_actor_t *actor GCC_UNUSED,
                                       const char *mailbox)
{
    if (mailbox_mark_read(mailbox, "*", 1) < 0)
        return svc_error(BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE);
    return BOF_OK;
}

static bof_error_t
svc_set_private_message_modes(void *ctx GCC_UNUSED,
                               const bof_actor_t *actor GCC_UNUSED,
                               const bof_private_message_ref_t *pm,
                               uint16_t set, uint16_t clear,
                               struct fileheader_t *bbs_header)
{
    mail_entry_t e;

    if (mailbox_set_modes(pm->bbs_mailbox, pm->bbs_filename, set, clear, &e) < 0)
        return svc_error(BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE);
    if (bbs_header)
        *bbs_header = e.header;
    return BOF_OK;
}

static bof_error_t
svc_delete_private_message(void *ctx GCC_UNUSED, const bof_actor_t *actor,
                            const bof_private_message_ref_t *pm, int deleted)
{
    if (!deleted) {
        if (mailbox_restore(pm->bbs_mailbox, pm->bbs_filename, NULL) < 0)
            return svc_error(BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE);
        return BOF_OK;
    }
    const char *names[1] = { pm->bbs_filename };
    int n = mailbox_delete(pm->bbs_mailbox, bof_actor_name(actor), names, 1);
    if (n < 0)
        return svc_error(BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE);
    return n ? BOF_OK : BOF_ERR_COULDNT_FIND_PRIVATE_MESSAGE;
}

static bof_error_t
svc_delete_private_messages(
    void *ctx GCC_UNUSED, const bof_actor_t *actor, const char *mailbox,
    uint16_t bbs_keep_modes,
    int (*bbs_selected)(const fileheader_t *fh, int index, void *sctx),
    void (*bbs_removed)(const fileheader_t *fh, void *sctx), void *sctx,
    int *deleted)
{
    char dir[PATHLEN];
    int total, i, k = 0, n;
    fileheader_t *recs = NULL;
    const char **names = NULL;
    bof_error_t err = BOF_OK;

    sethomedir(dir, mailbox);
    if ((total = get_num_records(dir, sizeof(fileheader_t))) <= 0)
        return BOF_OK;
    recs = malloc(sizeof(*recs) * total);
    names = malloc(sizeof(*names) * total);
    if (!recs || !names ||
        (total = get_fileheaders(dir, recs, 1, total)) < 0) {
        free(recs);
        free(names);
        return BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE;
    }
    for (i = 0; i < total; i++)
        if (!(recs[i].filemode & bbs_keep_modes) &&
            bbs_selected(&recs[i], i + 1, sctx))
            names[k++] = recs[i].filename;
    if (k > 0) {
        n = mailbox_delete(mailbox, bof_actor_name(actor), names, k);
        if (n < 0) {
            err = svc_error(BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE);
        } else {
            if (deleted)
                *deleted = n;
            for (i = 0; i < total && bbs_removed; i++)
                if (!(recs[i].filemode & bbs_keep_modes) &&
                    bbs_selected(&recs[i], i + 1, sctx))
                    bbs_removed(&recs[i], sctx);
        }
    }
    free(recs);
    free(names);
    return err;
}

static bof_error_t
svc_get_private_messages(void *ctx GCC_UNUSED,
                          const bof_get_private_messages_t *req,
                          bof_private_message_t *out, int *count, int *total)
{
    mail_entry_t *es;
    int n, i;

    if (!(es = calloc(req->limit ? req->limit : 1, sizeof(*es))))
        return BOF_ERR_UNKNOWN;
    n = mailbox_list(req->bbs_mailbox, req->bbs_trash, req->unread_only,
                     req->offset, req->limit, es, total);
    if (n < 0) {
        free(es);
        return svc_error(BOF_ERR_UNKNOWN);
    }
    for (i = 0; i < n; i++) {
        from_entry(&out[i], &es[i]);
        if (!out[i].deleted)
            sethomefile(out[i].bbs_path, req->bbs_mailbox,
                        es[i].header.filename);
    }
    free(es);
    if (count)
        *count = n;
    return BOF_OK;
}

static bof_error_t
svc_get_mailbox_counts(void *ctx GCC_UNUSED, const char *mailbox, int *mails,
                        int *unread, int *trash)
{
    if (mailbox_stat(mailbox, mails, unread, NULL, trash) < 0 &&
        !mailbox_last_error_is(MAILBOX_ERR_NO_MAILBOX))
        return svc_error(BOF_ERR_UNKNOWN);
    return BOF_OK;
}

static bof_error_t
svc_get_private_message_file(void *ctx GCC_UNUSED,
                              const bof_private_message_ref_t *pm,
                              const char *path)
{
    size_t len = 0;
    char *buf = mailbox_get(pm->bbs_mailbox, pm->bbs_filename, NULL, &len);
    FILE *fp;
    int bad;

    if (!buf)
        return svc_error(BOF_ERR_UNKNOWN);
    if (!(fp = fopen(path, "w"))) {
        free(buf);
        return BOF_ERR_UNKNOWN;
    }
    bad = len && fwrite(buf, 1, len, fp) != len;
    if (fclose(fp) != 0)
        bad = 1;
    free(buf);
    return bad ? BOF_ERR_UNKNOWN : BOF_OK;
}

static bof_error_t
svc_private_message_path(void *ctx GCC_UNUSED,
                          const bof_private_message_ref_t *pm, char *path,
                          size_t sz, int *shared)
{
    char tmp[PATHLEN];
    int r;

    scratch_path(tmp, sizeof(tmp), pm->bbs_filename);
    if ((r = mailbox_get_cached(pm->bbs_mailbox, pm->bbs_filename, tmp, path,
                                sz)) < 0)
        return svc_error(BOF_ERR_UNKNOWN);
    *shared = r;
    return BOF_OK;
}

static bof_error_t
svc_rebuild_mailbox(void *ctx GCC_UNUSED, const bof_actor_t *actor GCC_UNUSED,
                     const char *mailbox)
{
    if (mailbox_render(mailbox) < 0)
        return svc_error(BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE);
    return BOF_OK;
}

// The mails go with the home: their files are written there first, as
// mailbox.svc may keep only .DIR (mail_files = false). A new account of the
// ID would not find them in mailbox.svc anyway (a mailbox is of an account,
// by its firstlogin), so a mailbox not written out is kept rather than lost.
static bof_error_t
svc_purge_mailbox(void *ctx GCC_UNUSED, const char *mailbox,
                   const char *home_dir)
{
    if (mailbox_export(mailbox, home_dir) < 0 &&
        !mailbox_last_error_is(MAILBOX_ERR_NO_MAILBOX))
        return bof_person_fail("MAILBOX_ARCHIVE_FAIL", mailbox,
                               mailbox_last_error());
    if (mailbox_drop(mailbox) < 0 &&
        !mailbox_last_error_is(MAILBOX_ERR_NO_MAILBOX))
        return bof_person_fail("MAILBOX_DROP_FAIL", mailbox,
                               mailbox_last_error());
    return BOF_OK;
}

static bof_error_t
svc_rename_mailbox(void *ctx GCC_UNUSED, const char *from, const char *to)
{
    if (mailbox_rename(from, to) < 0 &&
        !mailbox_last_error_is(MAILBOX_ERR_NO_MAILBOX))
        return bof_person_fail("MAILBOX_RENAME_FAIL", from,
                               mailbox_last_error());
    return BOF_OK;
}

static bof_error_t
svc_restore_mailbox(void *ctx GCC_UNUSED, const char *mailbox)
{
    if (mailbox_import(mailbox, 1) < 0)
        return bof_person_fail("MAILBOX_RESTORE_FAIL", mailbox,
                               mailbox_last_error());
    return BOF_OK;
}

const bof_mailbox_ops_t bof_mailbox_svc = {
    .name = "mailbox.svc",
    .create_private_message = svc_create_private_message,
    .edit_private_message = svc_edit_private_message,
    .mark_private_message_as_read = svc_mark_private_message_as_read,
    .mark_all_private_messages_as_read = svc_mark_all_private_messages_as_read,
    .set_private_message_modes = svc_set_private_message_modes,
    .delete_private_message = svc_delete_private_message,
    .delete_private_messages = svc_delete_private_messages,
    .get_private_messages = svc_get_private_messages,
    .get_mailbox_counts = svc_get_mailbox_counts,
    .get_private_message_file = svc_get_private_message_file,
    .private_message_path = svc_private_message_path,
    .rebuild_mailbox = svc_rebuild_mailbox,
    .purge_mailbox = svc_purge_mailbox,
    .rename_mailbox = svc_rename_mailbox,
    .restore_mailbox = svc_restore_mailbox,
};
