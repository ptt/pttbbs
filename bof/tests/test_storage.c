/*
 * Tests of the storage virtualization of bof.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "bbs.h"
#include "bof_storage.h"
#include "bof_test.h"
#include "records.h"

// A record whose action has a text to look for.
static bof_modlog_t *
modlog_record(bof_modlog_t *m, const char *action)
{
    bof_modlog_init(m, BOF_MODLOG_REMOVE_POST);
    strlcpy(m->action, action, sizeof(m->action));
    return m;
}

int bof_test_failures;

// A backend that records what it was asked, and fails when told.
typedef struct {
    const char *name;
    char calls[256];
    bof_error_t result;
    int modlogs;
} mock_t;

static void
called(void *ctx, const char *op)
{
    mock_t *m = (mock_t *)ctx;
    strlcat(m->calls, op, sizeof(m->calls));
    strlcat(m->calls, " ", sizeof(m->calls));
}

static bof_error_t
mock_delete_post(void *ctx, const bof_actor_t *actor GCC_UNUSED,
                 const bof_delete_post_t *req GCC_UNUSED,
                 bof_post_result_t *out)
{
    called(ctx, "delete_post");
    if (out)
        strlcpy(out->bbs_archived_path, ((mock_t *)ctx)->name,
                sizeof(out->bbs_archived_path));
    return ((mock_t *)ctx)->result;
}

static bof_error_t
mock_remove_post(void *ctx, const bof_actor_t *actor GCC_UNUSED,
                 const bof_remove_post_t *req GCC_UNUSED,
                 bof_post_result_t *out GCC_UNUSED)
{
    called(ctx, "remove_post");
    return ((mock_t *)ctx)->result;
}

static int
mock_write_modlog(void *ctx, const char *community GCC_UNUSED,
                  const bof_actor_t *actor GCC_UNUSED,
                  const char *reason GCC_UNUSED,
                  int reason_audit_only GCC_UNUSED,
                  const bof_modlog_t *m GCC_UNUSED)
{
    called(ctx, "write_modlog");
    ((mock_t *)ctx)->modlogs++;
    return 0;
}

static bof_error_t
mock_get_posts(void *ctx, const bof_get_posts_t *req GCC_UNUSED,
               bof_get_posts_response_t *out)
{
    called(ctx, "get_posts");
    out->count = 7;
    return BOF_OK;
}

// IDs as a database keeps them: post 42 is Test/M.42.A.000.
static bof_error_t
mock_get_post_id(void *ctx, const bof_post_ref_t *post GCC_UNUSED,
                 bof_post_id_t *id)
{
    called(ctx, "get_post_id");
    *id = 42;
    return BOF_OK;
}

static bof_error_t
mock_get_post_key(void *ctx, bof_post_id_t id, bof_post_key_t *key)
{
    called(ctx, "get_post_key");
    if (id != 42)
        return BOF_ERR_COULDNT_FIND_POST;
    strlcpy(key->community, "Test", sizeof(key->community));
    strlcpy(key->bbs_post_file, "M.42.A.000", sizeof(key->bbs_post_file));
    return BOF_OK;
}

static const bof_community_ops_t full_ops = {
    .name = "full",
    .get_post_id = mock_get_post_id,
    .get_post_key = mock_get_post_key,
    .delete_post = mock_delete_post,
    .remove_post = mock_remove_post,
    .write_modlog = mock_write_modlog,
    .get_posts = mock_get_posts,
};

// Without remove_post (as the files backend is without delete_comment).
static const bof_community_ops_t partial_ops = {
    .name = "partial",
    .delete_post = mock_delete_post,
    .write_modlog = mock_write_modlog,
    .get_posts = mock_get_posts,
};

static void
test_one_backend(void)
{
    mock_t a = { .name = "a" }, b = { .name = "b" };
    bof_actor_t me = { .name = "tester" };
    bof_post_result_t res;
    bof_delete_post_t req = { .post = { .community = "Test" }, .deleted = 1 };

    bof_community_reset();
    bof_community_set(&full_ops, &a);
    memset(&res, 0, sizeof(res));
    EXPECT_OK(bof_delete_post(&me, &req, &res));
    EXPECT_STR(a.calls, "delete_post ");
    EXPECT_STR(res.bbs_archived_path, "a");
    // Its error is the result.
    a.result = BOF_ERR_COULDNT_FIND_POST;
    EXPECT_INT(bof_delete_post(&me, &req, &res), BOF_ERR_COULDNT_FIND_POST);

    // Another one set replaces it: there is no fan-out to the one before.
    a.calls[0] = '\0';
    bof_community_set(&full_ops, &b);
    EXPECT_OK(bof_delete_post(&me, &req, &res));
    EXPECT_STR(a.calls, "");
    EXPECT_STR(b.calls, "delete_post ");
    EXPECT_STR(res.bbs_archived_path, "b");
}

static void
test_reads(void)
{
    mock_t a = { .name = "a" };
    bof_post_t buf[1];
    bof_get_posts_t req = { .community = "Test", .bbs_start = 1, .limit = 1 };
    bof_get_posts_response_t res = { .posts = buf };

    bof_community_reset();
    bof_community_set(&full_ops, &a);
    EXPECT_OK(bof_get_posts(&req, &res));
    EXPECT_INT(res.count, 7);
    EXPECT_STR(a.calls, "get_posts ");

    // Boards may begin with a digit (8words).
    a.calls[0] = '\0';
    req.community = "8words";
    req.bbs_dir = "boards/8/8words/.DIR";
    EXPECT_OK(bof_get_posts(&req, &res));
    EXPECT_STR(a.calls, "get_posts ");
    EXPECT_INT(is_valid_brdname("8words"), 1);
    EXPECT_INT(is_valid_existing_brdname("8words"), 1);
    // New names: 3 or more (as Lemmy), a letter or digit first; older
    // boards keep theirs.
    EXPECT_INT(is_valid_brdname("_abc"), 0);
    EXPECT_INT(is_valid_brdname("-abc"), 0);
    EXPECT_INT(is_valid_brdname("Abc"), 1);
    EXPECT_INT(is_valid_brdname("NTU-K8"), 1);
    EXPECT_INT(is_valid_brdname("F4"), 0);
    EXPECT_INT(is_valid_existing_brdname("F4"), 1);
    EXPECT_INT(is_valid_brdname("S.H.E"), 1);
    EXPECT_INT(is_valid_brdname(".SHE"), 0);
    EXPECT_INT(is_valid_existing_brdname("S.H.E"), 1);
    EXPECT_INT(is_valid_existing_brdname(".SHE"), 0);
    EXPECT_INT(is_valid_existing_brdname("A/B"), 0);
    EXPECT_INT(is_valid_existing_brdname("X"), 0);
    {
        char name[IDLEN + 1];
        brdname_community_name(name, sizeof(name), "S.H.E-Fan");
        EXPECT_STR(name, "s_h_e_fan");
    }

    // Still not a list of another board, nor a way out.
    a.calls[0] = '\0';
    req.bbs_dir = "boards/F/Fortune/.DIR";
    EXPECT_INT(bof_get_posts(&req, &res), BOF_ERR_INVALID_BODY_FIELD);
    req.community = ".8";
    req.bbs_dir = "boards/./.8/.DIR";
    EXPECT_INT(bof_get_posts(&req, &res), BOF_ERR_INVALID_BODY_FIELD);
    EXPECT_STR(a.calls, "");
}

static void
test_not_supported(void)
{
    mock_t a = { .name = "a" }, b = { .name = "b" };
    bof_actor_t me = { .name = "tester" };
    bof_modlog_t log;
    bof_post_t fh = { .bbs_post_file = "M.42.A.000" };
    bof_remove_post_t req = {
        .post = { .community = "Test", .bbs_header = &fh },
        .removed = 1,
    };

    modlog_record(&log, "remove");
    req.bbs_modlog = &log;

    // Without it: bbs_storage_not_supported, and no modlog.
    bof_community_reset();
    bof_community_set(&partial_ops, &a);
    EXPECT_INT(bof_remove_post(&me, &req, NULL),
               BOF_ERR_BBS_STORAGE_NOT_SUPPORTED);
    EXPECT_STR(a.calls, "");

    // With it: done, then the modlog.
    bof_community_set(&full_ops, &b);
    EXPECT_OK(bof_remove_post(&me, &req, NULL));
    EXPECT_STR(b.calls, "remove_post write_modlog ");
}

static void
test_ids(void)
{
    mock_t a = { .name = "a" };
    bof_post_t fh = { .bbs_post_file = "M.42.A.000" };
    bof_post_ref_t ref = { .community = "Test", .bbs_header = &fh };
    bof_post_id_t id = 0;
    bof_post_key_t key;

    bof_community_reset();
    bof_community_set(&full_ops, &a);
    EXPECT_OK(bof_bbs_get_post_id(&ref, &id));
    EXPECT_INT(id, 42);
    EXPECT_OK(bof_bbs_get_post_key(42, &key));
    EXPECT_STR(key.community, "Test");
    EXPECT_STR(key.bbs_post_file, "M.42.A.000");
    EXPECT_INT(bof_bbs_get_post_key(7, &key), BOF_ERR_COULDNT_FIND_POST);
    EXPECT_INT(bof_bbs_get_post_key(0, &key), BOF_ERR_INVALID_BODY_FIELD);
    EXPECT_STR(a.calls, "get_post_id get_post_key get_post_key ");
}

static void
test_files_by_default(void)
{
    bof_comment_response_t res;
    bof_post_t fh;
    bof_delete_comment_t req = {
        .post = {
            .community = "Test", .bbs_dir = "boards/T/Test/.DIR",
            .bbs_header = &fh,
        },
        .bbs_floor = 1, .bbs_creator = "someone", .deleted = 1,
    };

    // Nothing set: the files backend, which cannot delete comments.
    bof_community_reset();
    // pttbbs.conf names another default: set the files backend.
    if (!IS_ENABLED(BOF_DEFAULT_COMMUNITY_IS_FILES))
        bof_community_set(&bof_community_files, NULL);
    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.bbs_post_file, "M.42.A.000", sizeof(fh.bbs_post_file));
    EXPECT_INT(bof_delete_comment(NULL, &req, &res),
               BOF_ERR_BBS_STORAGE_NOT_SUPPORTED);
    // Nor do they keep revisions of their own.
    bof_comment_revision_t rev;
    bof_get_comment_revisions_t rreq = {
        .post = req.post, .bbs_floor = 1, .limit = 1,
    };
    bof_get_comment_revisions_response_t rres = { .revisions = &rev };
    EXPECT_INT(bof_get_comment_revisions(&rreq, &rres),
               BOF_ERR_BBS_STORAGE_NOT_SUPPORTED);
    rreq.bbs_floor = 0;
    EXPECT_INT(bof_get_comment_revisions(&rreq, &rres),
               BOF_ERR_INVALID_BODY_FIELD);
    EXPECT_STR(bof_community_files.name, "files");
}

// What the backends of the services do with files goes through the site.
static void
test_site_files(void)
{
    const bof_files_ops_t *f = bof_site.files;
    char copy[PATHLEN], path[PATHLEN], *text;
    int64_t size = -1, at = -1;
    size_t len = 0;

    EXPECT(!f->stat_post("sf/.DIR", "M.1.A.001", &size, &at));
    EXPECT(size == -1 && at == -1);
    EXPECT(f->copy_post("sf/.DIR", "M.1.A.001", copy) != 0);
    EXPECT(f->set_aside("sf/.DIR", "M.1.A.001") != 0);

    mkdir("sf", 0755);
    mkdir("sf/dir", 0755);
    f->post_path(path, "sf/.DIR", "M.1.A.001");
    EXPECT_INT(f->write_text(path, "a\0b\n", 4), 0);
    EXPECT(f->write_text("sf/none/x", "a", 1) != 0);
    EXPECT(f->stat_post("sf/.DIR", "M.1.A.001", &size, &at));
    EXPECT_INT(size, 4);
    EXPECT(at > 0);
    EXPECT(!f->stat_post("sf/.DIR", "dir", NULL, NULL));

    // Whole, or not at all.
    text = f->read_text(path, 4, &len);
    EXPECT(text && len == 4 && memcmp(text, "a\0b\n", 5) == 0);
    free(text);
    EXPECT(f->read_text(path, 3, &len) == NULL);
    EXPECT(f->read_text("sf/dir", 0, &len) == NULL);

    // The copy is apart from the post.
    EXPECT_INT(f->copy_post("sf/.DIR", "M.1.A.001", copy), 0);
    EXPECT_INT(f->append_text(copy, "%s", "note"), 0);
    EXPECT_INT(dashs(copy), 8);
    EXPECT_INT(dashs(path), 4);
    f->drop_text(copy);
    EXPECT(!dashf(copy));

    // Put aside, then back over what took its place, or gone.
    EXPECT_INT(f->set_aside("sf/.DIR", "M.1.A.001"), 0);
    EXPECT(!dashf(path));
    EXPECT_INT(f->write_text(path, "new", 3), 0);
    f->end_aside("sf/.DIR", "M.1.A.001", 1);
    EXPECT_INT(dashs(path), 4);
    EXPECT_INT(f->set_aside("sf/.DIR", "M.1.A.001"), 0);
    f->end_aside("sf/.DIR", "M.1.A.001", 0);
    EXPECT(!dashf(path));
    EXPECT_INT(f->write_text(path, "", 0), 0);
    f->drop_post("sf/.DIR", "M.1.A.001");
    EXPECT(!dashf(path));
}

int
main(void)
{
    char dir[] = "/tmp/bof_test_XXXXXX", cmd[PATHLEN];

    // What backends could not keep in step goes to BOF_STORAGE_LOG, under
    // log/.
    if (!mkdtemp(dir) || chdir(dir) != 0) {
        perror("setup");
        return 1;
    }
    mkdir("log", 0755);
    RUN(test_one_backend);
    RUN(test_reads);
    RUN(test_not_supported);
    RUN(test_ids);
    RUN(test_files_by_default);
    RUN(test_site_files);
    bof_community_reset();
    snprintf(cmd, sizeof(cmd), "rm -rf '%s'", dir);
    if (system(cmd) != 0)
        fprintf(stderr, "could not remove %s\n", dir);
    return bof_test_report();
}
