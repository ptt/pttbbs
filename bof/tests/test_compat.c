/*
 * test_compat.c - Big5/MB BBS callers through bof_compat.h write exact
 * storage bytes on disk and round-trip dual-color (SGR 66) and non-UAO bytes.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "bbs.h"
#include "bof_test.h"
#include "bof_compat.h"
#include "site_convert.h"

int bof_test_failures;

#define BOARD   "Test"
#define BDIR    "boards/T/" BOARD
#define DIRPATH BDIR "/.DIR"

// Golden Big5 and UTF-8 byte literals (pure ASCII source).
#define B5_ZH       "\xa4\xa4\xa4\xe5"
#define U8_ZH       "\xe4\xb8\xad\xe6\x96\x87"
#define B5_TITLE    "\xa4\xa4\xa4\xe5\xbc\xd0\xc3\x44"
#define U8_TITLE    "\xe4\xb8\xad\xe6\x96\x87\xe6\xa8\x99\xe9\xa1\x8c"
#define B5_NICK     "\xbc\xca\xba\xd9"
#define U8_NICK     "\xe6\x9a\xb1\xe7\xa8\xb1"
#define B5_FROM     "\xa5\x78\xa5\x5f"
#define B5_PUSH     "\xb1\xc0\xa4\xe5"
#define B5_REASON   "\xb9\x48\xb3\x57"
#define U8_REASON   "\xe9\x81\x95\xe8\xa6\x8f"

// Dual-color character split by SGR -> SGR 66 in UTF-8 and back in Big5.
#define B5_DUAL_RAW "\x1b[1;31m\xa4\x1b[1;33m\xa4\x1b[m"
#define U8_DUAL_S66 "\x1b[1;31;66;1;33m\xe4\xb8\xad\x1b[m"
#define B5_DUAL_S66 "\x1b[1;31;66;1;33m\xa4\xa4\x1b[m"

// Non-UAO raw bytes -> U+F00xx escapes in UTF-8 and back intact.
#define RAW_NON_UAO "\x80\xff"
#define U8_NON_UAO  "\xf3\xb0\x82\x80\xf3\xb0\x83\xbf"

static char test_dir[] = "/tmp/bof_compat_XXXXXX";

static size_t
slurp_raw(const char *path, char *buf, size_t sz)
{
    FILE *fp = fopen(path, "rb");
    size_t n = 0;

    if (fp) {
        n = fread(buf, 1, sz - 1, fp);
        fclose(fp);
    }
    buf[n] = '\0';
    return n;
}

static int
read_raw_dir(fileheader_t *recs, int max)
{
    FILE *fp = fopen(DIRPATH, "rb");
    int n = 0;

    if (fp) {
        n = (int)fread(recs, sizeof(*recs), (size_t)max, fp);
        fclose(fp);
    }
    return n;
}

static void
test_text_roundtrip(void)
{
    char u8[256], back[256];

    if (MB_IS_UTF8)
        return;

    // Regular Big5 text.
    bbs_text_to_bof(B5_ZH, u8, sizeof(u8));
    EXPECT_STR(u8, U8_ZH);
    bbs_text_from_bof(u8, back, sizeof(back));
    EXPECT_STR(back, B5_ZH);

    // Dual-color SGR 66 stays SGR 66 on the way back.
    bbs_text_to_bof(B5_DUAL_RAW, u8, sizeof(u8));
    EXPECT_STR(u8, U8_DUAL_S66);
    bbs_text_from_bof(u8, back, sizeof(back));
    EXPECT_STR(back, B5_DUAL_S66);

    // Non-UAO bytes round-trip via U+F0000 escapes without loss.
    bbs_text_to_bof(RAW_NON_UAO, u8, sizeof(u8));
    EXPECT_STR(u8, U8_NON_UAO);
    bbs_text_from_bof(u8, back, sizeof(back));
    EXPECT_STR(back, RAW_NON_UAO);

    // Heap helper.
    char *du = bbs_text_to_bof_dup(B5_ZH);
    EXPECT_STR(du, U8_ZH);
    free(du);
}

static void
test_post_comment_golden(void)
{
    fileheader_t fh, raw_recs[4];
    bof_post_t bf, created;
    bof_actor_t me = { .name = "alice", .from = B5_FROM };
    bof_post_response_t pres = { .bbs_header = &created };
    bof_comment_response_t cres = { .bbs_header = &created };
    char path[PATHLEN], raw[4096], line[ANSILINELEN], title[128];

    if (MB_IS_UTF8 || !STORAGE_IS_BIG5)
        return;

    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.owner, "alice", sizeof(fh.owner));
    strlcpy(fh.title, B5_TITLE, sizeof(fh.title));
    bof_post_import(&bf, &fh);

    bof_create_post_t req = {
        .community = BOARD,
        .bbs_dir = DIRPATH,
        .bbs_header = &bf,
        .bbs_nickname = B5_NICK,
        .bbs_from = B5_FROM,
        .body = B5_ZH " " B5_DUAL_RAW " " RAW_NON_UAO "\n",
    };
    EXPECT_OK(bbs_create_post(&me, &req, &pres));

    // On-disk .DIR keeps exact Big5 title bytes.
    EXPECT_INT(read_raw_dir(raw_recs, 4), 1);
    EXPECT_STR(raw_recs[0].title, B5_TITLE);
    EXPECT_STR(raw_recs[0].owner, "alice");

    // On-disk post file keeps exact Big5 header, SGR 66 dual-color, raw bytes.
    snprintf(path, sizeof(path), BDIR "/%s", created.bbs_post_file);
    EXPECT(slurp_raw(path, raw, sizeof(raw)) > 0);
    EXPECT(strstr(raw, "alice (" B5_NICK ")") != NULL);
    EXPECT(strstr(raw, B5_TITLE "\n") != NULL);
    EXPECT(strstr(raw, B5_ZH " " B5_DUAL_S66 " " RAW_NON_UAO "\n") != NULL);
    EXPECT(strstr(raw, B5_FROM "\n") != NULL);
    EXPECT(strstr(raw, U8_ZH) == NULL);

    // Format and append a Big5 comment; verify on-disk Big5 bytes.
    EXPECT(bbs_comment_width("alice", 0) > 0);
    bbs_format_comment(line, sizeof(line), 1, "alice", B5_PUSH, B5_FROM,
                       1700000000);
    EXPECT(strstr(line, B5_PUSH) != NULL);
    EXPECT(strstr(line, B5_FROM) != NULL);
    bof_post_ref_t ref = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_index = 1,
        .bbs_header = &created,
    };
    bof_create_comment_t creq = {
        .post = ref, .content = line, .bbs_vote = 1, .bbs_lock = 1,
    };
    EXPECT_OK(bbs_create_comment(&me, &creq, &cres));
    EXPECT(slurp_raw(path, raw, sizeof(raw)) > 0);
    EXPECT(strstr(raw, B5_PUSH) != NULL);

    // Tombstone title returned to BBS is Big5, not UTF-8.
    bbs_removed_post_title(&created, B5_REASON, title, sizeof(title));
    EXPECT(strstr(title, B5_REASON) != NULL);
    EXPECT(strstr(title, U8_REASON) == NULL);
}

static void
test_modlog_and_settings_golden(void)
{
    bof_modlog_t m;
    bof_actor_t mod = { .name = "alice", .from = B5_FROM, .bbs_role = "BM" };
    char *msg = NULL, *amsg = NULL;
    char path[PATHLEN], raw[4096], want[128];

    if (MB_IS_UTF8 || !STORAGE_IS_BIG5)
        return;

    bbs_modlog_init(&m, BOF_MODLOG_EDIT_SETTINGS);
    bbs_modlog_add_change(&m, B5_TITLE, B5_ZH, B5_PUSH);
    EXPECT_INT(bbs_modlog_format(&mod, B5_REASON, 0, &m, &msg, &amsg), 0);
    EXPECT(msg && strstr(msg, B5_REASON) != NULL);
    EXPECT(msg && strstr(msg, B5_TITLE) != NULL);
    EXPECT(msg && strstr(msg, B5_ZH " => " B5_PUSH) != NULL);
    EXPECT(msg && strstr(msg, U8_REASON) == NULL);
    EXPECT(amsg && strstr(amsg, "alice (" B5_FROM ")") != NULL);
    free(msg);
    free(amsg);

    EXPECT_INT(bbs_modlog_write(BOARD, &mod, B5_REASON, 0, &m), 0);
    bof_get_modlog_path(BOARD, 0, path, sizeof(path));
    EXPECT(slurp_raw(path, raw, sizeof(raw)) > 0);
    EXPECT(strstr(raw, B5_REASON) != NULL);
    EXPECT(strstr(raw, B5_ZH " => " B5_PUSH) != NULL);
    EXPECT(strstr(raw, U8_REASON) == NULL);

    // Setting labels come back in Big5, matching UTF8_TO_MB of bof's UTF-8.
    const bof_bbs_setting_t *u = bof_bbs_get_setting(BRD_HIDE);
    const bof_bbs_setting_t *b = bbs_get_setting(BRD_HIDE);
    EXPECT(u && b);
    if (u && b) {
        UTF8_TO_MB(u->label, want, sizeof(want));
        EXPECT_STR(b->label, want);
        UTF8_TO_MB(u->on, want, sizeof(want));
        EXPECT_STR(b->on, want);
        UTF8_TO_MB(u->off, want, sizeof(want));
        EXPECT_STR(b->off, want);
    }
}

static void
test_mail_golden(void)
{
    bof_actor_t me = { .name = "alice" };
    bof_post_t fh, stored;
    bof_private_message_t pm = { .bbs_header = &fh };
    bof_create_private_message_t req = {
        .recipient = "bob",
        .content = "hi\n",
        .content_len = 3,
        .bbs_owner = B5_NICK,
        .bbs_title = B5_TITLE,
        .bbs_filemode = FILE_READ,
    };
    char dir[PATHLEN];
    fileheader_t raw;
    FILE *fp;

    if (MB_IS_UTF8 || !STORAGE_IS_BIG5)
        return;

    bof_mailbox_set(&bof_mailbox_files, NULL);
    memset(&fh, 0, sizeof(fh));
    EXPECT_OK(bbs_create_private_message(&me, &req, &pm));
    EXPECT_STR(fh.creator_name, U8_NICK);
    EXPECT_STR(fh.name, U8_TITLE);

    // On-disk .DIR keeps exact Big5 owner and title bytes (not raw UTF-8).
    sethomedir(dir, "bob");
    memset(&raw, 0, sizeof(raw));
    fp = fopen(dir, "rb");
    EXPECT(fp != NULL);
    if (fp) {
        EXPECT_INT((int)fread(&raw, sizeof(raw), 1, fp), 1);
        fclose(fp);
    }
    EXPECT_STR(raw.owner, B5_NICK);
    EXPECT_STR(raw.title, B5_TITLE);

    memset(&stored, 0, sizeof(stored));
    EXPECT_INT(bof_site_read_posts(dir, &stored, 1, 1, NULL), 1);
    EXPECT_STR(stored.creator_name, U8_NICK);
    EXPECT_STR(stored.name, U8_TITLE);
}

int
main(void)
{
    char cmd[PATHLEN];

    if (!mkdtemp(test_dir) || chdir(test_dir) != 0) {
        perror("setup");
        return 1;
    }
    mkdir("boards", 0755);
    mkdir("boards/T", 0755);
    mkdir(BDIR, 0755);
    mkdir("home", 0755);
    mkdir("home/b", 0755);

    RUN(test_text_roundtrip);
    RUN(test_post_comment_golden);
    RUN(test_modlog_and_settings_golden);
    RUN(test_mail_golden);

    if (chdir("/") != 0)
        perror("chdir");
    snprintf(cmd, sizeof(cmd), "rm -rf '%s'", test_dir);
    if (system(cmd) != 0)
        fprintf(stderr, "could not remove %s\n", test_dir);
    return bof_test_failures ? 1 : 0;
}
