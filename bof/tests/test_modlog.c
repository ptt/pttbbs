/*
 * Tests of the modlog of bof.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "bbs.h"
#include "bof_test.h"

int bof_test_failures;

static char test_dir[] = "/tmp/bof_test_XXXXXX";

static char *
slurp(const char *path, char *buf, size_t sz)
{
    FILE *fp = fopen(path, "r");
    size_t n = 0;

    if (fp) {
        n = fread(buf, 1, sz - 1, fp);
        buf[n] = 0;
        n = strlen(STORAGE_TO_UTF8(buf, buf, sz));
        fclose(fp);
    }
    buf[n] = '\0';
    return buf;
}

static void
test_records(void)
{
    bof_modlog_t m;
    bof_actor_t mod = {
        .name = "alice", .from = "10.0.0.1", .bbs_role = "BM",
    };
    char *msg, *amsg, want[256];

    bof_modlog_init(&m, BOF_MODLOG_REMOVE_POSTS, 12);
    EXPECT(strstr(m.action, "12") != NULL);
    bof_modlog_add(&m, "post", "%s", "a \033[1mtitle\033[m\nnext");
    bof_modlog_add_audit(&m, "content", "%s", "secret");
    EXPECT_INT(bof_modlog_format(&mod, "spam", 0, &m, &msg, &amsg), 0);
    // Color codes and line breaks are stripped from the fields.
    snprintf(want, sizeof(want), " BM %s: spam\n  post: a title next\n",
             m.action);
    EXPECT(strstr(msg, want) != NULL);
    EXPECT(strstr(msg, "secret") == NULL);
    EXPECT(strstr(msg, "alice") == NULL);
    EXPECT(strstr(amsg, "  content: secret\n") != NULL);
    EXPECT(strstr(amsg, "alice (10.0.0.1)") != NULL);
    free(msg);
    free(amsg);

    // The reason only in the audit record; the police hidden there too.
    mod.bbs_hidden_in_audit = 1;
    EXPECT_INT(bof_modlog_format(&mod, "spam", 1, &m, &msg, &amsg), 0);
    EXPECT(strstr(msg, "spam") == NULL);
    EXPECT(strstr(amsg, "spam") != NULL);
    EXPECT(strstr(amsg, "alice") == NULL);
    free(msg);
    free(amsg);
}

// The arguments that a format takes, as in BOF_MODLOG_ACTIONS.
static const char *
format_args(const char *fmt, char *out)
{
    char *p = out;

    while ((fmt = strchr(fmt, '%'))) {
        fmt += 1 + strspn(fmt + 1, ".0123456789");
        *p++ = *fmt;
        *p = '\0';
    }
    *p = '\0';
    return out;
}

static void
test_formats(void)
{
    char got[STRLEN];

#define X(code, name, args) \
    EXPECT_STR(format_args(bof_str_mod_##name, got), args);
    BOF_MODLOG_ACTIONS(X)
#undef X
    EXPECT_STR(format_args(bof_str_note_comment_removed, got), "sssss");
    EXPECT_STR(format_args(bof_str_note_comments_removed, got), "sssd");
    EXPECT_STR(format_args(bof_str_note_comment_edited, got), "ssss");
    EXPECT_STR(format_args(bof_str_note_masked, got), "sss");
    EXPECT_STR(format_args(bof_str_note_mask_pattern, got), "s");
    EXPECT_STR(format_args(bof_str_note_score_reset, got), "ss");
}

static void
test_write(void)
{
    bof_modlog_t m;
    bof_actor_t mod = { .name = "alice", .from = "here", .bbs_role = "BM" };
    char path[PATHLEN], buf[4096];

    mkdir("boards", 0755);
    mkdir("boards/T", 0755);
    mkdir("boards/T/Test", 0755);
    bof_modlog_set_change(bof_modlog_init(&m, BOF_MODLOG_EDIT_SETTINGS), "title", "old", "new");
    EXPECT_INT(bof_modlog_write("Test", &mod, NULL, 0, &m), 0);
    bof_get_modlog_path("Test", 0, path, sizeof(path));
    EXPECT_STR(path, "boards/T/Test/" FN_MODLOG);
    char want[256];
    snprintf(want, sizeof(want), " BM %s%stitle%sold => new\n",
             bof_str_mod_edit_settings, bof_str_modlog_lquote,
             bof_str_modlog_rquote);
    EXPECT(strstr(slurp(path, buf, sizeof(buf)), want) != NULL);
    // Whether it fits is by columns, the same for texts in UTF-8.
    char from[256], to[256];
    STORAGE_TO_UTF8("\xa4\x40\xa4\x40\xa4\x40\xa4\x40\xa4\x40\xa4\x40"
                    "\xa4\x40\xa4\x40\xa4\x40\xa4\x40", from, sizeof(from));
    strlcpy(to, from, sizeof(to));
    bof_modlog_init(&m, BOF_MODLOG_EDIT_FILE);
    strlcpy(m.action, "wide", sizeof(m.action));
    bof_modlog_set_change(&m, "t", from, to);
    EXPECT_INT(bof_modlog_write("Test", &mod, NULL, 0, &m), 0);
    EXPECT(strstr(slurp(path, buf, sizeof(buf)), " BM wide\n") == NULL);
    EXPECT_INT(bof_modlog_note_edit("Test", &mod), 0);
    bof_get_modlog_path("Test", 1, path, sizeof(path));
    slurp(path, buf, sizeof(buf));
    EXPECT(strstr(buf, bof_str_modlog_edited) != NULL);
    EXPECT(strstr(buf, "alice (here)") != NULL);

    // The files have no records to query: the audit record is the file.
    bof_modlog_entry_t e;
    bof_get_modlog_t q = { .community = "Test", .limit = 1 };
    bof_get_modlog_response_t res = { .entries = &e };
    EXPECT_INT(bof_get_modlog(NULL, &q, &res),
               BOF_ERR_BBS_STORAGE_NOT_SUPPORTED);
}

int
main(void)
{
    char cmd[PATHLEN];

    if (!mkdtemp(test_dir) || chdir(test_dir) != 0) {
        perror("setup");
        return 1;
    }
    RUN(test_records);
    RUN(test_formats);
    RUN(test_write);
    snprintf(cmd, sizeof(cmd), "rm -rf '%s'", test_dir);
    if (system(cmd) != 0)
        fprintf(stderr, "could not remove %s\n", test_dir);
    return bof_test_report();
}
