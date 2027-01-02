// Notices of tickets from templates, see notice.h. This file is compiled to
// have its texts in UTF-8 (Makefile).

#include "bbs.h"
#include "notice.h"
#include "../../bof/include/bof_strings.h"

bool
text_is_utf8(const char *s)
{
    while (*s) {
        unsigned char c = *s++;
        int n = c < 0x80 ? 0 : c < 0xC2 ? -1 : c < 0xE0 ? 1 :
            c < 0xF0 ? 2 : c < 0xF5 ? 3 : -1;
        if (n < 0)
            return false;
        while (n-- > 0)
            if (!utf8_is_valid_trail(*s++))
                return false;
    }
    return true;
}

// Copies len bytes of s without the spaces around them.
static void
copy_trimmed(char *out, size_t sz, const char *s, size_t len)
{
    while (len && isspace((unsigned char)*s))
        s++, len--;
    while (len && isspace((unsigned char)s[len - 1]))
        len--;
    snprintf(out, sz, "%.*s", (int)len, s);
    utf8_safe_trim(out);
}

const char *
parse_post_header(const char *text, bool mail, notice_t *out)
{
    const char *const authors[] = { STR_AUTHOR1, STR_AUTHOR2 };
    const char *const boards[] = { STR_POST1, STR_POST2 };
    const char *end = text + strcspn(text, "\n"), *p = NULL, *mark = end;

    *out->board = *out->title = *out->owner = 0;
    for (int i = 0; i < 2 && !p; i++)
        if (str_starts_with(text, authors[i]))
            p = text + strlen(authors[i]);
    if (!p)
        return "header";

    // The last one: a nickname may have these words, too.
    for (int i = 0; i < 2 && !mail; i++) {
        const size_t len = strlen(boards[i]);
        for (const char *q = p; (q = strstr(q, boards[i])) && q < end; q += len)
            if (mark == end || q > mark) {
                mark = q;
                copy_trimmed(out->board, sizeof(out->board), q + len,
                             end - q - len);
            }
    }
    p += strspn(p, " \t");
    copy_trimmed(out->owner, sizeof(out->owner), p,
                 p < mark ? MIN(strcspn(p, " \t\r\n("), (size_t)(mark - p)) : 0);

    p = *end ? end + 1 : end;
    if (str_starts_with(p, STR_POST_TITLE)) {
        p += strlen(STR_POST_TITLE);
        copy_trimmed(out->title, sizeof(out->title), p, strcspn(p, "\n"));
    }
    return !*out->owner ? "author" : !mail && !*out->board ? "board" :
        !*out->title ? "title" : NULL;
}

// Writes the template s to fp with what t has. Returns 0, or -1 with why.
static int
fill(FILE *fp, const char *s, const ticket_t *t, char *err, size_t errsz)
{
    char date[16], when[32], reason[STRLEN * 8];
    struct tm tm;
    size_t n = 0;

    localtime_r(&t->time, &tm);
    strftime(date, sizeof(date), "%Y/%m/%d", &tm);
    strftime(when, sizeof(when), "%a %b %e %H:%M:%S %Y", &tm);
    for (const char *p = t->reason; *p && n < sizeof(reason) - 1; p++)
        reason[n++] = (unsigned char)*p < ' ' && *p != '\033' ? ' ' : *p;
    reason[n] = 0;
    utf8_safe_trim(reason);

    const struct { const char *name, *value; } vars[] = {
        { "{userid}", t->userid }, { "{reason}", reason },
        { "{result}", t->result }, { "{details}", t->details ? t->details : "" },
        { "{date}", date }, { "{time}", when }, { "{site}", BBSMNAME },
        { "{police}", t->police },
    };
    for (const char *start = s; *s; ) {
        size_t len = *s == '{' ? strcspn(s + 1, "{}\n") + 2 : 0, i;
        if (!len || s[len - 1] != '}') {
            fputc(*s++, fp);
            continue;
        }
        for (i = 0; i < ARRAY_SIZE(vars); i++)
            if (vars[i].value && strlen(vars[i].name) == len && !strncmp(s, vars[i].name, len))
                break;
        if (i == ARRAY_SIZE(vars)) {
            n = snprintf(err, errsz, "不認得 %.*s，可以用的有", (int)len, s);
            for (i = 0; i < ARRAY_SIZE(vars) && n < errsz; i++)
                if (vars[i].value)
                    n += snprintf(err + n, errsz - n, " %s", vars[i].name);
            utf8_safe_trim(err);
            return -1;
        }
        fputs(vars[i].value, fp);
        // A line of nothing but an empty one goes, with the blank one below.
        if (!*vars[i].value && (s == start || s[-1] == '\n') && s[len] == '\n')
            len += s[len + 1] == '\n' ? 2 : 1;
        s += len;
    }
    return 0;
}

static int
make(notice_t *out, const char *tmpl, bool mail, const ticket_t *t,
     char *err, size_t errsz)
{
    size_t size;
    FILE *fp;

    // Comments, and the blank lines after them.
    while (*tmpl == '#' || *tmpl == '\n') {
        tmpl += strcspn(tmpl, "\n");
        tmpl += *tmpl == '\n';
    }
    // Of the template, for a header that only some values would break.
    if (parse_post_header(tmpl, mail, out)) {
        strlcpy(err, mail ?
                "開頭 (# 註解之後) 要有「作者: ...」和「標題: ...」兩行" :
                "開頭 (# 註解之後) 要有「作者: ... 看板: ...」和「標題: ...」兩行",
                errsz);
        return -1;
    }
    if (!(fp = open_memstream(&out->text, &size))) {
        strlcpy(err, strerror(errno), errsz);
        return -1;
    }
    int r = fill(fp, tmpl, t, err, errsz);
    if (fclose(fp) != 0 && r == 0) {
        strlcpy(err, strerror(errno), errsz);
        r = -1;
    }
    if (r < 0) {
        notice_free(out);
        return -1;
    }
    parse_post_header(out->text, mail, out);
    const char *blank = strstr(out->text, "\n\n");
    out->body = blank ? blank + 2 : "";
    return 0;
}

int
notice_from_file(notice_t *out, const char *path, bool mail, const ticket_t *t,
                 char *err, size_t errsz)
{
    char *text = NULL, *w;
    size_t size;
    FILE *in = fopen(path, "r"), *fp;
    int c, r;

    memset(out, 0, sizeof(*out));
    if (!in || !(fp = open_memstream(&text, &size))) {
        snprintf(err, errsz, "%s: %s", path, strerror(errno));
        if (in)
            fclose(in);
        return -1;
    }
    while ((c = getc(in)) != EOF)
        if (c && c != '\r')
            putc(c, fp);
    fclose(in);
    fclose(fp);
    if (text && !text_is_utf8(text)) {
        const size_t sz = strlen(text) * 4 + 1;
        if ((w = malloc(sz)))
            big5_to_service_n(text, (size_t)-1, w, sz, NULL);
        free(text);
        text = w;
    }
    if (!text) {
        snprintf(err, errsz, "%s: %s", path, strerror(ENOMEM));
        return -1;
    }
    char why[256] = "";
    if ((r = make(out, text, mail, t, why, sizeof(why))) < 0)
        snprintf(err, errsz, "%s: %s", path, why);
    free(text);
    return r;
}

int
notice_or_log(notice_t *out, const char *path, bool mail, const ticket_t *t)
{
    char err[PATHLEN + 256], line[BOF_LINE_SIZE * 2], log[sizeof(line)];

    if (notice_from_file(out, path, mail, t, err, sizeof(err)) == 0)
        return 0;
    snprintf(line, sizeof(line), "%s %s (%s) by %s: %s", t->userid, t->result,
             t->reason, t->police ? t->police : "system", err);
    log_filef("log/notice.log", "%s\n", UTF8_TO_STORAGE(line, log, sizeof(log)));
    return -1;
}

void
notice_free(notice_t *n)
{
    free(n->text);
    memset(n, 0, sizeof(*n));
}
