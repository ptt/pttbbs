/*
 * Tests of the private messages (mails) of bof, with the files backend.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "bbs.h"
#include "bof_test.h"
#include "records.h"

int bof_test_failures;

static char test_dir[] = "/tmp/bof_test_mail.XXXXXX";

static int
nmails(const char *mailbox)
{
    char dir[PATHLEN];
    sethomedir(dir, mailbox);
    return get_num_records(dir, sizeof(fileheader_t));
}

static bof_post_t
mail_at(const char *mailbox, int index)
{
    char dir[PATHLEN];
    bof_post_t fh;
    memset(&fh, 0, sizeof(fh));
    sethomedir(dir, mailbox);
    bof_site_read_posts(dir, &fh, index, 1, NULL);
    return fh;
}

static void
test_create(void)
{
    bof_actor_t me = { .name = "alice" };
    bof_post_t fh;
    bof_private_message_t pm = { .bbs_header = &fh };
    bof_create_private_message_t req = {
        .recipient = "bob", .content = "hello\n", .content_len = 6,
        .bbs_title = "hi",
    };

    EXPECT_OK(bof_create_private_message(&me, &req, &pm));
    EXPECT_INT(nmails("bob"), 1);
    EXPECT_STR(fh.creator_name, "alice");
    EXPECT_STR(fh.name, "hi");
    EXPECT_STR(pm.creator, "alice");
    EXPECT_STR(pm.recipient, "bob");
    EXPECT(dashf(pm.bbs_path));
    EXPECT_INT(dashs(pm.bbs_path), 6);

    // A saved copy, in the sender's mailbox.
    bof_private_message_ref_t orig = { .bbs_mailbox = "bob",
                                       .bbs_filename = fh.bbs_post_file };
    bof_post_t cfh;
    bof_private_message_t copy = { .bbs_header = &cfh };
    bof_create_private_message_t creq = {
        .recipient = "alice", .bbs_copy_of = &orig, .bbs_title = "(bob) hi",
        .bbs_owner = "<<memo>>", .bbs_recipient = "bob",
        .bbs_filemode = FILE_READ,
    };
    EXPECT_OK(bof_create_private_message(&me, &creq, &copy));
    EXPECT_INT(nmails("alice"), 1);
    EXPECT_INT(dashs(copy.bbs_path), 6);
    EXPECT(cfh.bbs_modes & FILE_READ);
    EXPECT_STR(copy.recipient, "bob");

    req.recipient = "no/one";
    EXPECT_INT(bof_create_private_message(&me, &req, NULL),
               BOF_ERR_COULDNT_FIND_PERSON);
}

static void
test_modes(void)
{
    bof_actor_t me = { .name = "bob" };
    bof_post_t fh = mail_at("bob", 1);
    bof_private_message_ref_t ref = { .bbs_mailbox = "bob",
                                      .bbs_filename = fh.bbs_post_file,
                                      .bbs_index = 1 };

    EXPECT(!(fh.bbs_modes & FILE_READ));
    EXPECT_OK(bof_mark_private_message_as_read(&me, &ref, 1));
    EXPECT(mail_at("bob", 1).bbs_modes & FILE_READ);
    EXPECT_OK(bof_bbs_set_private_message_modes(&me, &ref, FILE_MARKED, 0,
                                                &fh));
    EXPECT(fh.bbs_modes & FILE_MARKED);
    EXPECT(mail_at("bob", 1).bbs_modes & FILE_MARKED);

    // A stale index: found by its name.
    ref.bbs_index = 5;
    EXPECT_OK(bof_bbs_set_private_message_modes(&me, &ref, 0, FILE_MARKED,
                                                NULL));
    EXPECT(!(mail_at("bob", 1).bbs_modes & FILE_MARKED));

    ref.bbs_filename = "M.1.A.000";
    EXPECT_INT(bof_mark_private_message_as_read(&me, &ref, 1),
               BOF_ERR_COULDNT_FIND_PRIVATE_MESSAGE);
}

static void
test_edit(void)
{
    bof_actor_t me = { .name = "bob" };
    bof_post_t fh = mail_at("bob", 1);
    bof_edit_private_message_t req = {
        .private_message = { .bbs_mailbox = "bob",
                             .bbs_filename = fh.bbs_post_file },
        .content = "edited\n", .content_len = 7, .bbs_title = "new",
    };
    char path[PATHLEN];

    EXPECT_OK(bof_edit_private_message(&me, &req));
    sethomefile(path, "bob", fh.bbs_post_file);
    EXPECT_INT(dashs(path), 7);
    fh = mail_at("bob", 1);
    EXPECT_STR(fh.name, "new");
}

static int
select_all(const bof_post_t *fh GCC_UNUSED, int index GCC_UNUSED,
           void *ctx GCC_UNUSED)
{
    return 1;
}

static void
test_delete(void)
{
    bof_actor_t me = { .name = "bob" };
    bof_create_private_message_t req = {
        .recipient = "bob", .content = "x\n", .content_len = 2,
        .bbs_title = "more",
    };
    int deleted = 0;

    EXPECT_OK(bof_create_private_message(&me, &req, NULL));
    EXPECT_OK(bof_create_private_message(&me, &req, NULL));
    EXPECT_INT(nmails("bob"), 3);

    bof_post_t fh = mail_at("bob", 1);
    bof_private_message_ref_t ref = { .bbs_mailbox = "bob",
                                      .bbs_filename = fh.bbs_post_file,
                                      .bbs_index = 1 };
    EXPECT_INT(bof_delete_private_message(&me, &ref, 0),
               BOF_ERR_COULDNT_FIND_PRIVATE_MESSAGE);
    EXPECT_OK(bof_delete_private_message(&me, &ref, 1));
    EXPECT_INT(nmails("bob"), 2);

    // Marked mails are kept.
    fh = mail_at("bob", 1);
    ref.bbs_filename = fh.bbs_post_file;
    EXPECT_OK(bof_bbs_set_private_message_modes(&me, &ref, FILE_MARKED, 0,
                                                NULL));
    EXPECT_OK(bof_bbs_delete_private_messages(&me, "bob", FILE_MARKED,
                                              select_all, NULL, NULL,
                                              &deleted));
    EXPECT_INT(deleted, 1);
    EXPECT_INT(nmails("bob"), 1);
}

static void
test_list_and_restore(void)
{
    bof_actor_t me = { .name = "bob" };
    bof_create_private_message_t req = {
        .recipient = "bob", .content = "back\n", .content_len = 5,
        .bbs_title = "lost",
    };
    bof_post_t fhs[4], fh;
    bof_private_message_t pms[4];
    bof_get_private_messages_t list = { .bbs_mailbox = "bob", .limit = 4 };
    int count = 0, total = 0, i;
    char path[PATHLEN];

    for (i = 0; i < 4; i++)
        pms[i].bbs_header = &fhs[i];
    EXPECT_OK(bof_create_private_message(&me, &req, NULL));
    EXPECT_OK(bof_get_private_messages(&list, pms, &count, &total));
    EXPECT_INT(count, 2);
    EXPECT_INT(total, 2);
    EXPECT_STR(fhs[1].name, "lost");
    EXPECT_STR(pms[1].creator, "bob");
    EXPECT_STR(pms[1].recipient, "bob");
    EXPECT_INT(pms[1].bbs_bytes, 5);
    EXPECT(!pms[1].read && !pms[1].deleted && pms[1].published > 0);
    bof_private_message_ref_t first = { .bbs_mailbox = "bob",
                                        .bbs_filename = fhs[0].bbs_post_file };
    EXPECT_OK(bof_mark_private_message_as_read(&me, &first, 1));
    list.unread_only = 1;
    EXPECT_OK(bof_get_private_messages(&list, pms, &count, &total));
    EXPECT_INT(total, 1);
    list.unread_only = 0;

    fh = fhs[1];
    bof_private_message_ref_t ref = { .bbs_mailbox = "bob",
                                      .bbs_filename = fh.bbs_post_file };
    EXPECT_OK(bof_delete_private_message(&me, &ref, 1));
    EXPECT_INT(nmails("bob"), 1);

    // The trash: the time capsule, the last deleted first.
    list.bbs_trash = 1;
    EXPECT_OK(bof_get_private_messages(&list, pms, &count, &total));
    EXPECT_INT(total, 3);
    EXPECT_STR(fhs[0].bbs_post_file, fh.bbs_post_file);
    EXPECT(pms[0].deleted && pms[0].bbs_deleted_at > 0);
    EXPECT_STR(pms[0].bbs_path, "");
    snprintf(path, sizeof(path), "tmp/trash.%d", (int)getpid());
    EXPECT_OK(bof_bbs_get_private_message_file(&ref, path));
    EXPECT(dashs(path) > 5);
    unlink(path);

    EXPECT_OK(bof_delete_private_message(&me, &ref, 0));
    EXPECT_INT(nmails("bob"), 2);
    fh = mail_at("bob", 2);
    EXPECT_STR(fh.bbs_post_file, ref.bbs_filename);
    EXPECT_STR(fh.name, "lost");
    EXPECT(fh.bbs_modes & FILE_READ);
    sethomefile(path, "bob", fh.bbs_post_file);
    EXPECT(dashs(path) > 5);
    // Back, so not in the trash nor restored twice.
    EXPECT_OK(bof_get_private_messages(&list, pms, &count, &total));
    EXPECT_INT(total, 2);
    EXPECT_INT(bof_delete_private_message(&me, &ref, 0),
               BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE);

    // Deleted again: its last revision.
    EXPECT_OK(bof_delete_private_message(&me, &ref, 1));
    EXPECT_OK(bof_get_private_messages(&list, pms, &count, &total));
    EXPECT_INT(total, 3);
    EXPECT_STR(fhs[0].bbs_post_file, ref.bbs_filename);
    list.offset = 1;
    list.limit = 1;
    EXPECT_OK(bof_get_private_messages(&list, pms, &count, &total));
    EXPECT_INT(count, 1);
    EXPECT_INT(total, 3);
    EXPECT(strcmp(fhs[0].bbs_post_file, ref.bbs_filename) != 0);

    // The counts: of .DIR and its time capsule.
    int mails = -1, unread = -1, trash = -1;
    EXPECT_OK(bof_bbs_get_mailbox_counts("bob", &mails, &unread, &trash));
    EXPECT_INT(mails, nmails("bob"));
    EXPECT_INT(unread, 0);
    EXPECT_INT(trash, 3);
    EXPECT_OK(bof_bbs_get_mailbox_counts("nobody", &mails, NULL, NULL));
    EXPECT_INT(mails, 0);
    EXPECT_INT(bof_bbs_get_mailbox_counts("a/b", &mails, NULL, NULL),
               BOF_ERR_INVALID_BODY_FIELD);
}

static void
test_mail_to(void)
{
    bof_bbs_mail_t m;
    FILE *fp = bof_bbs_mail_begin(&m);

    EXPECT(fp != NULL);
    if (!fp)
        return;
    fputs("report\n", fp);
    // No such account in the (empty) cache of accounts.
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
    mkdir("home/a", 0755);
    mkdir("home/b", 0755);
    mkdir("home/c", 0755);
    mkdir("tmp", 0755);
    SHM = calloc(1, sizeof(SHM_t));
    bof_mailbox_set(&bof_mailbox_files, NULL);

    RUN(test_create);
    RUN(test_modes);
    RUN(test_edit);
    RUN(test_delete);
    RUN(test_list_and_restore);
    RUN(test_mail_to);

    free(SHM);
    SHM = NULL;
    char cmd[PATHLEN];
    snprintf(cmd, sizeof(cmd), "rm -rf '%s'", test_dir);
    if (system(cmd) != 0)
        fprintf(stderr, "could not remove %s\n", test_dir);
    return bof_test_report();
}
