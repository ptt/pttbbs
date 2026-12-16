// The client of mailbox.svc (service/mailbox/README.md): one
// command per connection, a header line and its payload, then "OK ..." and
// a payload, or "ERR <code> [detail]". See include/mailbox.h.

#include "bbs.h"
#include "mailbox.h"

#include <poll.h>
#include <sys/socket.h>

#define MAILBOX_TIMEOUT_MS       (5000)
#define MAILBOX_SLOW_TIMEOUT_MS  (120000)  /* a whole mailbox */
#define MAILBOX_MAX_CONTENT      (64 << 20)

static int timeout_ms = MAILBOX_TIMEOUT_MS;
static char last_error[128];  // only read right after the failed call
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

static void set_error(const char *fmt, ...) GCC_CHECK_FORMAT(1, 2);

static void
set_error(const char *fmt, ...)
{
    va_list ap;
    va_start(ap, fmt);
    vsnprintf(last_error, sizeof(last_error), fmt, ap);
    va_end(ap);
}

// --------------------------------------------------------------------------
// IPC

typedef struct {
    int fd;
    char line[512];     // the reply line
    char *words[16];    // after "OK"
    int nwords;
    char buf[8192];     // read ahead
    size_t start, end;
} reply_t;

static int
fill(reply_t *r)
{
    struct pollfd pfd = { .fd = r->fd, .events = POLLIN };
    int pr;
    ssize_t n;

    if (r->start == r->end)
        r->start = r->end = 0;
    if (r->end == sizeof(r->buf))
        return 0;
    do {
        pr = poll(&pfd, 1, timeout_ms);
    } while (pr < 0 && errno == EINTR);
    if (pr <= 0)
        return -1;
    n = read(r->fd, r->buf + r->end, sizeof(r->buf) - r->end);
    if (n <= 0)
        return -1;
    r->end += n;
    return 0;
}

// Reads exactly n bytes of the payload into out (NULL: skips them).
static int
read_exact(reply_t *r, void *out, size_t n)
{
    char *p = out;
    while (n > 0) {
        if (r->start == r->end && fill(r) < 0) {
            set_error("bbs_mailbox_unavailable short reply");
            return -1;
        }
        size_t k = r->end - r->start;
        if (k > n)
            k = n;
        if (p) {
            memcpy(p, r->buf + r->start, k);
            p += k;
        }
        r->start += k;
        n -= k;
    }
    return 0;
}

static void
reply_close(reply_t *r)
{
    if (r->fd >= 0)
        close(r->fd);
    r->fd = -1;
}

// Sends hdr (a line, without its newline) and the payloads, and reads the
// reply line. Returns 0 with r open on OK (close with reply_close()), or -1
// (the error set, r closed).
static int
call(reply_t *r, const char *hdr, const void *p1, size_t l1,
     const void *p2, size_t l2)
{
    char line[1024];
    int n;

    memset(r, 0, sizeof(*r));
    r->fd = -1;
    n = snprintf(line, sizeof(line), "%s\n", hdr);
    if (n < 0 || n >= (int)sizeof(line)) {
        set_error("invalid_body_field too long");
        return -1;
    }
    if ((r->fd = toconnect3(box_socket, 0, SVC_CONNECT_TIMEOUT_US * 10)) < 0) {
        set_error("bbs_mailbox_unavailable cannot connect to mailbox.svc");
        return -1;
    }
    if (towrite(r->fd, line, n) != n ||
        (p1 && l1 && towrite(r->fd, p1, l1) != (int)l1) ||
        (p2 && l2 && towrite(r->fd, p2, l2) != (int)l2)) {
        set_error("bbs_mailbox_unavailable cannot write to mailbox.svc");
        reply_close(r);
        return -1;
    }
    shutdown(r->fd, SHUT_WR);
    for (;;) {
        char *nl = memchr(r->buf + r->start, '\n', r->end - r->start);
        if (nl) {
            size_t len = nl - (r->buf + r->start);
            if (len >= sizeof(r->line))
                len = sizeof(r->line) - 1;
            memcpy(r->line, r->buf + r->start, len);
            r->line[len] = '\0';
            r->start = nl + 1 - r->buf;
            break;
        }
        if (fill(r) < 0) {
            set_error("bbs_mailbox_unavailable no reply from mailbox.svc");
            reply_close(r);
            return -1;
        }
    }
    if (strncmp(r->line, "ERR ", 4) == 0) {
        set_error("%s", r->line + 4);
        reply_close(r);
        return -1;
    }
    if (strcmp(r->line, "OK") != 0 && strncmp(r->line, "OK ", 3) != 0) {
        set_error("bbs_mailbox_unavailable bad reply");
        reply_close(r);
        return -1;
    }
    char *p = r->line + 2, *save = NULL, *w;
    for (w = strtok_r(p, " ", &save); w && r->nwords < (int)ARRAY_SIZE(r->words);
         w = strtok_r(NULL, " ", &save))
        r->words[r->nwords++] = w;
    last_error[0] = '\0';
    return 0;
}

static long long
word(const reply_t *r, int i)
{
    return i < r->nwords ? atoll(r->words[i]) : 0;
}

// Sends a command; the first word of the reply (a count), or -1.
static int
count_call(const char *hdr, const void *p, size_t l)
{
    reply_t r;
    if (call(&r, hdr, p, l, NULL, 0) < 0)
        return -1;
    int n = (int)word(&r, 0);
    reply_close(&r);
    return n;
}

static int
slow_count_call(const char *hdr)
{
    timeout_ms = MAILBOX_SLOW_TIMEOUT_MS;
    int n = count_call(hdr, NULL, 0);
    timeout_ms = MAILBOX_TIMEOUT_MS;
    return n;
}

// A record on the wire: these, then the UTF-8 texts of the lengths.
typedef struct {
    uint64_t id, bytes;
    int64_t  published, updated, deleted_at;
    uint32_t multi;
    uint16_t filemode;
    uint16_t len[7];  // filename, date, owner, title, creator, recipient, deleted_by
} PACKSTRUCT mail_record_t;

// Reads a record into out (NULL: skips it), its texts in the memory encoding.
static int
read_record(reply_t *r, mail_entry_t *out)
{
    mail_record_t w;
    char *t[7] = {0};
    int ret = -1;

    if (read_exact(r, &w, sizeof(w)) < 0)
        return -1;
    for (int i = 0; i < 7; i++) {
        if (!(t[i] = malloc(w.len[i] + 1))) {
            set_error("bbs_mailbox_unavailable out of memory");
            goto out;
        }
        if (read_exact(r, t[i], w.len[i]) < 0)
            goto out;
        t[i][w.len[i]] = '\0';
    }
    ret = 0;
    if (!out)
        goto out;
    memset(out, 0, sizeof(*out));
    strlcpy(out->header.filename, t[0], sizeof(out->header.filename));
    SERVICE_TO_MB(t[1], out->header.date, sizeof(out->header.date));
    SERVICE_TO_MB(t[2], out->header.owner, sizeof(out->header.owner));
    SERVICE_TO_MB(t[3], out->header.title, sizeof(out->header.title));
    out->header.modified =
        time_to_time4(w.updated > w.published ? w.updated : w.published);
    out->header.multi.money = (int)w.multi;
    out->header.filemode = w.filemode;
    out->id = w.id;
    out->bytes = w.bytes;
    out->published = w.published;
    out->updated = w.updated;
    out->deleted_at = w.deleted_at;
    strlcpy(out->creator, t[4], sizeof(out->creator));
    strlcpy(out->recipient, t[5], sizeof(out->recipient));
    strlcpy(out->deleted_by, t[6], sizeof(out->deleted_by));
out:
    for (int i = 0; i < 7; i++)
        free(t[i]);
    return ret;
}

// Sends a command whose reply is a record.
static int
entry_call(const char *hdr, const void *p1, size_t l1, const void *p2,
           size_t l2, mail_entry_t *out)
{
    reply_t r;
    if (call(&r, hdr, p1, l1, p2, l2) < 0)
        return -1;
    int ret = read_record(&r, out);
    reply_close(&r);
    return ret;
}

// The texts of header and content for CREATE and EDIT, in UTF-8: words
// "<filemode> <multi> <owner bytes> <title bytes> <content bytes or -1>"
// in w, owner and title in *head and content in *body (to free()).
static int
texts_to_service(const fileheader_t *h, const void *content, size_t len,
                 char *w, size_t wsz, char **head, size_t *headlen,
                 char **body, size_t *bodylen)
{
    char owner[sizeof(h->owner) * 4 + 1], title[sizeof(h->title) * 4 + 1];

    *body = NULL;
    *bodylen = 0;
    MB_TO_SERVICE(h->owner, owner, sizeof(owner));
    MB_TO_SERVICE(h->title, title, sizeof(title));
    if (content) {
        if (!(*body = malloc(len * 4 + 1))) {
            set_error("bbs_mailbox_unavailable out of memory");
            return -1;
        }
        STORAGE_TO_SERVICE_N(content, len, *body, len * 4 + 1);
        *bodylen = strlen(*body);
    }
    *headlen = strlen(owner) + strlen(title);
    if (!(*head = malloc(*headlen + 1))) {
        free(*body);
        set_error("bbs_mailbox_unavailable out of memory");
        return -1;
    }
    snprintf(*head, *headlen + 1, "%s%s", owner, title);
    snprintf(w, wsz, "%u %u %zu %zu %lld", (unsigned)h->filemode,
             (unsigned)h->multi.money, strlen(owner), strlen(title),
             content ? (long long)*bodylen : -1LL);
    return 0;
}

// Names on the wire are single words: "-" for none.
static int
valid_word(const char *s)
{
    if (!s || !*s)
        return 0;
    for (; *s; s++)
        if ((unsigned char)*s <= ' ')
            return 0;
    return 1;
}

static const char *
opt_word(const char *s)
{
    return valid_word(s) ? s : "-";
}

#define CHECK_WORD(s)                                   \
    do {                                                \
        if (!valid_word(s)) {                           \
            set_error("invalid_body_field %s", #s);     \
            return -1;                                  \
        }                                               \
    } while (0)

// --------------------------------------------------------------------------
// Calls

int
mailbox_create(const char *mailbox, const char *creator,
               const char *recipient, const fileheader_t *header,
               const void *content, size_t len, const char *copy_mailbox,
               const char *copy_file, mail_entry_t *out)
{
    char hdr[384], w[96], *head, *body;
    size_t headlen, bodylen;
    int copy = copy_mailbox || copy_file, ret;

    CHECK_WORD(mailbox);
    if (!header || len > MAILBOX_MAX_CONTENT) {
        set_error("invalid_body_field");
        return -1;
    }
    if (copy) {
        CHECK_WORD(copy_mailbox);
        CHECK_WORD(copy_file);
    }
    if (texts_to_service(header, copy ? "" : (content ? content : ""),
                         copy ? 0 : len, w, sizeof(w), &head, &headlen, &body,
                         &bodylen) < 0)
        return -1;
    if (copy)
        snprintf(hdr, sizeof(hdr), "CREATE_PRIVATE_MESSAGE %s %s %s %s %s %s",
                 mailbox, opt_word(creator), opt_word(recipient), w,
                 copy_mailbox, copy_file);
    else
        snprintf(hdr, sizeof(hdr), "CREATE_PRIVATE_MESSAGE %s %s %s %s",
                 mailbox, opt_word(creator), opt_word(recipient), w);
    ret = entry_call(hdr, head, headlen, body, bodylen, out);
    free(head);
    free(body);
    return ret;
}

int
mailbox_edit(const char *mailbox, const char *filename,
             const fileheader_t *header, const void *content, size_t len,
             mail_entry_t *out)
{
    char hdr[256], w[96], *head, *body;
    size_t headlen, bodylen;
    int ret;

    CHECK_WORD(mailbox);
    CHECK_WORD(filename);
    if (!header || len > MAILBOX_MAX_CONTENT) {
        set_error("invalid_body_field");
        return -1;
    }
    if (texts_to_service(header, content, len, w, sizeof(w), &head, &headlen,
                         &body, &bodylen) < 0)
        return -1;
    snprintf(hdr, sizeof(hdr), "EDIT_PRIVATE_MESSAGE %s %s %s", mailbox,
             filename, w);
    ret = entry_call(hdr, head, headlen, body, bodylen, out);
    free(head);
    free(body);
    return ret;
}

int
mailbox_mark_read(const char *mailbox, const char *filename, int read)
{
    char hdr[128];
    CHECK_WORD(mailbox);
    CHECK_WORD(filename);
    snprintf(hdr, sizeof(hdr), "MARK_PRIVATE_MESSAGE_AS_READ %s %s %d",
             mailbox, filename, read ? 1 : 0);
    return count_call(hdr, NULL, 0);
}

int
mailbox_set_modes(const char *mailbox, const char *filename, uint16_t set,
                  uint16_t clear, mail_entry_t *out)
{
    char hdr[128];
    CHECK_WORD(mailbox);
    CHECK_WORD(filename);
    snprintf(hdr, sizeof(hdr), "BBS_SET_MAIL_MODES %s %s %u %u", mailbox,
             filename, (unsigned)set, (unsigned)clear);
    return entry_call(hdr, NULL, 0, NULL, 0, out);
}

int
mailbox_delete(const char *mailbox, const char *by,
               const char *const *filenames, int n)
{
    char hdr[128];
    size_t sz = 1, len = 0;
    char *names;
    int i, ret;

    CHECK_WORD(mailbox);
    if (n <= 0)
        return 0;
    for (i = 0; i < n; i++) {
        if (!valid_word(filenames[i])) {
            set_error("invalid_body_field filename");
            return -1;
        }
        sz += strlen(filenames[i]) + 1;
    }
    if (!(names = malloc(sz))) {
        set_error("bbs_mailbox_unavailable out of memory");
        return -1;
    }
    for (i = 0; i < n; i++)
        len += sprintf(names + len, "%s\n", filenames[i]);
    snprintf(hdr, sizeof(hdr), "DELETE_PRIVATE_MESSAGE %s %s %d", mailbox,
             opt_word(by), n);
    ret = count_call(hdr, names, len);
    free(names);
    return ret;
}

int
mailbox_restore(const char *mailbox, const char *filename, mail_entry_t *out)
{
    char hdr[128];
    CHECK_WORD(mailbox);
    CHECK_WORD(filename);
    snprintf(hdr, sizeof(hdr), "BBS_RESTORE_PRIVATE_MESSAGE %s %s", mailbox,
             filename);
    return entry_call(hdr, NULL, 0, NULL, 0, out);
}

int
mailbox_purge(const char *mailbox, const char *filename)
{
    char hdr[128];
    CHECK_WORD(mailbox);
    CHECK_WORD(filename);
    snprintf(hdr, sizeof(hdr), "BBS_PURGE_PRIVATE_MESSAGES %s %s", mailbox,
             filename);
    return count_call(hdr, NULL, 0);
}

int
mailbox_list(const char *mailbox, int trash, int unread_only, int offset,
             int limit, mail_entry_t *out, int *total)
{
    char hdr[128];
    reply_t r;
    int n, i;

    CHECK_WORD(mailbox);
    snprintf(hdr, sizeof(hdr), "GET_PRIVATE_MESSAGES %s %s %d %d %d", mailbox,
             trash ? "trash" : "inbox", unread_only ? 1 : 0, offset, limit);
    if (call(&r, hdr, NULL, 0, NULL, 0) < 0)
        return -1;
    if (total)
        *total = (int)word(&r, 0);
    n = (int)word(&r, 1);
    if (n < 0 || n > limit) {
        set_error("bbs_mailbox_unavailable bad reply");
        reply_close(&r);
        return -1;
    }
    for (i = 0; i < n; i++)
        if (read_record(&r, out ? &out[i] : NULL) < 0) {
            reply_close(&r);
            return -1;
        }
    reply_close(&r);
    return n;
}

char *
mailbox_get(const char *mailbox, const char *filename, mail_entry_t *out,
            size_t *len)
{
    char hdr[128];
    reply_t r;
    char *buf;
    long long n;

    if (!valid_word(mailbox) || !valid_word(filename)) {
        set_error("invalid_body_field");
        return NULL;
    }
    snprintf(hdr, sizeof(hdr), "GET_PRIVATE_MESSAGE %s %s", mailbox, filename);
    if (call(&r, hdr, NULL, 0, NULL, 0) < 0)
        return NULL;
    n = word(&r, 0);
    if (n < 0 || n > MAILBOX_MAX_CONTENT || !(buf = malloc(n + 1))) {
        set_error("bbs_mailbox_unavailable bad reply");
        reply_close(&r);
        return NULL;
    }
    if (read_record(&r, out) < 0 || read_exact(&r, buf, n) < 0) {
        free(buf);
        reply_close(&r);
        return NULL;
    }
    reply_close(&r);
    buf[n] = '\0';
    // From UTF-8, as the file in the home (escapes back to their bytes).
    char *data = malloc(n + 1);
    if (!data) {
        free(buf);
        set_error("bbs_mailbox_unavailable out of memory");
        return NULL;
    }
    SERVICE_TO_STORAGE_N(buf, (size_t)n, data, (size_t)n + 1);
    free(buf);
    if (len)
        *len = strlen(data);
    return data;
}

int
mailbox_get_cached(const char *mailbox, const char *filename,
                   const char *fpath, char *out, size_t outsz)
{
    char hdr[128];
    reply_t r;

    if (!valid_word(mailbox) || !valid_word(filename)) {
        set_error("invalid_body_field");
        return -1;
    }
    snprintf(hdr, sizeof(hdr), "GET_PRIVATE_MESSAGE_CACHED %s %s", mailbox,
             filename);
    if (call(&r, hdr, NULL, 0, NULL, 0) < 0)
        return -1;
    const char *path = r.nwords > 1 ? r.words[1] : "-";
    if (strcmp(path, "-") != 0) {
        reply_close(&r);
        // Removed since (the cache was full): the content as GET.
        if (strlen(path) < outsz && access(path, R_OK) == 0) {
            strlcpy(out, path, outsz);
            return 1;
        }
        size_t len;
        char *data = mailbox_get(mailbox, filename, NULL, &len);
        int fd, ok;
        if (!data)
            return -1;
        ok = (fd = open(fpath, O_WRONLY | O_CREAT | O_TRUNC, 0644)) >= 0 &&
             (len == 0 || towrite(fd, data, len) == (int)len);
        if (fd >= 0)
            close(fd);
        free(data);
        if (!ok) {
            set_error("bbs_mailbox_unavailable cannot write %s", fpath);
            return -1;
        }
        strlcpy(out, fpath, outsz);
        return 0;
    }

    long long n = word(&r, 0);
    char *data;
    int fd = -1, ok = 0;
    if (n < 0 || n > MAILBOX_MAX_CONTENT || !(data = malloc(n + 1))) {
        set_error("bbs_mailbox_unavailable bad reply");
        reply_close(&r);
        return -1;
    }
    if (read_exact(&r, data, n) == 0 &&
        (fd = open(fpath, O_WRONLY | O_CREAT | O_TRUNC, 0644)) >= 0)
        ok = (n == 0 || towrite(fd, data, n) == (int)n);
    if (fd >= 0)
        close(fd);
    free(data);
    reply_close(&r);
    if (!ok) {
        if (!last_error[0])
            set_error("bbs_mailbox_unavailable cannot write %s", fpath);
        return -1;
    }
    strlcpy(out, fpath, outsz);
    return 0;
}

int
mailbox_stat(const char *mailbox, int *mails, int *unread, uint64_t *bytes,
             int *trash)
{
    char hdr[128];
    reply_t r;

    CHECK_WORD(mailbox);
    snprintf(hdr, sizeof(hdr), "BBS_STAT_MAILBOX %s", mailbox);
    if (call(&r, hdr, NULL, 0, NULL, 0) < 0)
        return -1;
    if (mails)
        *mails = (int)word(&r, 0);
    if (unread)
        *unread = (int)word(&r, 1);
    if (bytes)
        *bytes = (uint64_t)word(&r, 2);
    if (trash)
        *trash = (int)word(&r, 3);
    reply_close(&r);
    return 0;
}

int
mailbox_render(const char *mailbox)
{
    char hdr[128];
    CHECK_WORD(mailbox);
    snprintf(hdr, sizeof(hdr), "BBS_RENDER_MAILBOX %s", mailbox);
    return slow_count_call(hdr);
}

int
mailbox_import(const char *mailbox, int replace)
{
    char hdr[128];
    CHECK_WORD(mailbox);
    snprintf(hdr, sizeof(hdr), "BBS_IMPORT_MAILBOX %s%s", mailbox,
             replace ? " replace" : "");
    return slow_count_call(hdr);
}

int
mailbox_drop(const char *mailbox)
{
    char hdr[128];
    CHECK_WORD(mailbox);
    snprintf(hdr, sizeof(hdr), "BBS_DROP_MAILBOX %s", mailbox);
    return slow_count_call(hdr);
}

int
mailbox_export(const char *mailbox, const char *dir)
{
    char hdr[PATHLEN + 64];
    CHECK_WORD(mailbox);
    CHECK_WORD(dir);
    if (dir[0] != '/') {
        set_error("invalid_body_field dir");
        return -1;
    }
    snprintf(hdr, sizeof(hdr), "BBS_EXPORT_MAILBOX %s %s", mailbox, dir);
    return slow_count_call(hdr);
}

int
mailbox_rename(const char *from, const char *to)
{
    char hdr[128];
    CHECK_WORD(from);
    CHECK_WORD(to);
    snprintf(hdr, sizeof(hdr), "BBS_RENAME_MAILBOX %s %s", from, to);
    return slow_count_call(hdr);
}
