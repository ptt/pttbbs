// Content filtering.
// This implementation is based on CONFIG_CONTENT_SVC. Without service running,
// nothing is checked.

#include "bbs.h"
#include "content.h"
#include "svcmsg.h"

static const char * const kind_names[] = {
    [CONTENT_KIND_COMMENT] = "comment",
    [CONTENT_KIND_CHATMSG] = "chatmsg",
    [CONTENT_KIND_TITLE]   = "title",
    [CONTENT_KIND_POST]    = "post",
    [CONTENT_KIND_MAIL]    = "mail",
};

static const char *
content_kind_name(int kind)
{
    if (kind <= 0 || kind >= (int)ARRAY_SIZE(kind_names))
        return NULL;
    return kind_names[kind];
}

static void
add_text(svcmsg_t *m, const char *key, const char *text, size_t len)
{
    const size_t sz = len * 4 + 1;
    char *utf8 = len ? malloc(sz) : NULL;

    if (utf8)
        MB_TO_SERVICE(text, utf8, sz);
    svcmsg_add_str(m, key, utf8 ? utf8 : "");
    free(utf8);
}

static void
get_text(const svcmsg_t *m, const char *key, char *out, size_t sz)
{
    const char *v = svcmsg_get(m, key, NULL);

    SERVICE_TO_MB(v ? v : "", out, sz);
}

static int
add_file(svcmsg_t *m, const char *path)
{
    FILE *fp = fopen(path, "r");
    char *raw = malloc(CONTENT_SVC_FILE_MAX), *utf8 = NULL;
    size_t n = 0, sz;

    if (fp && raw)
        n = fread(raw, 1, CONTENT_SVC_FILE_MAX, fp);
    sz = n * 4 + 1;
    if (n && (utf8 = malloc(sz))) {
        // What is behind a NUL would not be seen.
        for (size_t i = 0; i < n; i++)
            if (!raw[i])
                raw[i] = ' ';
        STORAGE_TO_SERVICE_N(raw, n, utf8, sz);
        svcmsg_add_str(m, "body", utf8);
        svcmsg_add_int(m, "has_header", 1);
    }
    if (fp)
        fclose(fp);
    free(raw);
    free(utf8);
    return utf8 ? 0 : -1;
}

int
content_filter(int kind, const char *userid, const char *ip,
               const char *board, const char *target, unsigned flags,
               int extra, const char *path, const char *title,
               const char *text, size_t text_len, int timeout_ms,
               content_verdict_t *v)
{
    const char *kname = content_kind_name(kind);
    svcmsg_t req = { 0 }, reply;
    char head[16];
    int r;

    memset(v, 0, sizeof(*v));
    if (!IS_ENABLED(CONFIG_CONTENT_SVC) || !kname)
        return 0;

    svcmsg_add_str(&req, "kind", kname);
    svcmsg_add_str(&req, "user", userid ? userid : "");
    svcmsg_add_str(&req, "from", ip ? ip : "");
    svcmsg_add_str(&req, "community_name", board ? board : "");
    svcmsg_add_str(&req, "recipient_name", target ? target : "");
    svcmsg_add_int(&req, "flags", flags);
    svcmsg_add_int(&req, "recipients", extra);
    add_text(&req, "bbs_title", title ? title : "", title ? strlen(title) : 0);
    if (path && *path) {
        if (add_file(&req, path) < 0) {
            svcmsg_free(&req);
            return 0;
        }
    } else if (text && text_len) {
        add_text(&req, "body", text, text_len);
    }

    r = svcmsg_call(CONTENT_SVC_PATH, "CHECK", &req, head, sizeof(head),
                    &reply, timeout_ms > 0 ? timeout_ms :
                    CONTENT_SVC_TIMEOUT_MS);
    if (r == 0 && (strcmp(head, "OK") != 0 ||
                   !svcmsg_get(&reply, "deny", NULL))) {
        svcmsg_free(&reply);
        r = -1;
    }
    if (r < 0) {
        // Unfiltered, which nobody would notice if it is of another version.
        if (r == -1)
            file_appendf("log/content.error.log",
                         "%s: no verdict of a %s by %s\n", Cdate(time(NULL)),
                         kname, userid ? userid : "-");
        return 0;
    }
    v->deny = svcmsg_get_int(&reply, "deny", 0) != 0;
    v->ui = svcmsg_get_int(&reply, "alert", 0) ? CONTENT_UI_ALERT :
        CONTENT_UI_NONE;
    v->penalty = svcmsg_get_int(&reply, "ban", 0) ? CONTENT_PENALTY_BAN :
        CONTENT_PENALTY_NONE;
    v->report = svcmsg_get_int(&reply, "report", 0) != 0;
    get_text(&reply, "reporter", v->reporter, sizeof(v->reporter));
    get_text(&reply, "reason", v->reason, sizeof(v->reason));
    get_text(&reply, "details", v->details, sizeof(v->details));
    svcmsg_free(&reply);
    return 1;
}
