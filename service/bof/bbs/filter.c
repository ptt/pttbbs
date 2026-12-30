/*
 * filter.c - asks content.svc about what is to be sent. It reads the file as
 * mbbsd's editor saves it, so a mail is drafted in the home of its sender
 * first. Only shim_filter() waits for it, and needs no lock. See shim.h.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "shim_int.h"

// Clients of bof.svc wait 30 seconds, for the sending too.
#define FILTER_TIMEOUT_MS (15000)

int
shim_filter_enabled(void)
{
#if defined(CONFIG_CONTENT_SVC) && CONFIG_CONTENT_SVC + 0
    return 1;
#else
    return 0;
#endif
}

int
shim_draft_mail(const char *user, const char *from, const char *recipient,
                const char *title, const char *body, int multi, int recipients,
                shim_draft_t *out)
{
    shim_ctx_t x;
    char *stored;
    size_t len;
    int err, fd, ok;

    memset(out, 0, sizeof(*out));
    if ((err = shim_enter_site(&x, user, from)) != BOF_OK)
        return err;
    strlcpy(out->sender, x.person.name, sizeof(out->sender));
    strlcpy(out->recipient, recipient, sizeof(out->recipient));
    utf8_to_big5_n(title, strlen(title), out->title, sizeof(out->title));
    out->recipients = recipients;
    out->flags = (multi ? CONTENT_F_MULTI : 0) |
        (x.person.bbs_perms & CONTENT_ADMIN_PERMS ? CONTENT_F_ADMIN : 0) |
        (x.person.bbs_perms & PERM_BM ? CONTENT_F_PERM_BM : 0) |
        (x.person.bbs_numlogindays < NEW_ACCOUNT_LOGINDAYS ? CONTENT_F_NEW : 0);

    if (!(stored = shim_mail_text(&x.person, from, title, body)))
        return BOF_ERR_COULDNT_CREATE_PRIVATE_MESSAGE;
    sethomefile(out->path, x.person.name, "draft.XXXXXX");
    if ((fd = mkstemp(out->path)) < 0) {
        out->path[0] = '\0';
        free(stored);
        return BOF_ERR_COULDNT_CREATE_PRIVATE_MESSAGE;
    }
    len = strlen(stored);
    ok = write(fd, stored, len) == (ssize_t)len;
    close(fd);
    free(stored);
    if (ok)
        return BOF_OK;
    unlink(out->path);
    out->path[0] = '\0';
    return BOF_ERR_COULDNT_CREATE_PRIVATE_MESSAGE;
}

void
shim_filter(const shim_draft_t *d, const char *from, content_verdict_t *v)
{
    content_filter(CONTENT_KIND_MAIL, d->sender, from, NULL, d->recipient,
                   d->flags, d->recipients, d->path, d->title, NULL, 0,
                   FILTER_TIMEOUT_MS, v);
}

// As post_policelog_spam() of mbbsd.
static void
report_draft(const shim_draft_t *d, const char *from, const char *reporter)
{
    char title[128], file[BOF_POST_FILE_MAX];
    const off_t size = dashs(d->path);
    char *raw = NULL, *text = NULL;
    FILE *fp = fopen(d->path, "r");
    shim_ctx_t x;
    size_t n, max, head;

    if (!fp || size < 0)
        goto done;
    max = (size_t)size * 3 + 512;
    if (!(raw = malloc((size_t)size + 1)) || !(text = malloc(max)))
        goto done;
    n = fread(raw, 1, (size_t)size, fp);
    raw[n] = '\0';
    snprintf(title, sizeof(title), "[報告] %s:偵測到不當發言", d->sender);
    head = (size_t)snprintf(text, max,
                            "%s 偵測到 %s 試圖於郵件發表不當言論，\n"
                            "原文如下 (不予發出):\n\n",
                            *reporter ? reporter : "系統", d->sender);
    big5_sgr66_to_utf8_n(raw, n, text + head, max - head);
    if (shim_enter_any(&x, d->sender, from, BN_POLICELOG) == BOF_OK)
        shim_system_post(&x, "[系統]", 0, title, text, file, sizeof(file));
done:
    if (fp)
        fclose(fp);
    free(raw);
    free(text);
}

void
shim_end_draft(const shim_draft_t *d, const char *from,
               const content_verdict_t *v, shim_verdict_t *out)
{
    char reporter[sizeof(v->reporter) * 2];

    memset(out, 0, sizeof(*out));
    out->deny = v->deny;
    out->ban = v->deny && v->penalty == CONTENT_PENALTY_BAN;
    big5_sgr66_to_utf8_n(v->reason, strlen(v->reason), out->reason,
                         sizeof(out->reason));
    big5_sgr66_to_utf8_n(v->details, strlen(v->details), out->details,
                         sizeof(out->details));
    if (v->deny && v->report) {
        big5_sgr66_to_utf8_n(v->reporter, strlen(v->reporter), reporter,
                             sizeof(reporter));
        report_draft(d, from, reporter);
    }
    unlink(d->path);
}
