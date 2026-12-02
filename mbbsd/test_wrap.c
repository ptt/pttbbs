/*
 * Tests for mbs_wrap_row() in common/sys/string.c, which vtextarea wraps
 * text with. The cases are shared with nest.svc (model.WrapComment), which
 * wraps comments the same: common/sys/testdata/wrap_rows.txt.
 *
 * Run with: make test_wrap
 */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include "cmsys.h"

#define WRAP_ROWS_FILE "../common/sys/testdata/wrap_rows.txt"
#define MAX_ROWS 32
#define LINE_SZ 1024

static int failures, cases;

/* "X|text|\n" -> "text" in mb, or NULL if not one. */
static char *
field(const char *line, char *out, size_t sz)
{
    char utf8[LINE_SZ];
    const char *s = line + 1, *e = strrchr(line, '|');
    if (*s++ != '|' || !e || e < s)
        return NULL;
    snprintf(utf8, sizeof(utf8), "%.*s", (int)(e - s), s);
    SERVICE_TO_MB(utf8, out, sz);
    return out;
}

static void
check(int width, const char *text, char want[][LINE_SZ], int nwant, int lineno)
{
    char got[MAX_ROWS][LINE_SZ];
    int len = strlen(text), a = 0, n = 0;
    do {
        int e = mbs_wrap_row(text + a, len - a, width);
        if (n < MAX_ROWS)
            snprintf(got[n], LINE_SZ, "%.*s", e, text + a);
        n++;
        a += e;
    } while (a < len);

    cases++;
    int ok = (n == nwant);
    for (int i = 0; ok && i < n; i++)
        ok = !strcmp(got[i], want[i]);
    if (ok)
        return;
    failures++;
    printf("FAIL: case at line %d (width %d)\n", lineno, width);
    for (int i = 0; i < n && i < MAX_ROWS; i++) {
        char u[LINE_SZ];
        MB_TO_SERVICE(got[i], u, sizeof(u));
        printf("    got: |%s|\n", u);
    }
}

int
main(int argc, char **argv)
{
    const char *path = argc > 1 ? argv[1] : WRAP_ROWS_FILE;
    FILE *fp = fopen(path, "r");
    if (!fp) {
        perror(path);
        return 1;
    }

    char line[LINE_SZ], text[LINE_SZ], want[MAX_ROWS][LINE_SZ];
    int width = 0, nwant = 0, lineno = 0, start = 0, has_text = 0;
    while (fgets(line, sizeof(line), fp)) {
        lineno++;
        if (line[0] == 'W') {
            if (width && has_text)
                check(width, text, want, nwant, start);
            width = atoi(line + 1);
            nwant = has_text = 0;
            start = lineno;
        } else if (line[0] == 'T') {
            has_text = field(line, text, sizeof(text)) != NULL;
        } else if (line[0] == 'R' && nwant < MAX_ROWS) {
            if (field(line, want[nwant], LINE_SZ))
                nwant++;
        }
    }
    if (width && has_text)
        check(width, text, want, nwant, start);
    fclose(fp);

    printf("mbs_wrap_row: %d cases, %d failed\n", cases, failures);
    return failures ? 1 : 0;
}
