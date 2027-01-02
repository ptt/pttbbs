/*
 * mail.c - mails of persons. See shim.h.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "shim_int.h"
#include "activity.h"
#include "geoip_svc.h"

static int
takes_mail_of(const bof_person_t *to, const char *sender)
{
    char reject[PATHLEN], friends[PATHLEN];

    sethomefile(reject, to->name, FN_REJECT);
    sethomefile(friends, to->name, FN_OVERRIDES);
    return !userlist_has(reject, sender) || userlist_has(friends, sender);
}

// As in mbbsd, mails are free while stat.svc does not answer (-1).
static int
has_free_mails(const bof_person_t *p)
{
    return mail_quota_exempt(p->name, p->bbs_perms) ||
        StatGetUserDailyMail(p->name) <
        mail_daily_free_limit(p->bbs_numlogindays);
}

// The text of a mail as mbbsd's editor writes it: who sent it and when, the
// notice about new accounts, and where from. In the encoding of the files,
// to free().
static char *
mail_text(const bof_person_t *p, const char *from, const char *title,
          const char *body)
{
    char head[WRAPMARGIN * 3 + 4], origin[WRAPMARGIN], notice[4096] = "";
    char where[STRLEN * 2];
    char *text, *stored;

    if (bof_bbs_format_post_header(head, sizeof(head), p->name,
                                   p->display_name, NULL, title,
                                   time(NULL)) < 0 ||
        bof_bbs_format_post_origin(origin, sizeof(origin),
                                   geoip_svc_from(where, sizeof(where), from)) < 0)
        return NULL;
    if (p->bbs_numlogindays < NEW_ACCOUNT_LOGINDAYS) {
        FILE *fp = fopen(FN_MAIL_NEWUSER_NOTICE, "r");
        if (fp) {
            char raw[sizeof(notice) / 3];
            size_t n = fread(raw, 1, sizeof(raw) - 1, fp);
            raw[n] = '\0';
            fclose(fp);
            big5_sgr66_to_utf8_n(raw, n, notice, sizeof(notice));
        }
    }
    if (asprintf(&text, "%s\n%s%s\n\n--\n%s\n", head, notice, body,
                 origin) < 0)
        return NULL;
    // A client may not make lines that show as comments.
    char *w = text;
    for (const char *r = text; *r; r++)
        if (*r != COMMENT_LINE_MARK)
            *w++ = *r;
    *w = '\0';
    if ((stored = malloc(strlen(text) + 1)))
        UTF8_TO_STORAGE(text, stored, strlen(text) + 1);
    free(text);
    return stored;
}

static void
tell(const bof_private_message_t *pm, shim_mail_t *out)
{
    out->id = pm->id;
    out->published = pm->published;
    strlcpy(out->file, pm->bbs_header->bbs_post_file, sizeof(out->file));
    strlcpy(out->creator, pm->creator, sizeof(out->creator));
    strlcpy(out->owner, pm->bbs_header->creator_name, sizeof(out->owner));
    strlcpy(out->title, pm->bbs_header->name, sizeof(out->title));
}

static int
copy_to_sender(shim_ctx_t *x, const char *title, const char *mailbox,
               const char *file, const char *recipient, shim_mail_t *out)
{
    bof_post_t fh = { 0 };
    bof_private_message_t pm = { .bbs_header = &fh };
    const bof_private_message_ref_t of = { .bbs_mailbox = mailbox,
                                           .bbs_filename = file };
    const bof_create_private_message_t req = {
        .recipient = x->person.name, .bbs_copy_of = &of, .bbs_title = title,
        .bbs_owner = x->person.name, .bbs_creator = x->person.name,
        .bbs_recipient = recipient,
        .bbs_filemode = BOF_PRIVATE_MESSAGE_FLAG_READ,
    };
    int err = bof_create_private_message(&x->actor, &req, &pm);

    memset(out, 0, sizeof(*out));
    if (err == BOF_OK)
        tell(&pm, out);
    return err;
}

static int
mailbox_full(const bof_person_t *p)
{
    bof_bbs_account_t a;
    const int limit = mail_max_keep(p->bbs_perms, 0);
    int mails = 0;

    if ((p->bbs_perms & PERM_ADMIN) || limit <= 0)
        return 0;
    bof_bbs_get_mailbox_counts(p->name, &mails, NULL, NULL);
    if (mails <= limit * MAILBOX_RECV_FACTOR)
        return 0;
    // What they bought takes a call of person.svc: only if it matters.
    return bof_site_get_account(p->id, &a) != 0 ||
        mails > mail_max_keep(p->bbs_perms, (uint32_t)a.bbs_exmailbox) *
            MAILBOX_RECV_FACTOR;
}

int
shim_send_mail(const char *user, const char *from, const char *recipient,
               const char *title, const char *copy_title, const char *body,
               shim_mail_t *out)
{
    bof_person_t to;
    bof_post_t fh = { 0 };
    bof_private_message_t pm = { .bbs_header = &fh };
    char *stored;
    shim_ctx_t x;
    int err;

    memset(out, 0, sizeof(*out));
    if ((err = shim_enter_site(&x, user, from)) != BOF_OK)
        return err;
    // Whether they may at all, before telling who is there.
    bof_target_t target = { 0 };
    if ((err = bof_can(&x.actor, BOF_CAN_CREATE_PRIVATE_MESSAGE, &target,
                       NULL)) != BOF_OK)
        return err;
    if (bof_get_person(recipient, &to) != BOF_OK)
        return BOF_ERR_COULDNT_FIND_PERSON;
    target.person = &to;
    if ((err = bof_can(&x.actor, BOF_CAN_CREATE_PRIVATE_MESSAGE, &target,
                       NULL)) != BOF_OK)
        return err;
    if (!takes_mail_of(&to, x.person.name))
        return BOF_ERR_BBS_RECIPIENT_REJECTED;
    const int to_self = strcasecmp(x.person.name, to.name) == 0;
    if (!to_self && mailbox_full(&to))
        return BOF_ERR_BBS_MAILBOX_FULL;
    // Checked and counted in one call: no other mail of the web in between.
    if (!to_self && !has_free_mails(&x.person))
        return BOF_ERR_BBS_MAIL_QUOTA_EXCEEDED;

    if (!(stored = mail_text(&x.person, from, title, body)))
        return BOF_ERR_COULDNT_CREATE_PRIVATE_MESSAGE;
    bof_create_private_message_t req = {
        .recipient = to.name, .content = stored, .content_len = strlen(stored),
        .bbs_title = title, .bbs_owner = x.person.name,
        .bbs_creator = x.person.name, .bbs_recipient = to.name,
    };
    err = bof_create_private_message(&x.actor, &req, &pm);
    free(stored);
    if (err != BOF_OK)
        return err;
    if (!to_self)
        StatAddUserDailyMail(x.person.name, 1);
    site_notify_person(to.name, SITE_NOTICE_NEW_MAIL);

    tell(&pm, out);

    // The mail is sent, whatever becomes of the copy.
    if (*copy_title && !to_self) {
        shim_mail_t copy;
        out->copied = copy_to_sender(&x, copy_title, to.name, fh.bbs_post_file,
                                     to.name, &copy) == BOF_OK;
    }
    return BOF_OK;
}

int
shim_mail_recipient(const char *user, const char *recipient, char *name,
                    size_t sz)
{
    shim_ctx_t x;
    bof_person_t to;
    const bof_target_t target = { .person = &to };
    int err;

    if ((err = shim_enter_site(&x, user, "")) != BOF_OK)
        return err;
    if (bof_get_person(recipient, &to) != BOF_OK)
        return BOF_ERR_COULDNT_FIND_PERSON;
    strlcpy(name, to.name, sz);
    if ((err = bof_can(&x.actor, BOF_CAN_CREATE_GROUP_PRIVATE_MESSAGE, &target,
                       NULL)) != BOF_OK)
        return err;
    if (!takes_mail_of(&to, x.person.name))
        return BOF_ERR_BBS_RECIPIENT_REJECTED;
    return to.id != x.person.id && mailbox_full(&to) ?
        BOF_ERR_BBS_MAILBOX_FULL : BOF_OK;
}

int
shim_mail_quota(const char *user, int n, shim_mail_quota_t *out)
{
    bof_person_t p;
    int err = bof_get_person(user, &p), sent;

    memset(out, 0, sizeof(*out));
    if (err != BOF_OK)
        return err;
    if ((out->exempt = mail_quota_exempt(p.name, p.bbs_perms)))
        return BOF_OK;
    sent = StatGetUserDailyMail(p.name);
    out->free = MAX(mail_daily_free_limit(p.bbs_numlogindays) - MAX(sent, 0), 0);
    out->fee = mail_extra_cost();
    if (n > out->free && person_svc_money((uint32_t)p.id, &out->money) < 0)
        return BOF_ERR_BBS_PERSON_UNAVAILABLE;
    return BOF_OK;
}

int
shim_count_mails(const char *user, int n)
{
    StatAddUserDailyMail(user, n);
    return BOF_OK;
}

int
shim_deliver_mail(const char *user, const char *from, const char *recipient,
                  const char *title, const char *body, int raw,
                  const char *same_mailbox, const char *same_file,
                  shim_mail_t *out)
{
    bof_post_t fh = { 0 };
    bof_private_message_t pm = { .bbs_header = &fh };
    const bof_private_message_ref_t same = { .bbs_mailbox = same_mailbox,
                                             .bbs_filename = same_file };
    char *stored = NULL;
    shim_ctx_t x;
    int err;

    memset(out, 0, sizeof(*out));
    if ((err = shim_enter_site(&x, user, from)) != BOF_OK)
        return err;
    bof_create_private_message_t req = {
        .recipient = recipient, .bbs_title = title,
        .bbs_owner = x.person.name, .bbs_creator = x.person.name,
        .bbs_recipient = recipient,
        .bbs_filemode = BOF_PRIVATE_MESSAGE_FLAG_BBS_MULTI,
    };
    if (*same_file) {
        req.bbs_copy_of = &same;
    } else {
        if (!raw)
            stored = mail_text(&x.person, from, title, body);
        else if ((stored = malloc(strlen(body) + 1)))
            UTF8_TO_STORAGE(body, stored, strlen(body) + 1);
        if (!stored)
            return BOF_ERR_COULDNT_CREATE_PRIVATE_MESSAGE;
        req.content = stored;
        req.content_len = strlen(stored);
    }
    err = bof_create_private_message(&x.actor, &req, &pm);
    free(stored);
    if (err != BOF_OK)
        return err;
    site_notify_person(recipient, SITE_NOTICE_NEW_MAIL);
    tell(&pm, out);
    return BOF_OK;
}

int
shim_copy_mail(const char *user, const char *from, const char *title,
               const char *mailbox, const char *file, shim_mail_t *out)
{
    shim_ctx_t x;
    int err = shim_enter_site(&x, user, from);

    return err != BOF_OK ? err :
        copy_to_sender(&x, title, mailbox, file, mailbox, out);
}

static void
log_forward(const char *sender, const char *recipient, const char *address,
            const char *what)
{
    LOG_IF(LOG_CONF_INTERNETMAIL,
           log_filef("log/internet_mail.log", "[bof.svc] %s -> (%s) %s: %s\n",
                     sender, recipient, address, what));
}

int
shim_find_forward(const char *user, const char *recipient, const char *file,
                  shim_forward_t *out)
{
    char path[PATHLEN], mail[PATHLEN];
    bof_person_t p, to;
    const bof_private_message_ref_t ref = { .bbs_mailbox = to.name,
                                            .bbs_filename = file };
    int err, shared = 1;
    FILE *fp;

    memset(out, 0, sizeof(*out));
    if ((err = bof_get_person(recipient, &to)) != BOF_OK)
        return err;
    sethomefile(path, to.name, FN_FORWARD);
    if (!(fp = fopen(path, "r")))
        return BOF_OK;
    if (fscanf(fp, "%63s", out->address) != 1)
        out->address[0] = '\0';
    fclose(fp);
    // As mail_auto_forward() of mbbsd: not to this BBS again.
    if (!strchr(out->address, '@') ||
        strcasestr(out->address, "." BBSUSER "@" MYHOSTNAME)) {
        unlink(path);
        log_forward(user, to.name, out->address, "removed the bad address");
        out->address[0] = '\0';
        return BOF_OK;
    }
    if ((err = bof_get_person(user, &p)) != BOF_OK ||
        (err = bof_bbs_private_message_path(&ref, mail, sizeof(mail),
                                            &shared)) != BOF_OK) {
        out->address[0] = '\0';
        return err;
    }
    strlcpy(out->path, mail, sizeof(out->path));
    out->temporary = !shared;
    strlcpy(out->sender, p.name, sizeof(out->sender));
    strlcpy(out->recipient, to.name, sizeof(out->recipient));
    out->published = p.published;
    out->exempt = !!(p.bbs_perms & ACTIVITY_EXEMPT_PERMS);
    return BOF_OK;
}

void
shim_forward(const shim_forward_t *f, const char *from, const char *file,
             const char *title)
{
    char subject[BOF_POST_NAME_SIZE + 32];

    if (activity_forward(f->sender, (int32_t)f->published, from, 0, f->exempt,
                         0, file, strcasecmp(f->sender, f->recipient) == 0 ?
                         ACTIVITY_FWD_OWN : ACTIVITY_FWD_OTHER, f->address,
                         f->recipient, dasht(f->path), NULL, 0)) {
        log_forward(f->sender, f->recipient, f->address, "denied by activity");
    } else {
        snprintf(subject, sizeof(subject), "[自動轉寄] %s", title);
        utf8_safe_trim(subject);
        mail_internet(f->path, subject, f->address, f->recipient);
        log_forward(f->sender, f->recipient, f->address, "forwarded");
    }
    if (f->temporary)
        unlink(f->path);
}

int
shim_change_mail(const char *user, const char *from, const char *file, int what,
                 int on)
{
    shim_ctx_t x;
    int err;

    if ((err = shim_enter_site(&x, user, from)) != BOF_OK)
        return err;
    bof_private_message_ref_t ref = { .bbs_mailbox = x.person.name,
                                      .bbs_filename = file };
    switch (what) {
    case SHIM_MAIL_READ:
        return bof_mark_private_message_as_read(&x.actor, &ref, on);
    case SHIM_MAIL_DELETED:
        return bof_delete_private_message(&x.actor, &ref, on);
    case SHIM_MAIL_ALL_READ:
        return bof_bbs_mark_all_private_messages_as_read(&x.actor,
                                                         x.person.name);
    }
    return BOF_ERR_INVALID_BODY_FIELD;
}
