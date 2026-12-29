/*
 * mailbox.c - the client of mailbox.svc (bof/service/mailbox/README.md): one
 * command per connection, as messages of svcmsg.h. See bof/include/mailbox_svc.h.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "client_int.h"
#include "mailbox_svc.h"
#include "svcmsg.h"

#define MAILBOX_TIMEOUT_MS       (5000)
#define MAILBOX_SLOW_TIMEOUT_MS  (120000)  /* a whole mailbox */
#define MAILBOX_MAX_CONTENT      (64 << 20)

#define UNAVAILABLE "bbs_mailbox_unavailable"

static const char *last_error = svc_nothing;  // "<name> [detail]", only read right after the failed call
static const char *box_socket = BBSHOME "/run/mailbox.svc.sock";

void
mailbox_set_socket(const char *path)
{
    box_socket = path ? path : BBSHOME "/run/mailbox.svc.sock";
}

const char *
mailbox_last_error(void)
{
    return last_error;
}

int
mailbox_last_error_is(const char *code)
{
    size_t n = strlen(code);
    return strncmp(last_error, code, n) == 0 &&
           (last_error[n] == '\0' || last_error[n] == ' ');
}

static int
fail(const char *error, const char *detail)
{
    char buf[SVC_KEPT_SIZE];

    snprintf(buf, sizeof(buf), "%s%s%s", error,
             *detail ? " " : "", detail);
    svc_keep(&last_error, buf);
    return -1;
}

// --------------------------------------------------------------------------
// IPC

// Sends a command with the fields of m (freed). The reply goes to reply (to
// free). Returns 0, or -1 with the reason in last_error.
static int
ask(const char *cmd, svcmsg_t *m, svcmsg_t *reply, int timeout_ms)
{
    char head[16];

    if (svcmsg_call(box_socket, cmd, m, head, sizeof(head), reply,
                    timeout_ms) < 0)
        return fail(UNAVAILABLE, "no reply from mailbox.svc");
    if (strcmp(head, "OK") != 0) {
        const char *e = svcmsg_get(reply, "error", NULL);
        const char *why = svcmsg_get(reply, "message", NULL);
        fail(e && *e ? e : UNAVAILABLE, why ? why : "");
        svcmsg_free(reply);
        return -1;
    }
    svc_keep(&last_error, "");
    return 0;
}

// Sends a command; the count it replies with, or -1.
static int
ask_count(const char *cmd, svcmsg_t *m, int timeout_ms)
{
    svcmsg_t r;

    if (ask(cmd, m, &r, timeout_ms) < 0)
        return -1;
    int n = (int)svcmsg_get_int(&r, "count", 0);
    svcmsg_free(&r);
    return n;
}

static void
add_str(svcmsg_t *m, const char *key, const char *value)
{
    svcmsg_add_str(m, key, value ? value : "");
}

static svcmsg_t
of_mailbox(const char *mailbox)
{
    svcmsg_t m = { 0 };
    add_str(&m, "bbs_mailbox", mailbox);
    return m;
}

static svcmsg_t
of_mail(const char *mailbox, const char *filename)
{
    svcmsg_t m = of_mailbox(mailbox);
    add_str(&m, "bbs_mail_file", filename);
    return m;
}

// The mail at *pos, a field "id" and those after it, into out, its texts in
// the memory encoding. *pos moves to the next mail. Returns 0 if none is left.
static int
next_mail(const svcmsg_t *r, size_t *pos, mail_entry_t *out)
{
    const char *key, *v;
    size_t at = *pos;
    int found = 0;

    memset(out, 0, sizeof(*out));
    for (; (v = svcmsg_next(r, &at, &key, NULL)); *pos = at) {
        if (strcmp(key, "id") == 0) {
            if (found++)
                break;
            out->id = strtoull(v, NULL, 10);
        } else if (!found)
            continue;
        else if (strcmp(key, "bbs_mail_file") == 0)
            strlcpy(out->header.bbs_post_file, v,
                    sizeof(out->header.bbs_post_file));
        else if (strcmp(key, "name") == 0)
            strlcpy(out->header.name, v, sizeof(out->header.name));
        else if (strcmp(key, "bbs_owner") == 0)
            strlcpy(out->header.creator_name, v,
                    sizeof(out->header.creator_name));
        else if (strcmp(key, "bbs_date") == 0)
            strlcpy(out->header.bbs_date, v, sizeof(out->header.bbs_date));
        else if (strcmp(key, "creator_name") == 0)
            strlcpy(out->creator, v, sizeof(out->creator));
        else if (strcmp(key, "recipient_name") == 0)
            strlcpy(out->recipient, v, sizeof(out->recipient));
        else if (strcmp(key, "bbs_deleted_by") == 0)
            strlcpy(out->deleted_by, v, sizeof(out->deleted_by));
        else if (strcmp(key, "published_at") == 0)
            out->published = strtoll(v, NULL, 10);
        else if (strcmp(key, "updated_at") == 0)
            out->updated = strtoll(v, NULL, 10);
        else if (strcmp(key, "deleted_at") == 0)
            out->deleted_at = strtoll(v, NULL, 10);
        else if (strcmp(key, "bbs_modes") == 0)
            out->header.bbs_modes = strtoul(v, NULL, 10);
        else if (strcmp(key, "bbs_money") == 0)
            out->header.bbs_money = (int)strtoul(v, NULL, 10);
        else if (strcmp(key, "bbs_bytes") == 0)
            out->bytes = strtoull(v, NULL, 10);
    }
    out->header.updated_at = out->updated > out->published ? out->updated
                                                           : out->published;
    return found > 0;
}

// The mail in r (not freed) into out (or NULL).
static int
take_mail(const svcmsg_t *r, mail_entry_t *out)
{
    mail_entry_t e;
    size_t pos = 0;

    if (!next_mail(r, &pos, out ? out : &e))
        return fail(UNAVAILABLE, "bad reply");
    return 0;
}

static int
ask_mail(const char *cmd, svcmsg_t *m, mail_entry_t *out)
{
    svcmsg_t r;

    if (ask(cmd, m, &r, MAILBOX_TIMEOUT_MS) < 0)
        return -1;
    int ret = take_mail(&r, out);
    svcmsg_free(&r);
    return ret;
}

static void
add_header(svcmsg_t *m, const bof_post_t *h)
{
    svcmsg_add_int(m, "bbs_modes", (uint16_t)h->bbs_modes);
    svcmsg_add_int(m, "bbs_money", (uint32_t)h->bbs_money);
    svcmsg_add_str(m, "bbs_owner", h->creator_name);
    svcmsg_add_str(m, "name", h->name);
}

// Adds a content of the storage encoding. Returns 0, or -1 (m freed).
static int
add_content(svcmsg_t *m, const void *content, size_t len)
{
    char *body = malloc(len * 4 + 1);

    if (!body) {
        svcmsg_free(m);
        return fail(UNAVAILABLE, "out of memory");
    }
    STORAGE_TO_SERVICE_N(content, len, body, len * 4 + 1);
    svcmsg_add_str(m, "content", body);
    free(body);
    return 0;
}

// --------------------------------------------------------------------------
// Calls

int
mailbox_create(const char *mailbox, const char *creator,
               const char *recipient, const bof_post_t *header,
               const void *content, size_t len, const char *copy_mailbox,
               const char *copy_file, mail_entry_t *out)
{
    if (!header || len > MAILBOX_MAX_CONTENT)
        return fail("invalid_body_field", "");

    svcmsg_t m = of_mailbox(mailbox);
    add_str(&m, "creator_name", creator);
    add_str(&m, "recipient_name", recipient);
    add_header(&m, header);
    if (copy_mailbox || copy_file) {
        add_str(&m, "bbs_copy_mailbox", copy_mailbox);
        add_str(&m, "bbs_copy_mail_file", copy_file);
    } else if (add_content(&m, content ? content : "", content ? len : 0) < 0)
        return -1;
    return ask_mail("CREATE_PRIVATE_MESSAGE", &m, out);
}

int
mailbox_edit(const char *mailbox, const char *filename,
             const bof_post_t *header, const void *content, size_t len,
             mail_entry_t *out)
{
    if (!header || len > MAILBOX_MAX_CONTENT)
        return fail("invalid_body_field", "");

    svcmsg_t m = of_mail(mailbox, filename);
    add_header(&m, header);
    if (content && add_content(&m, content, len) < 0)
        return -1;
    return ask_mail("EDIT_PRIVATE_MESSAGE", &m, out);
}

int
mailbox_mark_read(const char *mailbox, const char *filename, int read)
{
    svcmsg_t m = of_mail(mailbox, filename);
    svcmsg_add_int(&m, "read", read ? 1 : 0);
    return ask_count("MARK_PRIVATE_MESSAGE_AS_READ", &m, MAILBOX_TIMEOUT_MS);
}

int
mailbox_set_modes(const char *mailbox, const char *filename, uint16_t set,
                  uint16_t clear, mail_entry_t *out)
{
    svcmsg_t m = of_mail(mailbox, filename);
    svcmsg_add_int(&m, "set", set);
    svcmsg_add_int(&m, "clear", clear);
    return ask_mail("BBS_SET_MAIL_MODES", &m, out);
}

int
mailbox_delete(const char *mailbox, const char *by,
               const char *const *filenames, int n)
{
    if (n <= 0)
        return 0;
    svcmsg_t m = of_mailbox(mailbox);
    add_str(&m, "bbs_deleted_by", by);
    for (int i = 0; i < n; i++)
        add_str(&m, "bbs_mail_file", filenames[i]);
    return ask_count("DELETE_PRIVATE_MESSAGE", &m, MAILBOX_TIMEOUT_MS);
}

int
mailbox_restore(const char *mailbox, const char *filename, mail_entry_t *out)
{
    svcmsg_t m = of_mail(mailbox, filename);
    return ask_mail("BBS_RESTORE_PRIVATE_MESSAGE", &m, out);
}

int
mailbox_list(const char *mailbox, int trash, int unread_only, int offset,
             int limit, mail_entry_t *out, int *total)
{
    mail_entry_t e;
    svcmsg_t r, m = of_mailbox(mailbox);
    size_t pos = 0;
    int n = 0;

    svcmsg_add_int(&m, "bbs_trash", trash ? 1 : 0);
    svcmsg_add_int(&m, "unread_only", unread_only ? 1 : 0);
    svcmsg_add_int(&m, "offset", offset);
    svcmsg_add_int(&m, "limit", limit);
    if (ask("GET_PRIVATE_MESSAGES", &m, &r, MAILBOX_TIMEOUT_MS) < 0)
        return -1;
    if (total)
        *total = (int)svcmsg_get_int(&r, "total", 0);
    while (n < limit && next_mail(&r, &pos, out ? &out[n] : &e))
        n++;
    svcmsg_free(&r);
    return n;
}

char *
mailbox_get(const char *mailbox, const char *filename, mail_entry_t *out,
            size_t *len)
{
    svcmsg_t r, m = of_mail(mailbox, filename);
    size_t n = 0;
    char *data = NULL;

    if (ask("GET_PRIVATE_MESSAGE", &m, &r, MAILBOX_TIMEOUT_MS) < 0)
        return NULL;
    // From UTF-8, as the file in the home (escapes back to their bytes).
    const char *content = svcmsg_get(&r, "content", &n);
    if (!content || take_mail(&r, out) < 0)
        fail(UNAVAILABLE, "bad reply");
    else if (!(data = malloc(n + 1)))
        fail(UNAVAILABLE, "out of memory");
    else {
        SERVICE_TO_STORAGE_N(content, n, data, n + 1);
        if (len)
            *len = strlen(data);
    }
    svcmsg_free(&r);
    return data;
}

// Writes the file fpath, which goes to out. Returns 0, or -1.
static int
write_file(const char *fpath, const char *data, size_t n, char *out,
           size_t outsz)
{
    int fd = open(fpath, O_WRONLY | O_CREAT | O_TRUNC, 0644);
    int ok = fd >= 0 && (n == 0 || towrite(fd, data, n) == (int)n);

    if (fd >= 0)
        close(fd);
    if (!ok)
        return fail(UNAVAILABLE, "cannot write the file");
    strlcpy(out, fpath, outsz);
    return 0;
}

int
mailbox_get_cached(const char *mailbox, const char *filename,
                   const char *fpath, char *out, size_t outsz)
{
    svcmsg_t r, m = of_mail(mailbox, filename);
    size_t n = 0;
    int ret;

    if (ask("BBS_GET_CACHED_PRIVATE_MESSAGE", &m, &r, MAILBOX_TIMEOUT_MS) < 0)
        return -1;
    const char *path = svcmsg_get(&r, "path", NULL);
    if (!path) {
        const char *content = svcmsg_get(&r, "content", &n);
        ret = content ? write_file(fpath, content, n, out, outsz)
                      : fail(UNAVAILABLE, "bad reply");
        svcmsg_free(&r);
        return ret;
    }
    int there = strlen(path) < outsz && access(path, R_OK) == 0;
    if (there)
        strlcpy(out, path, outsz);
    svcmsg_free(&r);
    if (there)
        return 1;
    // Removed since (the cache was full): the content as GET.
    char *data = mailbox_get(mailbox, filename, NULL, &n);
    if (!data)
        return -1;
    ret = write_file(fpath, data, n, out, outsz);
    free(data);
    return ret;
}

int
mailbox_stat(const char *mailbox, int *mails, int *unread, uint64_t *bytes,
             int *trash)
{
    svcmsg_t r, m = of_mailbox(mailbox);

    if (ask("BBS_STAT_MAILBOX", &m, &r, MAILBOX_TIMEOUT_MS) < 0)
        return -1;
    if (mails)
        *mails = (int)svcmsg_get_int(&r, "mails", 0);
    if (unread)
        *unread = (int)svcmsg_get_int(&r, "unread", 0);
    if (bytes)
        *bytes = (uint64_t)svcmsg_get_int(&r, "bbs_bytes", 0);
    if (trash)
        *trash = (int)svcmsg_get_int(&r, "trash", 0);
    svcmsg_free(&r);
    return 0;
}

int
mailbox_render(const char *mailbox)
{
    svcmsg_t m = of_mailbox(mailbox);
    return ask_count("BBS_RENDER_MAILBOX", &m, MAILBOX_SLOW_TIMEOUT_MS);
}

int
mailbox_import(const char *mailbox, int replace)
{
    svcmsg_t m = of_mailbox(mailbox);
    svcmsg_add_int(&m, "replace", replace ? 1 : 0);
    return ask_count("BBS_IMPORT_MAILBOX", &m, MAILBOX_SLOW_TIMEOUT_MS);
}

int
mailbox_drop(const char *mailbox)
{
    svcmsg_t m = of_mailbox(mailbox);
    return ask_count("BBS_DROP_MAILBOX", &m, MAILBOX_SLOW_TIMEOUT_MS);
}

int
mailbox_export(const char *mailbox, const char *dir)
{
    if (!dir || dir[0] != '/')
        return fail("invalid_body_field", "dir");
    svcmsg_t m = of_mailbox(mailbox);
    svcmsg_add_str(&m, "dir", dir);
    return ask_count("BBS_EXPORT_MAILBOX", &m, MAILBOX_SLOW_TIMEOUT_MS);
}

int
mailbox_rename(const char *from, const char *to)
{
    svcmsg_t m = of_mailbox(from);
    add_str(&m, "new_mailbox", to);
    return ask_count("BBS_RENAME_MAILBOX", &m, MAILBOX_SLOW_TIMEOUT_MS);
}
