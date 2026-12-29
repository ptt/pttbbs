/*
 * mail.c - mails of persons. See shim.h.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "shim_int.h"

// The rules of mbbsd's HasSendMailUserPerm().
static int
may_send_mail(const bof_person_t *p)
{
    if ((p->bbs_perms & (PERM_BASIC | PERM_ACCEPTED)) !=
        (PERM_BASIC | PERM_ACCEPTED))
        return 0;
    if (IS_ENABLED(CONFIG_VIOLATELAW_NOMAIL) &&
        (p->bbs_perms & PERM_VIOLATELAW))
        return 0;
    return (time(NULL) - p->published) / 86400 >= MAIL_MIN_ACCOUNT_DAYS;
}

static int
takes_mail_of(const bof_person_t *to, const char *sender)
{
    char reject[PATHLEN], friends[PATHLEN];

    if (!(to->bbs_perms & PERM_READMAIL))
        return 0;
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
    char *text, *stored;

    if (bof_bbs_format_post_header(head, sizeof(head), p->name,
                                   p->display_name, NULL, title,
                                   time(NULL)) < 0 ||
        bof_bbs_format_post_origin(origin, sizeof(origin), from) < 0)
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
    if (!may_send_mail(&x.person))
        return BOF_ERR_BBS_NOT_ALLOWED;
    if (bof_get_person(recipient, &to) != BOF_OK)
        return BOF_ERR_COULDNT_FIND_PERSON;
    if (!takes_mail_of(&to, x.person.name))
        return BOF_ERR_BBS_NOT_ALLOWED;
    // Checked and counted in one call: no other mail of the web in between.
    const int to_self = strcasecmp(x.person.name, to.name) == 0;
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

    out->id = pm.id;
    out->published = pm.published;
    strlcpy(out->file, fh.bbs_post_file, sizeof(out->file));
    strlcpy(out->creator, pm.creator, sizeof(out->creator));
    strlcpy(out->owner, fh.creator_name, sizeof(out->owner));
    strlcpy(out->title, fh.name, sizeof(out->title));

    // The mail is sent, whatever becomes of the copy.
    if (*copy_title && !to_self) {
        bof_private_message_ref_t orig = { .bbs_mailbox = to.name,
                                           .bbs_filename = fh.bbs_post_file };
        bof_create_private_message_t copy = {
            .recipient = x.person.name, .bbs_copy_of = &orig,
            .bbs_title = copy_title, .bbs_owner = x.person.name,
            .bbs_creator = x.person.name, .bbs_recipient = to.name,
            .bbs_filemode = BOF_PRIVATE_MESSAGE_FLAG_READ,
        };
        out->copied = bof_create_private_message(&x.actor, &copy, NULL) == BOF_OK;
    }
    return BOF_OK;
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
