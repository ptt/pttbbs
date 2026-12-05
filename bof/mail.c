/*
 * mail.c - bof (Birds Of Feather): private messages (mails).
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 * Lemmy's private_message, kept per mailbox (see bof/include/bof.h). Two
 * backends, chosen when built: with CONFIG_MAILBOX mailbox.svc keeps the
 * mailboxes (include/mailbox.h) and writes their files as its cache; else
 * the files of the mailbox (home/<c>/<id>/.DIR, M.*) are all there is, as
 * mbbsd wrote them before. Mailboxes are read from the files either way.
 * With the files, the trash is the time capsule of the mailbox (deleted
 * mails archived as deleted posts are, see bof/files/record.c).
 */

#include "bof_int.h"
#include "mailbox.h"

static int use_svc = IS_ENABLED(CONFIG_MAILBOX);

// For tests.
void bof_mail_use_svc(int on);
void
bof_mail_use_svc(int on)
{
    use_svc = on;
}

static const char *
actor_name(const bof_actor_t *actor)
{
    return (actor && actor->name) ? actor->name : "";
}

static int
valid_ref(const bof_private_message_ref_t *pm)
{
    return pm && pm->bbs_mailbox && *pm->bbs_mailbox &&
           is_validuserid(pm->bbs_mailbox) && pm->bbs_filename &&
           *pm->bbs_filename && !strchr(pm->bbs_filename, '/') &&
           pm->bbs_filename[0] != '.';
}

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

// The record of a mail in its .DIR: at pm->bbs_index if still there, else
// by its file name. Returns its index, or 0.
static int
find_record(const bof_private_message_ref_t *pm, char *dir, size_t dirsz,
            fileheader_t *fh)
{
    char d[PATHLEN];
    int fd = -1, i, n;

    sethomedir(d, pm->bbs_mailbox);
    strlcpy(dir, d, dirsz);
    if (pm->bbs_index > 0 && get_fileheaders(d, fh, pm->bbs_index, 1) == 1 &&
        strcmp(fh->filename, pm->bbs_filename) == 0)
        return pm->bbs_index;
    n = get_num_records(d, sizeof(fileheader_t));
    for (i = n; i >= 1; i--) {
        if (get_fileheaders_keep(d, fh, i, 1, &fd) == 1 &&
            strcmp(fh->filename, pm->bbs_filename) == 0) {
            close(fd);
            return i;
        }
    }
    if (fd >= 0)
        close(fd);
    return 0;
}

// --------------------------------------------------------------------------
// Creating

static bof_error_t
files_create(const bof_create_private_message_t *req, const char *owner,
             const char *src, bof_private_message_t *out)
{
    char buf[8192];
    home_mail_t hm;
    FILE *fp, *in = NULL;
    size_t n;

    if (src && !(in = fopen(src, "r")))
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
    if (home_mail_end(&hm, owner, req->bbs_title ? req->bbs_title : "",
                      req->bbs_filemode) < 0)
        return BOF_ERR_COULDNT_CREATE_PRIVATE_MESSAGE;
    if (out) {
        out->id = 0;
        out->published = hm.fh.modified;
        out->read = (hm.fh.filemode & FILE_READ) ? 1 : 0;
        strlcpy(out->bbs_path, hm.fpath, sizeof(out->bbs_path));
        if (out->bbs_header)
            memcpy(out->bbs_header, &hm.fh, sizeof(hm.fh));
    }
    return BOF_OK;
}

bof_error_t
bof_create_private_message(const bof_actor_t *actor,
                           const bof_create_private_message_t *req,
                           bof_private_message_t *out)
{
    const char *owner, *creator, *to;
    char src[PATHLEN] = "";

    if (!req || !req->recipient || !is_validuserid(req->recipient))
        return BOF_ERR_COULDNT_FIND_PERSON;
    if (req->bbs_copy_of && !valid_ref(req->bbs_copy_of))
        return BOF_ERR_INVALID_BODY_FIELD;
    if (!req->bbs_copy_of && !req->bbs_file && req->content_len && !req->content)
        return BOF_ERR_INVALID_BODY_FIELD;
    // The mailbox as the account is spelled, as mailbox.svc keeps it.
    char rid[IDLEN + 1];
    bof_create_private_message_t r = *req;
    if (searchuser(req->recipient, rid) > 0)
        r.recipient = rid;
    req = &r;
    owner = req->bbs_owner ? req->bbs_owner : actor_name(actor);
    creator = req->bbs_creator ? req->bbs_creator : actor_name(actor);
    to = req->bbs_recipient ? req->bbs_recipient : req->recipient;
    if (out)
        memset(out, 0, offsetof(bof_private_message_t, bbs_header));

    if (!use_svc) {
        if (req->bbs_copy_of)
            sethomefile(src, req->bbs_copy_of->bbs_mailbox,
                        req->bbs_copy_of->bbs_filename);
        else if (req->bbs_file)
            strlcpy(src, req->bbs_file, sizeof(src));
        bof_error_t err = files_create(req, owner, src[0] ? src : NULL, out);
        if (err == BOF_OK && out) {
            strlcpy(out->creator, creator, sizeof(out->creator));
            strlcpy(out->recipient, to, sizeof(out->recipient));
        }
        return err;
    }

    fileheader_t fh;
    mail_entry_t e;
    char *content = NULL;
    size_t len = req->content_len;
    int ret;

    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.owner, owner, sizeof(fh.owner));
    strlcpy(fh.title, req->bbs_title ? req->bbs_title : "", sizeof(fh.title));
    fh.filemode = req->bbs_filemode;
    if (req->bbs_copy_of) {
        ret = mailbox_create(req->recipient, creator, to, &fh, NULL,
                             0, req->bbs_copy_of->bbs_mailbox,
                             req->bbs_copy_of->bbs_filename, &e);
    } else {
        if (req->bbs_file) {
            if (!(content = slurp(req->bbs_file, &len)))
                return BOF_ERR_COULDNT_CREATE_PRIVATE_MESSAGE;
        }
        ret = mailbox_create(req->recipient, creator, to, &fh,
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

void *
bof_bbs_mail_begin(bof_bbs_mail_t *m)
{
    static unsigned serial;
    FILE *fp;

    char name[32];
    snprintf(name, sizeof(name), "bof_mail.%u", serial++);
    scratch_path(m->path, sizeof(m->path), name);
    m->fp = fp = fopen(m->path, "w");
    return fp;
}

void
bof_bbs_mail_abort(bof_bbs_mail_t *m)
{
    if (m->fp)
        fclose((FILE *)m->fp);
    m->fp = NULL;
    unlink(m->path);
}

bof_error_t
bof_bbs_mail_end(bof_bbs_mail_t *m, const bof_actor_t *actor,
                 bof_create_private_message_t *req, bof_private_message_t *out)
{
    FILE *fp = m->fp;
    int bad;

    m->fp = NULL;
    bad = !fp || ferror(fp);
    if (fp && fclose(fp) != 0)
        bad = 1;
    if (bad) {
        unlink(m->path);
        return BOF_ERR_COULDNT_CREATE_PRIVATE_MESSAGE;
    }
    req->bbs_file = m->path;
    req->bbs_copy_of = NULL;
    bof_error_t err = bof_create_private_message(actor, req, out);
    unlink(m->path);
    return err;
}

int
bof_bbs_mail_to(bof_bbs_mail_t *m, const char *recipient, const char *owner,
                const char *title, uint16_t filemode)
{
    char userid[IDLEN + 1];
    bof_actor_t sys = { .name = owner };

    if (!recipient || searchuser(recipient, userid) <= 0) {
        bof_bbs_mail_abort(m);
        return -1;
    }
    bof_create_private_message_t req = {
        .recipient = userid, .bbs_title = title, .bbs_owner = owner,
        .bbs_creator = "", .bbs_filemode = filemode,
    };
    return bof_bbs_mail_end(m, &sys, &req, NULL) == BOF_OK ? 0 : -1;
}

// --------------------------------------------------------------------------
// Changing

bof_error_t
bof_edit_private_message(const bof_actor_t *actor GCC_UNUSED,
                         const bof_edit_private_message_t *req)
{
    const bof_private_message_ref_t *pm = req ? &req->private_message : NULL;
    char dir[PATHLEN], path[PATHLEN];
    fileheader_t fh;
    int idx;

    if (!valid_ref(pm) || (!req->bbs_file && req->content_len && !req->content))
        return BOF_ERR_INVALID_BODY_FIELD;
    if (!(idx = find_record(pm, dir, sizeof(dir), &fh)))
        return BOF_ERR_COULDNT_FIND_PRIVATE_MESSAGE;
    if (req->bbs_title)
        strlcpy(fh.title, req->bbs_title, sizeof(fh.title));

    if (!use_svc) {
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
        if (req->bbs_title && substitute_fileheader(dir, &fh, &fh, idx) != 0)
            return BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE;
        return BOF_OK;
    }

    char *content = NULL;
    size_t len = req->content_len;
    int ret;

    if (req->bbs_file && !(content = slurp(req->bbs_file, &len)))
        return BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE;
    ret = mailbox_edit(pm->bbs_mailbox, pm->bbs_filename, &fh,
                       content ? content : (req->content ? req->content : ""),
                       len, NULL);
    free(content);
    return ret < 0 ? svc_error(BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE) : BOF_OK;
}

static bof_error_t
files_update(const bof_private_message_ref_t *pm, uint16_t set, uint16_t clear,
             fileheader_t *out)
{
    char dir[PATHLEN];
    fileheader_t fh;
    int idx = find_record(pm, dir, sizeof(dir), &fh);

    if (!idx)
        return BOF_ERR_COULDNT_FIND_PRIVATE_MESSAGE;
    fh.filemode = (fh.filemode | set) & ~clear;
    if (substitute_fileheader(dir, &fh, &fh, idx) != 0)
        return BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE;
    if (out)
        *out = fh;
    return BOF_OK;
}

bof_error_t
bof_mark_private_message_as_read(const bof_actor_t *actor GCC_UNUSED,
                                 const bof_private_message_ref_t *pm, int read)
{
    if (!valid_ref(pm))
        return BOF_ERR_INVALID_BODY_FIELD;
    if (!use_svc)
        return files_update(pm, read ? FILE_READ : 0, read ? 0 : FILE_READ,
                            NULL);
    if (mailbox_mark_read(pm->bbs_mailbox, pm->bbs_filename, read) < 0)
        return svc_error(BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE);
    return BOF_OK;
}

bof_error_t
bof_bbs_mark_all_private_messages_as_read(const bof_actor_t *actor GCC_UNUSED,
                                          const char *mailbox)
{
    if (!mailbox || !is_validuserid(mailbox))
        return BOF_ERR_INVALID_BODY_FIELD;
    if (use_svc) {
        if (mailbox_mark_read(mailbox, "*", 1) < 0)
            return svc_error(BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE);
        return BOF_OK;
    }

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

bof_error_t
bof_bbs_set_private_message_modes(const bof_actor_t *actor GCC_UNUSED,
                                  const bof_private_message_ref_t *pm,
                                  uint16_t set, uint16_t clear,
                                  struct fileheader_t *bbs_header)
{
    mail_entry_t e;

    if (!valid_ref(pm))
        return BOF_ERR_INVALID_BODY_FIELD;
    if (!use_svc)
        return files_update(pm, set, clear, bbs_header);
    if (mailbox_set_modes(pm->bbs_mailbox, pm->bbs_filename, set, clear, &e) < 0)
        return svc_error(BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE);
    if (bbs_header)
        *bbs_header = e.header;
    return BOF_OK;
}

// --------------------------------------------------------------------------
// Deleting

bof_error_t
bof_delete_private_message(const bof_actor_t *actor,
                           const bof_private_message_ref_t *pm, int deleted)
{
    if (!valid_ref(pm))
        return BOF_ERR_INVALID_BODY_FIELD;
    if (use_svc) {
        if (!deleted) {
            if (mailbox_restore(pm->bbs_mailbox, pm->bbs_filename, NULL) < 0)
                return svc_error(BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE);
            return BOF_OK;
        }
        const char *names[1] = { pm->bbs_filename };
        int n = mailbox_delete(pm->bbs_mailbox, actor_name(actor), names, 1);
        if (n < 0)
            return svc_error(BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE);
        return n ? BOF_OK : BOF_ERR_COULDNT_FIND_PRIVATE_MESSAGE;
    }

    char dir[PATHLEN];
    fileheader_t fh;
    int idx;

    if (!deleted) {
        sethomedir(dir, pm->bbs_mailbox);
        if (!bof_files_find_archived(dir, pm->bbs_filename, &fh))
            return BOF_ERR_COULDNT_FIND_PRIVATE_MESSAGE;
        // The archive keeps no modes; a deleted mail was seen.
        switch (bof_files_restore_content(dir, &fh, FILE_READ,
                                          actor_name(actor),
                                          actor ? actor->from : NULL, NULL)) {
        case RESTORE_FILE_CONTENT_SUCCESS:
            return BOF_OK;
        case RESTORE_FILE_CONTENT_NOT_FOUND:
            return BOF_ERR_COULDNT_FIND_PRIVATE_MESSAGE;
        default:
            return BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE;
        }
    }
    if (!(idx = find_record(pm, dir, sizeof(dir), &fh)))
        return BOF_ERR_COULDNT_FIND_PRIVATE_MESSAGE;
    if (delete_fileheader(dir, &fh, idx) != 0)
        return BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE;
    // To the time capsule, the recycle bin of the files.
    bof_files_delete_content(dir, &fh, dir, NULL, 0, NULL, actor_name(actor),
                             actor ? actor->from : NULL);
    return BOF_OK;
}

typedef struct {
    int (*selected)(const fileheader_t *fh, int index, void *ctx);
    void (*removed)(const fileheader_t *fh, void *ctx);
    void *ctx;
    const char *dir;
    const bof_actor_t *actor;
} prune_ctx_t;

// Picked mails go to the time capsule before bof_files_prune() unlinks them.
static int
prune_selected(const fileheader_t *fh, int index, void *vctx)
{
    prune_ctx_t *c = vctx;
    if (!c->selected(fh, index, c->ctx))
        return 0;
    bof_files_delete_content(c->dir, fh, c->dir, NULL, 0, NULL,
                             actor_name(c->actor),
                             c->actor ? c->actor->from : NULL);
    return 1;
}

static void
prune_removed(const fileheader_t *fh, void *vctx)
{
    prune_ctx_t *c = vctx;
    if (c->removed)
        c->removed(fh, c->ctx);
}

bof_error_t
bof_bbs_delete_private_messages(
    const bof_actor_t *actor, const char *mailbox, uint16_t bbs_keep_modes,
    int (*bbs_selected)(const fileheader_t *fh, int index, void *ctx),
    void (*bbs_removed)(const fileheader_t *fh, void *ctx), void *ctx,
    int *deleted)
{
    char dir[PATHLEN];
    int n;

    if (deleted)
        *deleted = 0;
    if (!mailbox || !is_validuserid(mailbox) || !bbs_selected)
        return BOF_ERR_INVALID_BODY_FIELD;
    sethomedir(dir, mailbox);

    if (!use_svc) {
        prune_ctx_t c = { bbs_selected, bbs_removed, ctx, dir, actor };
        n = bof_files_prune(dir, bbs_keep_modes, 0, 0, prune_selected,
                            prune_removed, &c, actor_name(actor));
        if (n < 0)
            return BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE;
        if (deleted)
            *deleted = n;
        return BOF_OK;
    }

    int total = get_num_records(dir, sizeof(fileheader_t)), i, k = 0;
    fileheader_t *recs = NULL;
    const char **names = NULL;
    bof_error_t err = BOF_OK;

    if (total <= 0)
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
            bbs_selected(&recs[i], i + 1, ctx))
            names[k++] = recs[i].filename;
    if (k > 0) {
        n = mailbox_delete(mailbox, actor_name(actor), names, k);
        if (n < 0) {
            err = svc_error(BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE);
        } else {
            if (deleted)
                *deleted = n;
            for (i = 0; i < total && bbs_removed; i++)
                if (!(recs[i].filemode & bbs_keep_modes) &&
                    bbs_selected(&recs[i], i + 1, ctx))
                    bbs_removed(&recs[i], ctx);
        }
    }
    free(recs);
    free(names);
    return err;
}

// --------------------------------------------------------------------------
// Reading

// A mail of the files: no ID, and its mailbox is taken as the recipient.
static void
from_record(bof_private_message_t *out, const char *mailbox,
            const fileheader_t *fh, const char *path, int64_t deleted_at)
{
    int64_t stamp = get_fhdr_stamp_ts(fh->filename);

    memset(out->creator, 0, sizeof(out->creator));
    if (is_validuserid(fh->owner))
        strlcpy(out->creator, fh->owner, sizeof(out->creator));
    strlcpy(out->recipient, mailbox, sizeof(out->recipient));
    out->id = 0;
    out->published = stamp > 0 ? stamp : fh->modified;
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
        memcpy(out->bbs_header, fh, sizeof(*fh));
}

// The trash of the files: what the time capsule archived and is not back,
// the last deleted first, with its last revision.
static int
files_list_trash(const bof_get_private_messages_t *req,
                 bof_private_message_t *out, int *total)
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
    fileheader_storage_to_mem(ar, n);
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
                        at > 0 ? at : 1);
            count++;
        }
    }
    free(ar);
    if (total)
        *total = all;
    return count;
}

// The mailbox of the files: its .DIR.
static int
files_list(const bof_get_private_messages_t *req, bof_private_message_t *out,
           int *total)
{
    char dir[PATHLEN], path[PATHLEN];
    fileheader_t *fhs = NULL;
    int n, i, count = 0, all = 0;

    sethomedir(dir, req->bbs_mailbox);
    n = get_num_records(dir, sizeof(fileheader_t));
    if (n > 0 && !(fhs = calloc(n, sizeof(*fhs))))
        return -1;
    if (n > 0 && (n = get_fileheaders(dir, fhs, 1, n)) < 0) {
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

bof_error_t
bof_get_private_messages(const bof_get_private_messages_t *req,
                         bof_private_message_t *out, int *count, int *total)
{
    mail_entry_t *es;
    int n, i;

    if (count)
        *count = 0;
    if (!req || !req->bbs_mailbox || !is_validuserid(req->bbs_mailbox) ||
        req->limit < 0 || req->offset < 0 || (req->limit && !out))
        return BOF_ERR_INVALID_BODY_FIELD;
    if (!use_svc) {
        if (total)
            *total = 0;
        n = req->bbs_trash ? files_list_trash(req, out, total)
                           : files_list(req, out, total);
        if (n < 0)
            return BOF_ERR_UNKNOWN;
        if (count)
            *count = n;
        return BOF_OK;
    }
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

bof_error_t
bof_bbs_get_mailbox_counts(const char *mailbox, int *mails, int *unread,
                           int *trash)
{
    if (mails)
        *mails = 0;
    if (unread)
        *unread = 0;
    if (trash)
        *trash = 0;
    if (!mailbox || !is_validuserid(mailbox))
        return BOF_ERR_INVALID_BODY_FIELD;
    if (use_svc) {
        if (mailbox_stat(mailbox, mails, unread, NULL, trash) < 0 &&
            !mailbox_last_error_is(MAILBOX_ERR_NO_MAILBOX))
            return svc_error(BOF_ERR_UNKNOWN);
        return BOF_OK;
    }
    // The files: .DIR as it is (records, as the limits always counted).
    bof_get_private_messages_t req = { .bbs_mailbox = mailbox };
    if (mails) {
        char dir[PATHLEN];
        int n;
        sethomedir(dir, mailbox);
        n = get_num_records(dir, sizeof(fileheader_t));
        *mails = n > 0 ? n : 0;
    }
    req.unread_only = 1;
    if (unread && files_list(&req, NULL, unread) < 0)
        return BOF_ERR_UNKNOWN;
    req.unread_only = 0;
    if (trash && files_list_trash(&req, NULL, trash) < 0)
        return BOF_ERR_UNKNOWN;
    return BOF_OK;
}

bof_error_t
bof_bbs_get_private_message_file(const bof_private_message_ref_t *pm,
                                 const char *path)
{
    char src[PATHLEN];

    if (!valid_ref(pm) || !path)
        return BOF_ERR_INVALID_BODY_FIELD;
    if (!use_svc) {
        char rev[PATHLEN];
        int maxrev;

        sethomefile(src, pm->bbs_mailbox, pm->bbs_filename);
        // Of the trash: its last revision in the time capsule.
        if (!dashf(src) &&
            (maxrev = timecapsule_get_max_revision_number(src)) > 0 &&
            timecapsule_get_by_revision(src, maxrev, rev, sizeof(rev)))
            strlcpy(src, rev, sizeof(src));
        return Copy(src, path) == 0 ? BOF_OK
                                    : BOF_ERR_COULDNT_FIND_PRIVATE_MESSAGE;
    }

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

bof_error_t
bof_bbs_private_message_path(const bof_private_message_ref_t *pm, char *path,
                             size_t sz, int *shared)
{
    char home[PATHLEN], tmp[PATHLEN];

    if (!valid_ref(pm) || !path)
        return BOF_ERR_INVALID_BODY_FIELD;
    *shared = 1;
    scratch_path(tmp, sizeof(tmp), pm->bbs_filename);
    if (use_svc) {
        int r = mailbox_get_cached(pm->bbs_mailbox, pm->bbs_filename, tmp,
                                   path, sz);
        if (r >= 0) {
            *shared = r;
            return BOF_OK;
        }
    }
    // Without mailbox.svc (or an older one): the file in the home, else a
    // copy (e.g. of the trash).
    sethomefile(home, pm->bbs_mailbox, pm->bbs_filename);
    if (dashf(home)) {
        strlcpy(path, home, sz);
        return BOF_OK;
    }
    bof_error_t err = bof_bbs_get_private_message_file(pm, tmp);
    if (err != BOF_OK)
        return err;
    *shared = 0;
    strlcpy(path, tmp, sz);
    return BOF_OK;
}

bof_error_t
bof_bbs_rebuild_mailbox(const bof_actor_t *actor GCC_UNUSED,
                        const char *mailbox)
{
    char home[PATHLEN], cmd[PATHLEN * 2];

    if (!mailbox || !is_validuserid(mailbox))
        return BOF_ERR_INVALID_BODY_FIELD;
    if (use_svc)
        return mailbox_render(mailbox) < 0
                   ? svc_error(BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE)
                   : BOF_OK;
    sethomepath(home, mailbox);
    snprintf(cmd, sizeof(cmd), "bin/buildir '%s' > /dev/null", home);
    return system(cmd) == 0 ? BOF_OK : BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE;
}
