// The banner of a new connection, before anything is known of the client
// (etc/inscreen). Sent for each connection, so kept in memory.

#include "bbs.h"

#define INSCREEN_MAX (64 * 1024)

static char *
load_inscreen(void)
{
    char *text = NULL, *out = NULL;
    FILE *fp = fopen(FN_INSCREEN, "r");
    size_t n = 0;

    if (fp) {
        if ((text = malloc(INSCREEN_MAX + 1)) &&
            (out = malloc(INSCREEN_MAX * 2 + 1)))
            n = fread(text, 1, INSCREEN_MAX, fp);
        fclose(fp);
    }
    if (n) {
        char *w = out;
        for (const char *r = text; r < text + n; r++) {
            if (*r == '\r')
                continue;
            if (*r == '\n')
                *w++ = '\r';
            *w++ = *r;
        }
        *w = '\0';
    } else {
        free(out);
        out = strdup("¡i" BBSNAME "¡j¡·(" MYHOSTNAME ", " MYIP ") \r\n");
    }
    free(text);
    return out;
}

const char *
inscreen_text(void)
{
    static char *text;
    static time_t checked;
    static time4_t loaded;
    const time_t t = time(NULL);

    // For busy servers: look at the file at most once a second.
    if (text && t == checked)
        return text;
    checked = t;
    const time4_t mtime = dasht4(FN_INSCREEN);
    if (!text || mtime != loaded) {
        free(text);
        text = load_inscreen();
        loaded = mtime;
    }
    return text ? text : "";
}
