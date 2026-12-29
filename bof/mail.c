/*
 * mail.c - bof (Birds Of Feather): private messages (mails).
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 * Lemmy's private_message, kept per mailbox (see bof/include/bof.h). The
 * calls check the mail named and resolve the request, then go to the
 * backend of the mailboxes (bof_mailbox_ops_t in bof_storage.h), as posts
 * go to theirs: the files of the mailboxes (site/adapter/fs/mail.c), or mailbox.svc
 * with the files as its cache (bof/backend/mailbox.c, CONFIG_MAILBOX).
 */

#include "bof_int.h"
#include "bof_storage.h"

// The backend; NULL until set (or first used: the default one).
static const bof_mailbox_ops_t *backend;
static void *backend_ctx;

void
bof_mailbox_set(const bof_mailbox_ops_t *ops, void *ctx)
{
    backend = ops;
    backend_ctx = ops ? ctx : NULL;
}

const bof_mailbox_ops_t *
bof_mailbox_get(void **ctx)
{
    if (!backend)
        bof_mailbox_set(bof_site.mailbox ? bof_site.mailbox :
                        &bof_mailbox_svc, NULL);
    *ctx = backend_ctx;
    return backend;
}

// Calls op of the backend; bbs_storage_not_supported if it has none.
#define CALL(op, ...) ({                                                    \
    void *c_;                                                               \
    const bof_mailbox_ops_t *b_ = bof_mailbox_get(&c_);                     \
    b_->op ? b_->op(c_, __VA_ARGS__) : BOF_ERR_BBS_STORAGE_NOT_SUPPORTED; })

static int
valid_ref(const bof_private_message_ref_t *pm)
{
    return pm && pm->bbs_mailbox && *pm->bbs_mailbox &&
           is_validuserid(pm->bbs_mailbox) && pm->bbs_filename &&
           *pm->bbs_filename && !strchr(pm->bbs_filename, '/') &&
           pm->bbs_filename[0] != '.';
}

static int
valid_mailbox(const char *mailbox)
{
    return mailbox && is_validuserid(mailbox);
}

int
bof_find_mail_record(const bof_private_message_ref_t *pm, char *dir,
                     size_t dirsz, bof_post_t *fh)
{
    char d[PATHLEN];
    int fd = -1, i, n;

    bof_site.files->mailbox_path(d, pm->bbs_mailbox);
    strlcpy(dir, d, dirsz);
    if (pm->bbs_index > 0 && bof_site_read_posts(d, fh, pm->bbs_index, 1, NULL) == 1 &&
        strcmp(fh->bbs_post_file, pm->bbs_filename) == 0)
        return pm->bbs_index;
    n = bof_site_count_posts(d);
    for (i = n; i >= 1; i--) {
        if (bof_site_read_posts(d, fh, i, 1, &fd) == 1 &&
            strcmp(fh->bbs_post_file, pm->bbs_filename) == 0) {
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

bof_error_t
bof_create_private_message(const bof_actor_t *actor,
                           const bof_create_private_message_t *req,
                           bof_private_message_t *out)
{
    if (!req || !req->recipient || !is_validuserid(req->recipient))
        return BOF_ERR_COULDNT_FIND_PERSON;
    if (req->bbs_copy_of && !valid_ref(req->bbs_copy_of))
        return BOF_ERR_INVALID_BODY_FIELD;
    if (!req->bbs_copy_of && !req->bbs_file && req->content_len && !req->content)
        return BOF_ERR_INVALID_BODY_FIELD;
    // The mailbox as the account is spelled, as mailbox.svc keeps it.
    char rid[BOF_PERSON_NAME_SIZE];
    bof_create_private_message_t r = *req;
    if (searchuser(req->recipient, rid) > 0)
        r.recipient = rid;
    if (!r.bbs_owner)
        r.bbs_owner = bof_actor_name(actor);
    if (!r.bbs_creator)
        r.bbs_creator = bof_actor_name(actor);
    if (!r.bbs_recipient)
        r.bbs_recipient = r.recipient;
    if (out)
        memset(out, 0, offsetof(bof_private_message_t, bbs_header));
    return CALL(create_private_message, actor, &r, out);
}

void *
bof_bbs_mail_begin(bof_bbs_mail_t *m)
{
    m->text = NULL;
    m->len = 0;
    return m->fp = open_memstream(&m->text, &m->len);
}

void
bof_bbs_mail_abort(bof_bbs_mail_t *m)
{
    if (m->fp)
        fclose((FILE *)m->fp);
    m->fp = NULL;
    free(m->text);
    m->text = NULL;
}

bof_error_t
bof_bbs_mail_end(bof_bbs_mail_t *m, const bof_actor_t *actor,
                 bof_create_private_message_t *req, bof_private_message_t *out)
{
    FILE *fp = m->fp;
    bof_error_t err = BOF_ERR_COULDNT_CREATE_PRIVATE_MESSAGE;
    int bad;

    m->fp = NULL;
    bad = !fp || ferror(fp);
    if (fp && fclose(fp) != 0)
        bad = 1;
    if (!bad) {
        req->bbs_file = NULL;
        req->bbs_copy_of = NULL;
        req->content = m->text;
        req->content_len = m->len;
        err = bof_create_private_message(actor, req, out);
        req->content = NULL;
        req->content_len = 0;
    }
    free(m->text);
    m->text = NULL;
    return err;
}

int
bof_bbs_mail_to(bof_bbs_mail_t *m, const char *recipient, const char *owner,
                const char *title, uint16_t filemode)
{
    char userid[BOF_PERSON_NAME_SIZE];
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
bof_edit_private_message(const bof_actor_t *actor,
                         const bof_edit_private_message_t *req)
{
    if (!req || !valid_ref(&req->private_message) ||
        (!req->bbs_file && req->content_len && !req->content))
        return BOF_ERR_INVALID_BODY_FIELD;
    return CALL(edit_private_message, actor, req);
}

bof_error_t
bof_mark_private_message_as_read(const bof_actor_t *actor,
                                 const bof_private_message_ref_t *pm, int read)
{
    if (!valid_ref(pm))
        return BOF_ERR_INVALID_BODY_FIELD;
    return CALL(mark_private_message_as_read, actor, pm, read);
}

bof_error_t
bof_bbs_mark_all_private_messages_as_read(const bof_actor_t *actor,
                                          const char *mailbox)
{
    if (!valid_mailbox(mailbox))
        return BOF_ERR_INVALID_BODY_FIELD;
    return CALL(mark_all_private_messages_as_read, actor, mailbox);
}

bof_error_t
bof_bbs_set_private_message_modes(const bof_actor_t *actor,
                                  const bof_private_message_ref_t *pm,
                                  uint16_t set, uint16_t clear,
                                  bof_post_t *bbs_header)
{
    if (!valid_ref(pm))
        return BOF_ERR_INVALID_BODY_FIELD;
    return CALL(set_private_message_modes, actor, pm, set, clear, bbs_header);
}

// --------------------------------------------------------------------------
// Deleting

bof_error_t
bof_delete_private_message(const bof_actor_t *actor,
                           const bof_private_message_ref_t *pm, int deleted)
{
    if (!valid_ref(pm))
        return BOF_ERR_INVALID_BODY_FIELD;
    return CALL(delete_private_message, actor, pm, deleted);
}

bof_error_t
bof_bbs_delete_private_messages(
    const bof_actor_t *actor, const char *mailbox, uint16_t bbs_keep_modes,
    int (*bbs_selected)(const bof_post_t *fh, int index, void *ctx),
    void (*bbs_removed)(const bof_post_t *fh, void *ctx), void *ctx,
    int *deleted)
{
    if (deleted)
        *deleted = 0;
    if (!valid_mailbox(mailbox) || !bbs_selected)
        return BOF_ERR_INVALID_BODY_FIELD;
    return CALL(delete_private_messages, actor, mailbox, bbs_keep_modes,
                bbs_selected, bbs_removed, ctx, deleted);
}

// --------------------------------------------------------------------------
// Reading

bof_error_t
bof_get_private_messages(const bof_get_private_messages_t *req,
                         bof_private_message_t *out, int *count, int *total)
{
    if (count)
        *count = 0;
    if (!req || !valid_mailbox(req->bbs_mailbox) || req->limit < 0 ||
        req->offset < 0 || (req->limit && !out))
        return BOF_ERR_INVALID_BODY_FIELD;
    return CALL(get_private_messages, req, out, count, total);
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
    if (!valid_mailbox(mailbox))
        return BOF_ERR_INVALID_BODY_FIELD;
    return CALL(get_mailbox_counts, mailbox, mails, unread, trash);
}

bof_error_t
bof_bbs_get_private_message_file(const bof_private_message_ref_t *pm,
                                 const char *path)
{
    if (!valid_ref(pm) || !path)
        return BOF_ERR_INVALID_BODY_FIELD;
    return CALL(get_private_message_file, pm, path);
}

bof_error_t
bof_bbs_private_message_path(const bof_private_message_ref_t *pm, char *path,
                             size_t sz, int *shared)
{
    char dir[PATHLEN], home[PATHLEN], tmp[PATHLEN];
    void *ctx;
    const bof_mailbox_ops_t *b = bof_mailbox_get(&ctx);

    if (!valid_ref(pm) || !path)
        return BOF_ERR_INVALID_BODY_FIELD;
    *shared = 1;
    if (b->private_message_path &&
        b->private_message_path(ctx, pm, path, sz, shared) == BOF_OK)
        return BOF_OK;
    *shared = 1;
    // The file in the home, else a copy (e.g. of the trash).
    bof_site.files->mailbox_path(dir, pm->bbs_mailbox);
    if (bof_site.files->stat_post(dir, pm->bbs_filename, NULL, NULL)) {
        bof_site.files->mail_path(home, pm->bbs_mailbox, pm->bbs_filename);
        strlcpy(path, home, sz);
        return BOF_OK;
    }
    scratch_path(tmp, sizeof(tmp), pm->bbs_filename);
    bof_error_t err = bof_bbs_get_private_message_file(pm, tmp);
    if (err != BOF_OK)
        return err;
    *shared = 0;
    strlcpy(path, tmp, sz);
    return BOF_OK;
}

bof_error_t
bof_bbs_rebuild_mailbox(const bof_actor_t *actor, const char *mailbox)
{
    if (!valid_mailbox(mailbox))
        return BOF_ERR_INVALID_BODY_FIELD;
    return CALL(rebuild_mailbox, actor, mailbox);
}
