/*
 * Tests of the private messages (mails) of bof: what it checks and fills in
 * before the backend, which is a fake one here.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "bbs.h"
#include "bof_test.h"
#include "records.h"

int bof_test_failures;

static char test_dir[] = "/tmp/bof_test_mail.XXXXXX";

// What the backend was asked last.
static struct {
    int calls;
    char recipient[32], owner[32], creator[32], to[32], title[64];
    char content[64], file[32];
} got;

static bof_error_t
fake_create(void *ctx GCC_UNUSED, const bof_actor_t *actor GCC_UNUSED,
            const bof_create_private_message_t *req,
            bof_private_message_t *out)
{
    memset(got.content, 0, sizeof(got.content));
    got.calls++;
    strlcpy(got.recipient, req->recipient, sizeof(got.recipient));
    strlcpy(got.owner, req->bbs_owner, sizeof(got.owner));
    strlcpy(got.creator, req->bbs_creator, sizeof(got.creator));
    strlcpy(got.to, req->bbs_recipient, sizeof(got.to));
    strlcpy(got.title, req->bbs_title, sizeof(got.title));
    if (req->content && req->content_len < sizeof(got.content))
        memcpy(got.content, req->content, req->content_len);
    if (out)
        EXPECT_INT(out->id, 0);
    return BOF_OK;
}

static bof_error_t
fake_mark_read(void *ctx GCC_UNUSED, const bof_actor_t *actor GCC_UNUSED,
               const bof_private_message_ref_t *pm, int read GCC_UNUSED)
{
    got.calls++;
    strlcpy(got.file, pm->bbs_filename, sizeof(got.file));
    return BOF_OK;
}

static bof_error_t
fake_get_file(void *ctx GCC_UNUSED, const bof_private_message_ref_t *pm,
              const char *path)
{
    FILE *fp = fopen(path, "w");

    got.calls++;
    if (!fp)
        return BOF_ERR_COULDNT_FIND_PRIVATE_MESSAGE;
    fputs(pm->bbs_filename, fp);
    fclose(fp);
    return BOF_OK;
}

static const bof_mailbox_ops_t fake = {
    .create_private_message = fake_create,
    .mark_private_message_as_read = fake_mark_read,
    .get_private_message_file = fake_get_file,
};

static void
test_create(void)
{
    bof_actor_t me = { .name = "alice" };
    bof_private_message_t pm = { .id = 5 };
    bof_create_private_message_t req = {
        .recipient = "bob", .content = "hello\n", .content_len = 6,
        .bbs_title = "hi",
    };

    EXPECT_OK(bof_create_private_message(&me, &req, &pm));
    EXPECT_STR(got.recipient, "bob");
    EXPECT_STR(got.owner, "alice");
    EXPECT_STR(got.creator, "alice");
    EXPECT_STR(got.to, "bob");
    EXPECT_STR(got.content, "hello\n");

    // A saved copy, in the sender's mailbox.
    bof_private_message_ref_t orig = { .bbs_mailbox = "bob",
                                       .bbs_filename = "M.1.A.001" };
    bof_create_private_message_t creq = {
        .recipient = "alice", .bbs_copy_of = &orig, .bbs_title = "(bob) hi",
        .bbs_owner = "<<memo>>", .bbs_recipient = "bob",
    };
    EXPECT_OK(bof_create_private_message(&me, &creq, NULL));
    EXPECT_STR(got.recipient, "alice");
    EXPECT_STR(got.owner, "<<memo>>");
    EXPECT_STR(got.to, "bob");

    // Refused before the backend.
    got.calls = 0;
    orig.bbs_filename = "../M.1.A.001";
    EXPECT_INT(bof_create_private_message(&me, &creq, NULL),
               BOF_ERR_INVALID_BODY_FIELD);
    req.recipient = "no/one";
    EXPECT_INT(bof_create_private_message(&me, &req, NULL),
               BOF_ERR_COULDNT_FIND_PERSON);
    req.recipient = "bob";
    req.content = NULL;
    EXPECT_INT(bof_create_private_message(&me, &req, NULL),
               BOF_ERR_INVALID_BODY_FIELD);
    EXPECT_INT(got.calls, 0);
}

static void
test_refs(void)
{
    static const char * const bad[] = { "", ".DIR", "a/b" };
    bof_actor_t me = { .name = "bob" };
    bof_private_message_ref_t ref = { .bbs_mailbox = "bob",
                                      .bbs_filename = "M.1.A.001" };
    int mails = -1;

    EXPECT_OK(bof_mark_private_message_as_read(&me, &ref, 1));
    EXPECT_STR(got.file, "M.1.A.001");
    // What the backend does not have.
    EXPECT_INT(bof_delete_private_message(&me, &ref, 1),
               BOF_ERR_BBS_STORAGE_NOT_SUPPORTED);

    got.calls = 0;
    for (size_t i = 0; i < ARRAY_SIZE(bad); i++) {
        ref.bbs_filename = bad[i];
        EXPECT_INT(bof_mark_private_message_as_read(&me, &ref, 1),
                   BOF_ERR_INVALID_BODY_FIELD);
        EXPECT_INT(bof_delete_private_message(&me, &ref, 1),
                   BOF_ERR_INVALID_BODY_FIELD);
    }
    EXPECT_INT(bof_bbs_get_mailbox_counts("a/b", &mails, NULL, NULL),
               BOF_ERR_INVALID_BODY_FIELD);
    EXPECT_INT(mails, 0);
    EXPECT_INT(got.calls, 0);
}

static void
test_find_record(void)
{
    char dir[PATHLEN];
    fileheader_t fh;
    bof_post_t post;
    bof_private_message_ref_t ref = { .bbs_mailbox = "bob",
                                      .bbs_filename = "M.2.A.000",
                                      .bbs_index = 2 };

    sethomedir(dir, "bob");
    for (int i = 1; i <= 3; i++) {
        memset(&fh, 0, sizeof(fh));
        snprintf(fh.filename, sizeof(fh.filename), "M.%d.A.000", i);
        EXPECT(append_fileheader(dir, &fh) >= 0);
    }
    EXPECT_INT(bof_find_mail_record(&ref, dir, sizeof(dir), &post), 2);
    // A stale index: found by its name.
    ref.bbs_index = 5;
    EXPECT_INT(bof_find_mail_record(&ref, dir, sizeof(dir), &post), 2);
    EXPECT_STR(post.bbs_post_file, "M.2.A.000");
    ref.bbs_filename = "M.4.A.000";
    EXPECT_INT(bof_find_mail_record(&ref, dir, sizeof(dir), &post), 0);
}

static void
test_path(void)
{
    char path[PATHLEN], want[PATHLEN];
    bof_private_message_ref_t ref = { .bbs_mailbox = "bob",
                                      .bbs_filename = "M.1.A.000" };
    int shared = -1;
    FILE *fp;

    // Not in the cache: a copy of the caller's own.
    EXPECT_OK(bof_bbs_private_message_path(&ref, path, sizeof(path), &shared));
    EXPECT_INT(shared, 0);
    EXPECT_INT(dashs(path), 9);
    unlink(path);

    sethomefile(want, "bob", ref.bbs_filename);
    if ((fp = fopen(want, "w"))) {
        fputs("x", fp);
        fclose(fp);
    }
    EXPECT_OK(bof_bbs_private_message_path(&ref, path, sizeof(path), &shared));
    EXPECT_INT(shared, 1);
    EXPECT_STR(path, want);
}

static void
test_mail_end(void)
{
    bof_actor_t me = { .name = "alice" };
    bof_create_private_message_t req = { .recipient = "bob",
                                         .bbs_title = "t" };
    bof_bbs_mail_t m;
    FILE *fp = bof_bbs_mail_begin(&m);

    EXPECT(fp != NULL);
    if (!fp)
        return;
    fputs("report\n", fp);
    EXPECT_OK(bof_bbs_mail_end(&m, &me, &req, NULL));
    EXPECT_STR(got.content, "report\n");
    EXPECT(m.fp == NULL && m.text == NULL);

    // No such account in the (empty) cache of accounts.
    if (!(fp = bof_bbs_mail_begin(&m)))
        return;
    fputs("report\n", fp);
    EXPECT_INT(bof_bbs_mail_to(&m, "carol", "[sys]", "t", 0), -1);
    EXPECT(m.fp == NULL && m.text == NULL);
}

int
main(void)
{
    if (!mkdtemp(test_dir) || chdir(test_dir) != 0) {
        perror("setup");
        return 1;
    }
    mkdir("home", 0755);
    mkdir("home/b", 0755);
    mkdir("home/b/bob", 0755);
    mkdir("tmp", 0755);
    SHM = calloc(1, sizeof(SHM_t));
    bof_mailbox_set(&fake, NULL);

    RUN(test_create);
    RUN(test_refs);
    RUN(test_find_record);
    RUN(test_path);
    RUN(test_mail_end);

    free(SHM);
    SHM = NULL;
    char cmd[PATHLEN];
    snprintf(cmd, sizeof(cmd), "rm -rf '%s'", test_dir);
    if (system(cmd) != 0)
        fprintf(stderr, "could not remove %s\n", test_dir);
    return bof_test_report();
}
