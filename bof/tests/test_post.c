/*
 * Tests of the posts of bof, kept in the files of a board.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "bbs.h"
#include "bof_test.h"
#include "records.h"
#include <signal.h>
#include <sys/socket.h>
#include <sys/un.h>
#include <sys/wait.h>

// A record whose action has a text to look for.
static bof_modlog_t *
modlog_record(bof_modlog_t *m, const char *action)
{
    bof_modlog_init(m, BOF_MODLOG_REMOVE_POST);
    strlcpy(m->action, action, sizeof(m->action));
    return m;
}

void rdmk_set_socket(const char *path);  // bof_int.h

int bof_test_failures;

#define BOARD "Test"
#define BDIR "boards/T/" BOARD
#define DIRPATH BDIR "/.DIR"

static void
make_post(const char *filename, const char *owner, const char *title,
          int filemode)
{
    bof_post_t fh;
    char path[PATHLEN];
    FILE *fp;

    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.bbs_post_file, filename, sizeof(fh.bbs_post_file));
    strlcpy(fh.creator_name, owner, sizeof(fh.creator_name));
    strlcpy(fh.name, title, sizeof(fh.name));
    strlcpy(fh.bbs_date, " 1/01", sizeof(fh.bbs_date));
    fh.bbs_modes = filemode;
    snprintf(path, sizeof(path), BDIR "/%s", filename);
    fp = fopen(path, "w");
    fprintf(fp, "the content of %s\n", filename);
    fclose(fp);
    fp = fopen(DIRPATH, "a");
    write_records(fp, &fh, 1);
    fclose(fp);
}

static int
read_dir(bof_post_t *recs, int max)
{
    FILE *fp = fopen(DIRPATH, "r");
    int n;

    if (!fp)
        return 0;
    n = read_records(fp, recs, max);
    fclose(fp);
    return n;
}

static int
exists(const char *path)
{
    return access(path, F_OK) == 0;
}

static char test_dir[] = "/tmp/bof_test_XXXXXX";

static void
cleanup(void)
{
    char cmd[PATHLEN];
    snprintf(cmd, sizeof(cmd), "rm -rf '%s'", test_dir);
    if (system(cmd) != 0)
        fprintf(stderr, "could not remove %s\n", test_dir);
}

static void
setup(void)
{
    const char *dir = mkdtemp(test_dir);

    if (!dir || chdir(dir) != 0) {
        perror("setup");
        exit(1);
    }
    mkdir("boards", 0755);
    mkdir("boards/T", 0755);
    mkdir(BDIR, 0755);
    make_post("M.1700000001.A.001", "alice", "first", 0);
    make_post("M.1700000002.A.002", "bob", "second", 0);
    make_post("M.1700000003.A.003", "carol", "third", 0);
    make_post("M.1700000004.A.004", "dave", "fourth", 0);
}

static bof_post_ref_t
ref(bof_post_t *recs, int index)
{
    bof_post_ref_t r = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_index = index,
        .bbs_header = &recs[index - 1],
    };
    return r;
}

static void
test_delete_post(void)
{
    bof_post_t recs[8];
    bof_actor_t alice = { .name = "alice", .from = "127.0.0.1" };
    bof_post_result_t res;

    EXPECT_INT(read_dir(recs, 8), 4);
    // The creator deletes the first post: its record is dropped, and its
    // content archived with who deleted it.
    bof_delete_post_t req = { .post = ref(recs, 1), .deleted = 1 };
    EXPECT_OK(bof_delete_post(&alice, &req, &res));
    EXPECT_INT(res.bbs_content_result, DELETE_FILE_CONTENT_SUCCESS);
    EXPECT_INT(res.bbs_record_kept, 0);
    EXPECT(!exists(BDIR "/M.1700000001.A.001"));
    EXPECT(res.bbs_archived_path[0] && exists(res.bbs_archived_path));
    if (res.bbs_archived_path[0]) {
        char buf[512] = "";
        FILE *fp = fopen(res.bbs_archived_path, "r");
        size_t n = fp ? fread(buf, 1, sizeof(buf) - 1, fp) : 0;
        buf[n] = 0;
        if (fp)
            fclose(fp);
        EXPECT(strstr(buf, "the content of M.1700000001.A.001") != NULL);
        EXPECT(strstr(buf, "Deleted by: alice (127.0.0.1)") != NULL);
    }
    EXPECT_INT(read_dir(recs, 8), 3);
    EXPECT_STR(recs[0].bbs_post_file, "M.1700000002.A.002");

    // A stale position: the record there is another post.
    bof_post_t stale = recs[1];
    bof_post_ref_t r = ref(recs, 1);
    r.bbs_header = &stale;
    bof_delete_post_t again = { .post = r, .deleted = 1 };
    EXPECT_INT(bof_delete_post(&alice, &again, &res),
               BOF_ERR_COULDNT_FIND_POST);
    bof_delete_post_t restore = { .post = ref(recs, 1), .deleted = 0 };
    EXPECT_INT(bof_delete_post(&alice, &restore, &res),
               BOF_ERR_INVALID_BODY_FIELD);
    EXPECT_INT(read_dir(recs, 8), 3);
}

static void
test_remove_post(void)
{
    bof_post_t recs[8];
    bof_actor_t mod = { .name = "sysop", .from = "127.0.0.1" };
    bof_post_result_t res;

    EXPECT_INT(read_dir(recs, 8), 3);
    // A moderator removes bob's post, keeping its record as a tombstone.
    bof_remove_post_t req = {
        .post = ref(recs, 1), .removed = 1, .reason = "spam",
        .bbs_keep_record = 1,
    };
    EXPECT_OK(bof_remove_post(&mod, &req, &res));
    EXPECT_INT(res.bbs_record_kept, 1);
    EXPECT_INT(read_dir(recs, 8), 3);
    EXPECT(strncmp(recs[0].bbs_post_file, FN_SAFEDEL, strlen(FN_SAFEDEL)) == 0);
    EXPECT_STR(recs[0].creator_name, "-");
    EXPECT_STR(recs[0].name, STR_SAFEREMOVE_TITLE " <bob>");
    EXPECT(!exists(BDIR "/M.1700000002.A.002"));
    EXPECT(res.bbs_archived_path[0] && exists(res.bbs_archived_path));

    // With a title of the moderator's.
    bof_remove_post_t titled = {
        .post = ref(recs, 2), .removed = 1, .bbs_keep_record = 1,
        .bbs_title = "custom",
    };
    EXPECT_OK(bof_remove_post(&mod, &titled, &res));
    EXPECT_INT(read_dir(recs, 8), 3);
    EXPECT_STR(recs[1].name, "custom");

    // Without a reason: only that it was removed, and whose it was.
    bof_remove_post_t plain = {
        .post = ref(recs, 3), .removed = 1, .bbs_keep_record = 1,
    };
    EXPECT_OK(bof_remove_post(&mod, &plain, &res));
    EXPECT_INT(read_dir(recs, 8), 3);
    EXPECT_STR(recs[2].name, STR_SAFEREMOVE_TITLE " <dave>");
}

static void
test_edit_post(void)
{
    bof_post_t recs[8], updated;
    bof_actor_t me = { .name = "sysop" };
    bof_post_response_t res = { .bbs_header = &updated };
    int32_t money = 0;

    EXPECT_INT(read_dir(recs, 8), 3);
    // The tombstones of the earlier tests are at 1..3: use the second
    // set of posts made here.
    make_post("M.1700000005.A.005", "frank", "to edit", 0);
    EXPECT_INT(read_dir(recs, 8), 4);
    bof_edit_post_t req = {
        .post = ref(recs, 4), .name = "edited", .bbs_modified = 1700000099,
        .bbs_money = &money,
    };
    EXPECT_OK(bof_edit_post(&me, &req, &res));
    EXPECT_STR(updated.name, "edited");
    EXPECT_STR(updated.creator_name, "frank");   // the author stays
    EXPECT_INT(updated.updated_at, 1700000099);
    EXPECT_INT(read_dir(recs, 8), 4);
    EXPECT_STR(recs[3].name, "edited");
    EXPECT_STR(recs[3].bbs_date, " 1/01");   // unchanged

    // Marks: set and clear filemode bits.
    bof_bbs_set_post_modes_t mark = {
        .post = ref(recs, 4), .enable = FILE_MARKED | FILE_SOLVED,
    };
    EXPECT_OK(bof_bbs_set_post_modes(&me, &mark, &res));
    EXPECT_INT(updated.bbs_modes, FILE_MARKED | FILE_SOLVED);
    bof_bbs_set_post_modes_t unmark = {
        .post = ref(recs, 4), .disable = FILE_SOLVED,
    };
    EXPECT_OK(bof_bbs_set_post_modes(&me, &unmark, &res));
    EXPECT_INT(read_dir(recs, 8), 4);
    EXPECT_INT(recs[3].bbs_modes, FILE_MARKED);
    bof_bbs_set_post_modes_t none = { .post = ref(recs, 4) };
    EXPECT_INT(bof_bbs_set_post_modes(&me, &none, &res),
               BOF_ERR_INVALID_BODY_FIELD);

    // A stale record.
    bof_post_t other = recs[0];
    bof_post_ref_t r = ref(recs, 4);
    r.bbs_header = &other;
    bof_edit_post_t stale = { .post = r, .name = "x" };
    EXPECT_INT(bof_edit_post(&me, &stale, &res), BOF_ERR_COULDNT_FIND_POST);

    // The whole counts are kept, past MAX_DISPLAY_SCORE (the list caps it).
    fileheader_t changed;
    EXPECT_INT(bof_files_modify_record(DIRPATH, 4, "M.1700000005.A.005", 0,
                                       NULL, NULL, NULL, MAX_DISPLAY_SCORE + 7,
                                       2, NULL, 0, 0, &changed), 0);
    EXPECT_INT(changed.upvote, MAX_DISPLAY_SCORE + 7);
    EXPECT_INT(changed.downvote, 2);
    EXPECT_INT(FHDR_SCORE(&changed), MAX_DISPLAY_SCORE + 5);
    // ... each within its int16_t.
    EXPECT_INT(bof_files_modify_record(DIRPATH, 4, "M.1700000005.A.005", 0,
                                       NULL, NULL, NULL, 100000, 0,
                                       NULL, 0, 0, &changed), 0);
    EXPECT_INT(changed.upvote, INT16_MAX);
    EXPECT_INT(bof_files_modify_record(DIRPATH, 4, "M.1700000005.A.005", 0,
                                       NULL, NULL, NULL,
                                       MAX_DISPLAY_SCORE + 2 - INT16_MAX, 0,
                                       NULL, 0, 0, &changed), 0);
    EXPECT_INT(FHDR_SCORE(&changed), MAX_DISPLAY_SCORE);
}

static char *slurp(const char *path, char *buf, size_t sz);
static void spit(const char *path, const char *text);

// A line that a text of bof_strings.h makes, after before.
static const char *
text_line(const char *before, const char *text)
{
    static char buf[4][512];
    static int i;
    char *p = buf[i++ % 4];

    snprintf(p, sizeof(buf[0]), "%s%s\n", before, text);
    return p;
}

#define HIDDEN_BODY text_line("", bof_str_hidden_body)

// The posts of test_hide_kept().
static int
select_161_to_163(const bof_post_t *fh, int index GCC_UNUSED,
                  void *ctx GCC_UNUSED)
{
    return strncmp(fh->bbs_post_file + 2, "170000016", 9) == 0;
}

// Hiding keeps the content as a revision, also of a post without a file;
// hidden posts are kept.
static void
test_hide_kept(void)
{
    bof_post_t recs[64], updated;
    bof_actor_t me = { .name = "sysop" };
    bof_post_response_t res = { .bbs_header = &updated };
    char buf[512], rev[PATHLEN];
    int n;

    make_post("M.1700000161.A.161", "pat", "locked", 0);
    spit(BDIR "/M.1700000161.A.161",
         STR_AUTHOR1 " pat (P) " STR_POST1 " " BOARD "\n"
         "title: locked\n\nsecret\n");
    make_post("M.1700000162.A.162", "pat", "no content", 0);
    unlink(BDIR "/M.1700000162.A.162");
    make_post("M.1700000163.A.163", "pat", "plain", 0);
    n = read_dir(recs, 64);

    bof_bbs_hide_post_t hide = { .post = ref(recs, n - 2), .hidden = 1 };
    EXPECT_OK(bof_bbs_hide_post(&me, &hide, &res));
    EXPECT_STR(updated.bbs_post_file, "M.1700000161.A.161");
    EXPECT(updated.bbs_modes & FILE_HIDE);
    // The header stays.
    EXPECT_STR(slurp(BDIR "/M.1700000161.A.161", buf, sizeof(buf)),
               text_line(STR_AUTHOR1 " pat (P) " STR_POST1 " " BOARD "\n"
                         "title: locked\n\n", bof_str_hidden_body));
    EXPECT_INT(timecapsule_get_max_revision_number(BDIR "/M.1700000161.A.161"), 1);
    EXPECT(timecapsule_get_by_revision(BDIR "/M.1700000161.A.161", 1, rev,
                                       sizeof(rev)));
    EXPECT(strstr(slurp(rev, buf, sizeof(buf)), "secret") != NULL);
    hide.post = ref(recs, n - 1);
    EXPECT_OK(bof_bbs_hide_post(&me, &hide, &res));
    EXPECT_STR(slurp(BDIR "/M.1700000162.A.162", buf, sizeof(buf)), HIDDEN_BODY);
    hide.post = ref(recs, n);
    EXPECT_OK(bof_bbs_hide_post(&me, &hide, &res));
    EXPECT_STR(slurp(BDIR "/M.1700000163.A.163", buf, sizeof(buf)), HIDDEN_BODY);

    // Not deleted, removed or purged while hidden.
    n = read_dir(recs, 64);
    bof_post_result_t out;
    bof_delete_post_t del = { .post = ref(recs, n), .deleted = 1 };
    EXPECT_INT(bof_delete_post(&me, &del, &out), BOF_ERR_LOCKED);
    bof_remove_post_t rm = { .post = ref(recs, n), .removed = 1 };
    EXPECT_INT(bof_remove_post(&me, &rm, &out), BOF_ERR_LOCKED);
    bof_purge_posts_t purge = {
        .community = BOARD, .bbs_dir = DIRPATH,
        .bbs_selected = select_161_to_163,
    };
    int purged = -1;
    EXPECT_OK(bof_purge_posts(&me, &purge, &purged));
    EXPECT_INT(purged, 0);
    EXPECT_INT(read_dir(recs, 64), n);

    // Shown again: the content comes back from the time capsule.
    bof_bbs_hide_post_t show = { .post = ref(recs, n - 2), .hidden = 0 };
    EXPECT_OK(bof_bbs_hide_post(&me, &show, &res));
    EXPECT(!(updated.bbs_modes & FILE_HIDE));
    EXPECT(strstr(slurp(BDIR "/M.1700000161.A.161", buf, sizeof(buf)),
                  "secret") != NULL);
    EXPECT_INT(timecapsule_get_max_revision_number(BDIR "/M.1700000161.A.161"), 0);
}

static void
test_hide_feature_score(void)
{
    bof_post_t recs[8], updated;
    bof_actor_t me = { .name = "sysop" };
    bof_post_response_t res = { .bbs_header = &updated };
    char buf[256];

    EXPECT_INT(read_dir(recs, 8), 4);
    // Hide: the record keeps its name with FILE_HIDE, and the
    // content is kept as a revision, leaving the placeholder.
    bof_bbs_hide_post_t hide = { .post = ref(recs, 4), .hidden = 1 };
    EXPECT_OK(bof_bbs_hide_post(&me, &hide, &res));
    EXPECT_STR(updated.bbs_post_file, "M.1700000005.A.005");
    EXPECT(updated.bbs_modes & FILE_HIDE);
    EXPECT(bof_bbs_post_hidden(&updated));
    EXPECT(!exists(BDIR "/X.1700000005.A.005"));
    EXPECT_STR(slurp(BDIR "/M.1700000005.A.005", buf, sizeof(buf)), HIDDEN_BODY);
    // A session still holding the record from before cannot comment: the
    // list is read again.
    bof_post_t stale = recs[3];
    bof_post_ref_t stale_ref = ref(recs, 4);
    stale_ref.bbs_header = &stale;
    bof_comment_response_t cres = { 0 };
    bof_create_comment_t late = { .post = stale_ref, .content = "late\n" };
    EXPECT_INT(bof_create_comment(&me, &late, &cres), BOF_ERR_LOCKED);
    EXPECT_STR(slurp(BDIR "/M.1700000005.A.005", buf, sizeof(buf)), HIDDEN_BODY);
    EXPECT_INT(read_dir(recs, 8), 4);
    EXPECT_STR(recs[3].bbs_post_file, "M.1700000005.A.005");
    EXPECT(recs[3].bbs_modes & FILE_HIDE);
    // Hiding again does nothing.
    hide.post = ref(recs, 4);
    EXPECT_OK(bof_bbs_hide_post(&me, &hide, &res));
    EXPECT_INT(timecapsule_get_max_revision_number(BDIR "/M.1700000005.A.005"), 1);
    // Show it again.
    bof_bbs_hide_post_t show = { .post = ref(recs, 4), .hidden = 0 };
    EXPECT_OK(bof_bbs_hide_post(&me, &show, &res));
    EXPECT_STR(slurp(BDIR "/M.1700000005.A.005", buf, sizeof(buf)),
               "the content of M.1700000005.A.005\n");
    EXPECT_INT(timecapsule_get_max_revision_number(BDIR "/M.1700000005.A.005"), 0);
    EXPECT_INT(read_dir(recs, 8), 4);
    EXPECT_STR(recs[3].bbs_post_file, "M.1700000005.A.005");
    EXPECT(!(recs[3].bbs_modes & FILE_HIDE));

    // Feature (pin): pinned and marked; unpinning keeps the mark.
    bof_feature_post_t pin = { .post = ref(recs, 4), .featured = 1 };
    EXPECT_OK(bof_feature_post(&me, &pin, &res));
    EXPECT(updated.bbs_modes & FILE_BOTTOM);
    EXPECT(updated.bbs_modes & FILE_MARKED);
    bof_feature_post_t unpin = { .post = ref(recs, 4), .featured = 0 };
    EXPECT_OK(bof_feature_post(&me, &unpin, &res));
    EXPECT(!(updated.bbs_modes & FILE_BOTTOM));
    EXPECT(updated.bbs_modes & FILE_MARKED);

    // The score goes back to 0.
    EXPECT_INT(read_dir(recs, 8), 4);
    EXPECT(bof_post_score(&recs[3]) != 0);   // MAX_DISPLAY_SCORE from test_edit_post
    bof_bbs_reset_post_score_t reset = { .post = ref(recs, 4) };
    EXPECT_OK(bof_bbs_reset_post_score(&me, &reset, &res));
    EXPECT_INT(updated.upvotes, 0);
    EXPECT_INT(updated.downvotes, 0);
    EXPECT_INT(read_dir(recs, 8), 4);
    EXPECT_INT(recs[3].upvotes, 0);
    EXPECT_INT(recs[3].downvotes, 0);
}

static int
select_titles_starting_with_p(const bof_post_t *fh, int index GCC_UNUSED,
                              void *ctx GCC_UNUSED)
{
    return fh->name[0] == 'p';
}

static void
count_removed(const bof_post_t *fh GCC_UNUSED, void *ctx)
{
    (*(int *)ctx)++;
}

static void
test_prune(void)
{
    bof_post_t recs[16];
    int removed = 0;

    EXPECT_INT(read_dir(recs, 16), 4);
    make_post("M.1700000006.A.006", "u", "prune one", 0);
    make_post("M.1700000007.A.007", "u", "prune kept", FILE_MARKED);
    make_post("M.1700000008.A.008", "u", "prune two", 0);
    make_post("M.1700000009.A.009", "u", "stays", 0);
    EXPECT_INT(read_dir(recs, 16), 8);

    // Tombstones in place: the marked one is kept.
    EXPECT_INT(bof_fs_prune(DIRPATH, FILE_MARKED, 1, 0,
                               select_titles_starting_with_p, count_removed,
                               &removed, "sysop"), 2);
    EXPECT_INT(removed, 2);
    EXPECT_INT(read_dir(recs, 16), 8);
    EXPECT(strncmp(recs[4].bbs_post_file, FN_SAFEDEL, strlen(FN_SAFEDEL)) == 0);
    EXPECT_STR(recs[5].bbs_post_file, "M.1700000007.A.007");
    EXPECT(strncmp(recs[6].bbs_post_file, FN_SAFEDEL, strlen(FN_SAFEDEL)) == 0);

    // Dropping records: the list is rewritten, the files go.
    make_post("M.1700000010.A.010", "u", "prune three", 0);
    EXPECT_INT(bof_fs_prune(DIRPATH, FILE_MARKED, 0, 1,
                               select_titles_starting_with_p, NULL, NULL,
                               "sysop"), 1);
    EXPECT(!exists(BDIR "/M.1700000010.A.010"));
    EXPECT_INT(read_dir(recs, 16), 8);
    EXPECT_STR(recs[7].bbs_post_file, "M.1700000009.A.009");
}

static void
test_create_post_and_comment(void)
{
    bof_post_t recs[16], fh, updated;
    bof_actor_t me = { .name = "henry" };
    bof_post_response_t pres = { .bbs_header = &updated };
    bof_comment_response_t cres = { .bbs_header = &updated };
    FILE *fp;
    int n;

    // CreatePost lists a file the editor wrote.
    n = read_dir(recs, 16);
    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.bbs_post_file, "M.1700000011.A.011", sizeof(fh.bbs_post_file));
    strlcpy(fh.creator_name, "henry", sizeof(fh.creator_name));
    strlcpy(fh.name, "new post", sizeof(fh.name));
    fp = fopen(BDIR "/M.1700000011.A.011", "w");
    fputs("body\n", fp);
    fclose(fp);
    bof_create_post_t post = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_header = &fh,
    };
    EXPECT_OK(bof_create_post(&me, &post, &pres));
    EXPECT_INT(read_dir(recs, 16), n + 1);
    EXPECT_STR(recs[n].name, "new post");

    // A push appends its line and votes up; a boo votes down.
    bof_create_comment_t push = {
        .post = ref(recs, n + 1), .content = "push line\n", .bbs_vote = 1,
        .bbs_lock = 1,
    };
    EXPECT_OK(bof_create_comment(&me, &push, &cres));
    EXPECT_INT(updated.upvotes, 1);
    EXPECT(updated.updated_at != 0);
    EXPECT_INT(cres.bbs_file_size, strlen("body\npush line\n"));
    EXPECT_INT(read_dir(recs, 16), n + 1);
    EXPECT_INT(recs[n].upvotes, 1);
    bof_create_comment_t boo = {
        .post = ref(recs, n + 1), .content = "boo line\n", .bbs_vote = -1,
    };
    EXPECT_OK(bof_create_comment(&me, &boo, &cres));
    EXPECT_INT(updated.upvotes, 1);
    EXPECT_INT(updated.downvotes, 1);
    EXPECT_INT(bof_post_score(&updated), 0);

    // A post without its file.
    unlink(BDIR "/M.1700000011.A.011");
    EXPECT_INT(read_dir(recs, 16), n + 1);
    bof_create_comment_t gone = { .post = ref(recs, n + 1), .content = "x\n" };
    EXPECT_INT(bof_create_comment(&me, &gone, &cres),
               BOF_ERR_COULDNT_FIND_POST);
}

static void
test_remove_comment(void)
{
    bof_post_t fh, kept;
    bof_actor_t mod = { .name = "boss" };
    bof_comment_response_t cres = { .bbs_header = &kept };
    char push[ANSILINELEN], boo[ANSILINELEN], buf[4096];
    FILE *fp;

    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.bbs_post_file, "M.1700000021.A.021", sizeof(fh.bbs_post_file));
    bof_format_comment_line(push, sizeof(push), RECTYPE_GOOD, "ivan", 20,
                             "nice", " 01/01 00:00");
    bof_format_comment_line(boo, sizeof(boo), RECTYPE_BAD, "judy", 20,
                             "bad", " 01/01 00:01");
    fp = fopen(BDIR "/M.1700000021.A.021", "w");
    char stored[1024];
    snprintf(stored, sizeof(stored), "body\n%s%s", push, boo);
    fputs(UTF8_TO_STORAGE(stored, stored, sizeof(stored)), fp);
    fclose(fp);

    bof_remove_comment_t rm = {
        .removed = 1,
        .post = { .community = BOARD, .bbs_dir = DIRPATH, .bbs_header = &fh },
        .bbs_vote = -1, .bbs_author = "judy", .bbs_content = "bad",
        .reason = "spam",
    };
    EXPECT_OK(bof_remove_comment(&mod, &rm, &cres));
    EXPECT_STR(kept.bbs_post_file, fh.bbs_post_file);
    slurp(BDIR "/M.1700000021.A.021", buf, sizeof(buf));
    EXPECT_INT(cres.bbs_file_size, dashs(BDIR "/M.1700000021.A.021"));
    EXPECT(strstr(buf, push) != NULL);
    EXPECT(strstr(buf, boo) == NULL);
    EXPECT(strstr(buf, "boss") != NULL && strstr(buf, "spam") != NULL);

    // It is gone now; the push is not a boo (comments of the old style all
    // look the same).
    EXPECT_INT(bof_remove_comment(&mod, &rm, NULL),
               BOF_ERR_COULDNT_FIND_COMMENT);
    rm.bbs_author = "ivan";
    rm.bbs_content = "nice";
    EXPECT_INT(bof_remove_comment(&mod, &rm, NULL),
               BOF_ERR_COULDNT_FIND_COMMENT);
    rm.bbs_vote = 1;
    EXPECT_OK(bof_remove_comment(&mod, &rm, NULL));
    // Its line is gone: it cannot be restored.
    rm.removed = 0;
    rm.bbs_floor = 1;
    EXPECT_INT(bof_remove_comment(&mod, &rm, NULL),
               BOF_ERR_BBS_STORAGE_NOT_SUPPORTED);
    rm.removed = 1;
    rm.bbs_floor = 0;

    strlcpy(fh.bbs_post_file, "M.1700000022.A.022", sizeof(fh.bbs_post_file));
    EXPECT_INT(bof_remove_comment(&mod, &rm, NULL), BOF_ERR_COULDNT_FIND_POST);
}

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
spit(const char *path, const char *text)
{
    FILE *fp = fopen(path, "w");
    char stored[8192];
    fputs(UTF8_TO_STORAGE(text, stored, sizeof(stored)), fp);
    fclose(fp);
}

// A draft on another file system (tmp/ on a tmpfs) replaces the post
// through a copy next to it, still with one rename.
static void
test_replace_post_other_fs(void)
{
    char draft[PATHLEN], buf[256];
    struct stat st_post, st_shm;
    bof_post_version_t ver;
    int fd, saved = 0;
    const char *post = BDIR "/M.1700000039.A.039";

    if (stat("/dev/shm", &st_shm) != 0)
        return;
    spit(post, "old\n");
    if (stat(post, &st_post) != 0 || st_post.st_dev == st_shm.st_dev)
        return;
    fd = open(post, O_RDONLY);
    EXPECT(bof_files_get_version(fd, 4, &ver) == 0);
    close(fd);
    snprintf(draft, sizeof(draft), "/dev/shm/bof-draft.%d", (int)getpid());
    spit(draft, "new\n");
    EXPECT_INT(bof_files_replace_post(post, draft, &ver, 0, NULL, &saved),
               BOF_OK);
    EXPECT_INT(saved, 1);
    EXPECT(!exists(draft));
    EXPECT_STR(slurp(post, buf, sizeof(buf)), "new\n");
    snprintf(buf, sizeof(buf), BDIR "/.edit.M.1700000039.A.039.%d",
             (int)getpid());
    EXPECT(!exists(buf));
}

static void
test_edit_post_body(void)
{
    bof_post_t recs[32], updated;
    bof_actor_t me = { .name = "kate" };
    bof_post_response_t res = { .bbs_header = &updated };
    bof_post_version_t ver, ver2;
    char buf[4096];
    int n;

    make_post("M.1700000031.A.031", "kate", "body", 0);
    n = read_dir(recs, 32);
    bof_post_ref_t post = ref(recs, n);

    // GetPost gives the body and its version.
    EXPECT_OK(bof_bbs_get_post_body(&post, "edit.tmp", &ver));
    EXPECT_STR(slurp("edit.tmp", buf, sizeof(buf)),
               "the content of M.1700000031.A.031\n");
    EXPECT_INT(ver.size, strlen("the content of M.1700000031.A.031\n"));
    EXPECT(bof_files_version_matches(BDIR "/M.1700000031.A.031", &ver));

    // A comment comes while editing; it stays after the new body.
    spit("edit.tmp", "new body\n");
    bof_create_comment_t c = {
        .post = post, .content = "a comment\n", .bbs_lock = 1,
    };
    EXPECT_OK(bof_create_comment(&me, &c, NULL));
    EXPECT(bof_files_version_matches(BDIR "/M.1700000031.A.031", &ver));
    bof_edit_post_t edit = {
        .post = post, .name = "body, edited",
        .bbs_body_path = "edit.tmp", .bbs_body_version = &ver,
    };
    EXPECT_OK(bof_edit_post(&me, &edit, &res));
    EXPECT_INT(res.bbs_body_saved, 1);
    EXPECT(!exists("edit.tmp"));
    EXPECT_STR(slurp(BDIR "/M.1700000031.A.031", buf, sizeof(buf)),
               "new body\na comment\n");
    EXPECT_STR(updated.name, "body, edited");
    EXPECT(updated.updated_at != 0);
    // The old content is in the time capsule, with when it was made.
    EXPECT_INT(timecapsule_get_max_revision_number(
                   BDIR "/M.1700000031.A.031"), 1);
    // And bof gives it back.
    int revs = -1;
    char rpath[PATHLEN];
    EXPECT_OK(bof_get_post_revisions(&post, &revs));
    EXPECT_INT(revs, 1);
    EXPECT_OK(bof_get_post_revision_file(&post, 1, rpath, sizeof(rpath)));
    // The whole file as it was, with the comment that came meanwhile.
    EXPECT(strncmp(slurp(rpath, buf, sizeof(buf)),
                   "the content of M.1700000031.A.031\na comment\n",
                   strlen("the content of M.1700000031.A.031\na comment\n"))
           == 0);
    EXPECT_INT(bof_get_post_revision_file(&post, 2, rpath, sizeof(rpath)),
               BOF_ERR_COULDNT_FIND_POST);
    // What is known of it: its time; the files keep no editor.
    bof_bbs_post_revision_t rinfo[4];
    bof_list_post_revisions_t lreq = { .post = post, .limit = 4 };
    bof_list_post_revisions_response_t lres = { .revisions = rinfo };
    EXPECT_OK(bof_list_post_revisions(&lreq, &lres));
    EXPECT_INT(lres.bbs_total, 1);
    EXPECT_INT(lres.count, 1);
    EXPECT_INT(rinfo[0].number, 1);
    EXPECT(rinfo[0].edited_at != 0);
    EXPECT_STR(rinfo[0].editor, "");
    lreq.start = 1;
    EXPECT_OK(bof_list_post_revisions(&lreq, &lres));
    EXPECT_INT(lres.count, 0);

    // An edit from the old version fails now and keeps its file.
    spit("edit.tmp", "stale body\n");
    n = read_dir(recs, 32);
    post = ref(recs, n);
    edit.post = post;
    EXPECT_INT(bof_edit_post(&me, &edit, &res), BOF_ERR_COULDNT_UPDATE_POST);
    EXPECT_INT(res.bbs_body_saved, 0);
    EXPECT(exists("edit.tmp"));
    EXPECT_STR(slurp(BDIR "/M.1700000031.A.031", buf, sizeof(buf)),
               "new body\na comment\n");

    // From the new version it works.
    EXPECT_OK(bof_bbs_get_post_body(&post, "edit.tmp", &ver2));
    spit("edit.tmp", "third body\n");
    edit.bbs_body_version = &ver2;
    EXPECT_OK(bof_edit_post(&me, &edit, &res));
    EXPECT_STR(slurp(BDIR "/M.1700000031.A.031", buf, sizeof(buf)),
               "third body\n");
}

static void
test_mask_post(void)
{
    bof_post_t fh;
    bof_actor_t mod = { .name = "boss" };
    char buf[4096];

    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.bbs_post_file, "M.1700000041.A.041", sizeof(fh.bbs_post_file));
    spit(BDIR "/M.1700000041.A.041",
         "fine line\nsome \033[1mba\033[md\033[m word\nanother fine\n");
    bof_bbs_mask_post_t req = {
        .post = { .community = BOARD, .bbs_dir = DIRPATH, .bbs_header = &fh },
        .pattern = "bad", .reason = "rude",
    };
    EXPECT_OK(bof_bbs_mask_post(&mod, &req, NULL));
    slurp(BDIR "/M.1700000041.A.041", buf, sizeof(buf));
    const char *want = text_line("fine line\n" STR_POST_MARK,
                                 bof_str_masked_line);
    EXPECT(strncmp(buf, want, strlen(want)) == 0);
    EXPECT(strncmp(buf + strlen(want), "another fine\n", 13) == 0);
    EXPECT(strstr(buf, "boss") != NULL && strstr(buf, "rude") != NULL);
    EXPECT(strstr(buf, "bad") == NULL);
    EXPECT_INT(timecapsule_get_max_revision_number(
                   BDIR "/M.1700000041.A.041"), 1);

    // Nothing left to mask; too short a pattern.
    EXPECT_INT(bof_bbs_mask_post(&mod, &req, NULL), BOF_ERR_NOT_FOUND);
    req.pattern = "b";
    EXPECT_INT(bof_bbs_mask_post(&mod, &req, NULL),
               BOF_ERR_INVALID_BODY_FIELD);
}

static void
test_crosspost(void)
{
    bof_post_t recs[64], copy;
    bof_actor_t sysop = { .name = "police" };
    bof_post_result_t res;
    char origin[IDLEN + 1];
    int n;

    EXPECT(bof_bbs_is_aggregate(BN_ALLPOST));
    EXPECT(!bof_bbs_is_aggregate(BOARD));

    memset(&copy, 0, sizeof(copy));
    strlcpy(copy.name, "[news] something(" BOARD ")", sizeof(copy.name));
    EXPECT(bof_bbs_crosspost_origin(&copy, origin, sizeof(origin)));
    EXPECT_STR(origin, BOARD);
    strlcpy(copy.name, "no board here", sizeof(copy.name));
    EXPECT(!bof_bbs_crosspost_origin(&copy, origin, sizeof(origin)));

    // The original of a copy is removed from its board.
    make_post("M.1700000051.A.051", "mallory", "spam", 0);
    n = read_dir(recs, 64);
    copy = recs[n - 1];
    bof_bbs_remove_crosspost_t req = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_header = &copy,
        .reason = "cross-post",
    };
    EXPECT_OK(bof_bbs_remove_crosspost(&sysop, &req, &res));
    EXPECT_INT(read_dir(recs, 64), n - 1);
    EXPECT(!exists(BDIR "/M.1700000051.A.051"));
    EXPECT_INT(bof_bbs_remove_crosspost(&sysop, &req, &res),
               BOF_ERR_COULDNT_FIND_POST);

    // With a tombstone.
    make_post("M.1700000052.A.052", "mallory", "spam again", 0);
    n = read_dir(recs, 64);
    copy = recs[n - 1];
    req.bbs_keep_record = 1;
    EXPECT_OK(bof_bbs_remove_crosspost(&sysop, &req, &res));
    EXPECT_INT(res.bbs_record_kept, 1);
    EXPECT_INT(read_dir(recs, 64), n);
    EXPECT(!exists(BDIR "/M.1700000052.A.052"));
}

static int
select_owner(const bof_post_t *fh, int index GCC_UNUSED, void *ctx)
{
    return strcmp(fh->creator_name, (const char *)ctx) == 0;
}

static void
test_remove_posts(void)
{
    bof_post_t recs[64];
    bof_actor_t mod = { .name = "boss" };
    int n, count;

    make_post("M.1700000061.A.061", "oscar", "one", 0);
    make_post("M.1700000062.A.062", "oscar", "two", FILE_MARKED);
    make_post("M.1700000063.A.063", "oscar", "three", 0);
    n = read_dir(recs, 64);
    bof_remove_posts_t req = {
        .community = BOARD, .bbs_dir = DIRPATH,
        .bbs_selected = select_owner, .bbs_ctx = "oscar",
        .bbs_keep_modes = FILE_MARKED | FILE_BOTTOM | FILE_DIGEST,
        .reason = "bulk",
    };
    EXPECT_OK(bof_remove_posts(&mod, &req, &count));
    EXPECT_INT(count, 2);
    EXPECT_INT(read_dir(recs, 64), n - 2);
    EXPECT(!exists(BDIR "/M.1700000061.A.061"));
    EXPECT(exists(BDIR "/M.1700000062.A.062"));
    EXPECT(!exists(BDIR "/M.1700000063.A.063"));
    // Archived in the time capsule.
    EXPECT_INT(timecapsule_get_max_archive_number(DIRPATH,
                                                  sizeof(fileheader_t)) > 0,
               1);
}

// Edits without a revision (petitions signed) and purging (expiry).
static void
test_quiet_edit_and_purge(void)
{
    bof_post_t recs[64], updated;
    bof_actor_t me = { .name = "quinn" }, sys = { .name = "system" };
    bof_post_response_t res = { .bbs_header = &updated };
    bof_post_version_t ver;
    char buf[1024];
    int n, count, archived;

    make_post("M.1700000081.A.081", "quinn", "petition", 0);
    n = read_dir(recs, 64);
    bof_post_ref_t post = ref(recs, n);
    EXPECT_OK(bof_bbs_get_post_body(&post, "edit.tmp", &ver));
    int revs = timecapsule_get_max_revision_number(BDIR "/M.1700000081.A.081");
    spit("edit.tmp", "signed\n");
    bof_edit_post_t edit = {
        .post = post, .bbs_body_path = "edit.tmp", .bbs_body_version = &ver,
        .bbs_no_revision = 1,
    };
    EXPECT_OK(bof_edit_post(&me, &edit, &res));
    EXPECT_STR(slurp(BDIR "/M.1700000081.A.081", buf, sizeof(buf)),
               "signed\n");
    EXPECT_INT(timecapsule_get_max_revision_number(
                   BDIR "/M.1700000081.A.081"), revs);

    // Purged: no record, no file, nothing archived.
    make_post("M.1700000082.A.082", "quinn", "old", 0);
    archived = timecapsule_get_max_archive_number(DIRPATH,
                                                  sizeof(fileheader_t));
    n = read_dir(recs, 64);
    bof_purge_posts_t purge = {
        .community = BOARD, .bbs_dir = DIRPATH,
        .bbs_selected = select_owner, .bbs_ctx = "quinn", .reason = "expire",
    };
    EXPECT_OK(bof_purge_posts(&sys, &purge, &count));
    EXPECT_INT(count, 2);
    EXPECT_INT(read_dir(recs, 64), n - 2);
    EXPECT(!exists(BDIR "/M.1700000081.A.081"));
    EXPECT(!exists(BDIR "/M.1700000082.A.082"));
    EXPECT_INT(timecapsule_get_max_archive_number(DIRPATH,
                                                  sizeof(fileheader_t)),
               archived);
    purge.bbs_selected = NULL;
    EXPECT_INT(bof_purge_posts(&sys, &purge, &count),
               BOF_ERR_INVALID_BODY_FIELD);
}

static void
test_modlog_with_actions(void)
{
    bof_post_t recs[64], updated;
    bof_actor_t mod = { .name = "boss", .from = "here", .bbs_role = "BM" };
    bof_post_response_t res = { .bbs_header = &updated };
    bof_modlog_t log;
    char buf[8192];
    int n;

    make_post("M.1700000071.A.071", "pat", "to hide", 0);
    n = read_dir(recs, 64);
    bof_modlog_add_post(modlog_record(&log, "hide"), &recs[n - 1]);
    log.reason_audit_only = 1;
    bof_bbs_hide_post_t hide = {
        .post = ref(recs, n), .hidden = 1, .reason = "flame",
        .bbs_modlog = &log,
    };
    EXPECT_OK(bof_bbs_hide_post(&mod, &hide, &res));
    slurp(BDIR "/" FN_MODLOG, buf, sizeof(buf));
    EXPECT(strstr(buf, " BM hide\n") != NULL);
    EXPECT(strstr(buf, "flame") == NULL);
    slurp(BDIR "/" FN_MODLOG_AUDIT, buf, sizeof(buf));
    EXPECT(strstr(buf, "flame") != NULL);
    EXPECT(strstr(buf, "boss (here)") != NULL);

    // Not recorded when it fails.
    hide.post.bbs_index = n + 10;
    modlog_record(&log, "never");
    EXPECT(bof_bbs_hide_post(&mod, &hide, &res) != BOF_OK);
    EXPECT(strstr(slurp(BDIR "/" FN_MODLOG, buf, sizeof(buf)), "never") ==
           NULL);

    // Resetting the score notes it in the post too.
    make_post("M.1700000072.A.072", "pat", "scored", 0);
    n = read_dir(recs, 64);
    modlog_record(&log, "reset");
    bof_bbs_reset_post_score_t reset = {
        .post = ref(recs, n), .reason = "votes bought", .bbs_modlog = &log,
    };
    EXPECT_OK(bof_bbs_reset_post_score(&mod, &reset, &res));
    EXPECT(strstr(slurp(BDIR "/M.1700000072.A.072", buf, sizeof(buf)),
                  "boss") != NULL);
    EXPECT(strstr(slurp(BDIR "/" FN_MODLOG, buf, sizeof(buf)),
                  " BM reset: votes bought\n") != NULL);
}

static void
test_get_posts(void)
{
    bof_post_t recs[64], got[8];
    int n;

    n = read_dir(recs, 64);
    // The last two of the list, then post 1 featured.
    int32_t featured[] = { 1 };
    bof_get_posts_t req = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_start = n - 1,
        .limit = 8, .bbs_featured = featured, .bbs_nfeatured = 1,
    };
    bof_get_posts_response_t res = { .posts = got };
    EXPECT_OK(bof_get_posts(&req, &res));
    EXPECT_INT(res.bbs_total, n);
    EXPECT_INT(res.count, 3);
    EXPECT_STR(got[0].bbs_post_file, recs[n - 2].bbs_post_file);
    EXPECT_STR(got[1].bbs_post_file, recs[n - 1].bbs_post_file);
    EXPECT_STR(got[2].bbs_post_file, recs[0].bbs_post_file);
    EXPECT(got[2].bbs_modes & FILE_BOTTOM);

    // The same as records, not converted.
    fileheader_t hdrs[8], raw;
    EXPECT(bof_bbs_lists_files(BOARD, DIRPATH));
    EXPECT(!bof_bbs_lists_files(BOARD, "boards/O/Other/.DIR"));
    EXPECT_INT(bof_files_get_posts(&req, hdrs), 3);
    for (int i = 0; i < 3; i++) {
        bof_post_t p;
        bof_post_import(&p, &hdrs[i]);
        EXPECT(memcmp(&p, &got[i], sizeof(p)) == 0);
    }
    EXPECT_INT(get_record(DIRPATH, &raw, sizeof(raw), n), 1);
    EXPECT(memcmp(&hdrs[1], &raw, sizeof(raw)) == 0);

    // By the community alone, as a gateway asks.
    req.bbs_dir = NULL;
    EXPECT_OK(bof_get_posts(&req, &res));
    EXPECT_INT(res.count, 3);
    req.bbs_dir = DIRPATH;

    // Only the featured part; a short page of the list.
    req.bbs_start = n + 1;
    EXPECT_OK(bof_get_posts(&req, &res));
    EXPECT_INT(res.count, 1);
    req.bbs_start = 1;
    req.limit = 2;
    EXPECT_OK(bof_get_posts(&req, &res));
    EXPECT_INT(res.count, 2);
    EXPECT_STR(got[1].bbs_post_file, recs[1].bbs_post_file);

    // GetPost.
    bof_post_t one;
    int fd = -1;
    bof_get_post_t get = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_index = 2, .bbs_fd = &fd,
    };
    bof_get_post_response_t gres = { .bbs_header = &one };
    EXPECT_OK(bof_get_post(&get, &gres));
    EXPECT_STR(one.bbs_post_file, recs[1].bbs_post_file);
    EXPECT(strstr(gres.bbs_path, recs[1].bbs_post_file) != NULL);
    EXPECT_INT(bof_files_get_post(&get, &raw), 1);
    EXPECT_STR(raw.filename, recs[1].bbs_post_file);
    get.bbs_index = 9999;
    EXPECT_INT(bof_files_get_post(&get, &raw), 0);
    get.bbs_index = 2;
    get.bbs_index = n + 1;
    EXPECT_INT(bof_get_post(&get, &gres), BOF_ERR_COULDNT_FIND_POST);
    if (fd >= 0)
        close(fd);
}

// A readmark.svc at path that keeps nothing (a child process); 0 if it
// could not start.
static pid_t
empty_readmark(const char *path)
{
    struct sockaddr_un sa = { .sun_family = AF_UNIX };
    int ls = socket(AF_UNIX, SOCK_STREAM, 0);
    pid_t pid;

    snprintf(sa.sun_path, sizeof(sa.sun_path), "%s", path);
    unlink(path);
    if (bind(ls, (struct sockaddr *)&sa, sizeof(sa)) || listen(ls, 16))
        return 0;
    if ((pid = fork()) == 0) {
        signal(SIGPIPE, SIG_IGN);
        for (;;) {
            int c = accept(ls, NULL, NULL);
            char buf[512];
            if (c < 0)
                _exit(0);
            (void)!read(c, buf, sizeof(buf));
            (void)!write(c, "OK 0\n", 5);
            close(c);
        }
    }
    close(ls);
    return pid;
}

// Lemmy's PostView.read, from the read marks of the person in session.
static void
test_get_posts_read(void)
{
    bof_post_t recs[64], got[4];
    uint8_t rd[4], ch[4];
    char f[3][32], sock[64];
    time4_t now = time4(NULL);
    FILE *fp;
    pid_t pid;
    int n;

    snprintf(sock, sizeof(sock), "/tmp/test_post.%d.sock", (int)getpid());
    EXPECT_INT((pid = empty_readmark(sock)) > 0, 1);
    rdmk_set_socket(sock);

    for (int i = 0; i < 3; i++) {
        snprintf(f[i], sizeof(f[i]), "M.%d.A.%03d", (int)now - 300 + i * 100,
                 900 + i);
        make_post(f[i], "erin", "read", 0);
    }
    n = read_dir(recs, 64);
    for (int i = n - 3; i < n; i++)
        recs[i].updated_at = now - 10;
    fp = fopen(DIRPATH, "w");
    write_records(fp, recs, n);
    fclose(fp);

    SHM = calloc(1, sizeof(SHM_t));
    bcache = SHM->bcache;
    strlcpy(bcache[0].brdname, BOARD, sizeof(bcache[0].brdname));
    SHM->Bnumber = 1;
    SHM->bsorted[0][0] = 0;
    bof_bbs_read_marks_set_person("erin", 1, now, 0);
    bof_bbs_read_marks_enter(1);
    // The first read, the second read before it changed, the third not.
    EXPECT_OK(bof_mark_post_as_read(&(bof_mark_post_as_read_t){
        .bbs_board_id = 1, .bbs_post_file = f[0], .bbs_modified = now - 10,
        .read = 1 }));
    EXPECT_OK(bof_mark_post_as_read(&(bof_mark_post_as_read_t){
        .bbs_board_id = 1, .bbs_post_file = f[1], .bbs_modified = now - 20,
        .read = 1 }));

    bof_get_posts_t req = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_start = n - 2,
        .limit = 4,
    };
    bof_get_posts_response_t res = {
        .posts = got, .read = rd, .bbs_changed = ch,
    };
    EXPECT_OK(bof_get_posts(&req, &res));
    EXPECT_INT(res.count, 3);
    EXPECT(rd[0] && !ch[0]);
    EXPECT(rd[1] && ch[1]);
    EXPECT(!rd[2] && !ch[2]);

    bof_bbs_read_marks_set_person("erin", 0, now, 0);
    bof_bbs_read_marks_finalize();
    // Leave the board as it was for the tests after.
    fp = fopen(DIRPATH, "w");
    write_records(fp, recs, n - 3);
    fclose(fp);
    for (int i = 0; i < 3; i++) {
        char path[PATHLEN];
        snprintf(path, sizeof(path), BDIR "/%s", f[i]);
        unlink(path);
    }
    free(SHM);
    SHM = NULL;
    bcache = NULL;
    kill(pid, SIGKILL);
    waitpid(pid, NULL, 0);
    unlink(sock);
    rdmk_set_socket(NULL);
}

// Notes of removed comments written before they said bof_str_comment_removed.
static void
test_old_removed_note(void)
{
    bof_post_t recs[64];
    bof_comment_t cs[4];
    char buf[1024];
    int n;

    make_post("M.1700000082.A.082", "kate", "old note", 0);
    n = read_dir(recs, 64);
    snprintf(buf, sizeof(buf), "body\n" ANSI_COLOR(1;30)
             "(boss%sjudy%sspam)" ANSI_RESET "\n",
             bof_str_comment_removed_old, bof_str_comment_removed_of);
    spit(BDIR "/M.1700000082.A.082", buf);
    bof_get_comments_t get = { .post = ref(recs, n), .limit = 4 };
    bof_get_comments_response_t gres = { .comments = cs };
    EXPECT_OK(bof_get_comments(&get, &gres));
    EXPECT_INT(gres.count, 1);
    EXPECT_INT(cs[0].removed, 1);
    EXPECT_STR(cs[0].creator, "judy");
}

static void
test_edit_comment(void)
{
    bof_post_t recs[64], updated;
    bof_actor_t me = { .name = "ivan" }, mod = { .name = "boss" };
    bof_comment_t cs[8];
    bof_comment_response_t cres = { .bbs_header = &updated };
    char l1[ANSILINELEN], l2[ANSILINELEN], l3[ANSILINELEN], buf[4096];
    int n;

    make_post("M.1700000081.A.081", "kate", "comments", 0);
    n = read_dir(recs, 64);
    bof_format_comment_line(l1, sizeof(l1), RECTYPE_GOOD, "ivan", 20,
                             "first", " 01/01 00:00");
    bof_format_comment_line(l2, sizeof(l2), RECTYPE_ARROW, "judy", 20,
                             "second", " 01/01 00:01");
    bof_format_comment_line(l3, sizeof(l3), RECTYPE_GOOD, "ivan", 20,
                             "third", " 01/01 00:02");
    snprintf(buf, sizeof(buf), "body\n%s%s%s", l1, l2, l3);
    spit(BDIR "/M.1700000081.A.081", buf);

    // GetComments, all and by one.
    bof_get_comments_t get = { .post = ref(recs, n), .limit = 8 };
    bof_get_comments_response_t gres = { .comments = cs };
    EXPECT_OK(bof_get_comments(&get, &gres));
    EXPECT_INT(gres.count, 3);
    EXPECT_INT(cs[1].bbs_floor, 2);
    EXPECT_STR(cs[1].creator, "judy");
    EXPECT_STR(cs[1].content, "second");
    EXPECT_STR(cs[1].bbs_tail, " 01/01 00:01");
    EXPECT_INT(cs[1].bbs_width, 20);
    // By pages (Lemmy's page and limit).
    get.limit = 2;
    get.page = 2;
    EXPECT_OK(bof_get_comments(&get, &gres));
    EXPECT_INT(gres.count, 1);
    EXPECT_INT(cs[0].bbs_floor, 3);
    get.limit = 8;
    get.page = 0;
    get.bbs_creator = "IVAN";
    EXPECT_OK(bof_get_comments(&get, &gres));
    EXPECT_INT(gres.count, 2);
    EXPECT_INT(cs[1].bbs_floor, 3);

    // By its floor, which must still be that comment; a removed comment
    // keeps its floor.
    bof_remove_comment_t rm = {
        .removed = 1,
        .post = ref(recs, n), .bbs_floor = 1, .bbs_vote = 0,
        .bbs_author = "judy", .bbs_content = "second", .reason = "spam",
    };
    EXPECT_INT(bof_remove_comment(&mod, &rm, NULL),
               BOF_ERR_COULDNT_FIND_COMMENT);
    rm.bbs_floor = 2;
    EXPECT_OK(bof_remove_comment(&mod, &rm, NULL));
    get.bbs_creator = NULL;
    EXPECT_OK(bof_get_comments(&get, &gres));
    EXPECT_INT(gres.count, 3);
    EXPECT_INT(cs[1].removed, 1);
    EXPECT_STR(cs[1].creator, "judy");
    EXPECT_INT(cs[2].bbs_floor, 3);

    // Many at once: the one removed already and one that changed are left.
    char before[4096];
    slurp(BDIR "/M.1700000081.A.081", before, sizeof(before));
    bof_comment_t many[3];
    memcpy(many, cs, sizeof(many));
    strlcpy(many[2].content, "changed", sizeof(many[2].content));
    bof_bbs_remove_comments_t rms = {
        .post = ref(recs, n), .bbs_comments = many, .bbs_ncomments = 3,
        .reason = "spam",
    };
    int removed = 0;
    EXPECT_OK(bof_bbs_remove_comments(&mod, &rms, &removed));
    EXPECT_INT(removed, 1);
    EXPECT_OK(bof_get_comments(&get, &gres));
    EXPECT_INT(gres.count, 3);
    EXPECT_INT(cs[0].removed, 1);
    EXPECT_STR(cs[0].creator, "ivan");
    EXPECT_INT(cs[2].removed, 0);
    EXPECT_INT(bof_bbs_remove_comments(&mod, &rms, &removed),
               BOF_ERR_COULDNT_FIND_COMMENT);
    EXPECT_INT(removed, 0);
    spit(BDIR "/M.1700000081.A.081", before);
    EXPECT_OK(bof_get_comments(&get, &gres));

    // EditComment.
    bof_edit_comment_t edit = {
        .post = ref(recs, n), .bbs_floor = 3, .bbs_creator = "ivan",
        .bbs_old_content = "third", .content = "third, edited",
    };
    EXPECT_OK(bof_edit_comment(&me, &edit, &cres));
    EXPECT(updated.updated_at != 0);
    EXPECT_OK(bof_get_comments(&get, &gres));
    EXPECT_STR(cs[2].content, "third, edited");
    EXPECT_STR(cs[2].bbs_tail, "~01/01 00:02");
    EXPECT_INT(cs[2].bbs_edited, 1);
    EXPECT_INT(cs[0].bbs_edited, 0);
    EXPECT_STR(cs[0].content, "first");
    // From what it said before; not by its creator; someone else's (and
    // removed); a missing one; bad input; too long for its room.
    EXPECT_INT(bof_edit_comment(&me, &edit, &cres),
               BOF_ERR_COULDNT_UPDATE_COMMENT);
    edit.bbs_old_content = "third, edited";
    edit.bbs_creator = "judy";
    EXPECT_INT(bof_edit_comment(&me, &edit, &cres),
               BOF_ERR_NO_COMMENT_EDIT_ALLOWED);
    EXPECT_INT(bof_edit_comment(&mod, &edit, &cres),
               BOF_ERR_NO_COMMENT_EDIT_ALLOWED);
    edit.bbs_creator = "ivan";
    edit.bbs_floor = 2;
    edit.bbs_old_content = "second";
    edit.content = "second, edited";
    EXPECT_INT(bof_edit_comment(&me, &edit, &cres),
               BOF_ERR_COULDNT_UPDATE_COMMENT);
    edit.bbs_floor = 9;
    EXPECT_INT(bof_edit_comment(&me, &edit, &cres),
               BOF_ERR_COULDNT_FIND_COMMENT);
    edit.bbs_floor = 3;
    edit.bbs_old_content = "third, edited";
    edit.content = "two\nlines";
    EXPECT_INT(bof_edit_comment(&me, &edit, &cres),
               BOF_ERR_INVALID_BODY_FIELD);
    edit.content = "a\ttab";
    EXPECT_INT(bof_edit_comment(&me, &edit, &cres),
               BOF_ERR_INVALID_BODY_FIELD);
    edit.content = "far too long to fit in the room of the old one";
    EXPECT_INT(bof_edit_comment(&me, &edit, &cres),
               BOF_ERR_INVALID_BODY_FIELD);
    // Edited again: still one mark.
    edit.content = "third, again";
    EXPECT_OK(bof_edit_comment(&me, &edit, &cres));
    EXPECT_OK(bof_get_comments(&get, &gres));
    EXPECT_STR(cs[2].content, "third, again");
    EXPECT_STR(cs[2].bbs_tail, "~01/01 00:02");

    // DeleteComment is not for posts in files.
    bof_delete_comment_t del = {
        .post = ref(recs, n), .bbs_floor = 1, .bbs_creator = "ivan",
        .bbs_content = "first", .deleted = 1,
    };
    EXPECT_INT(bof_delete_comment(&me, &del, NULL),
               BOF_ERR_BBS_STORAGE_NOT_SUPPORTED);
}

static void
test_reports(void)
{
    bof_post_t recs[64];
    bof_actor_t reader = { .name = "nina" }, mod = { .name = "boss" };
    bof_report_t r, list[8];
    int n;

    make_post("M.1700000091.A.091", "omar", "reported", 0);
    n = read_dir(recs, 64);

    bof_list_reports_t lreq = { .community = BOARD, .limit = 8 };
    bof_list_reports_response_t lres = { .reports = list };
    EXPECT_OK(bof_list_reports(NULL, &lreq, &lres));
    EXPECT_INT(lres.count, 0);

    // A post, then a comment of it.
    bof_create_report_t creq = {
        .post = ref(recs, n), .reason = "spam",
    };
    EXPECT_OK(bof_create_report(&reader, &creq, &r));
    EXPECT_INT(r.id, 1);
    EXPECT_INT(r.type, BOF_REPORT_POST);
    EXPECT_STR(r.original_post_name, "reported");
    EXPECT_INT(bof_create_report(&reader, &creq, &r),
               BOF_ERR_BBS_ALREADY_REPORTED);
    creq.bbs_floor = 2;
    creq.bbs_comment_text = "rude words";
    creq.reason = "abuse";
    EXPECT_OK(bof_create_report(&reader, &creq, &r));
    EXPECT_INT(r.id, 2);
    EXPECT_INT(r.type, BOF_REPORT_COMMENT);

    // Newest first.
    EXPECT_OK(bof_list_reports(NULL, &lreq, &lres));
    EXPECT_INT(lres.count, 2);
    EXPECT_INT(lres.bbs_unresolved, 2);
    EXPECT_INT(list[0].id, 2);
    EXPECT_STR(list[0].original_comment_text, "rude words");
    EXPECT_STR(list[1].creator, "nina");
    EXPECT(bof_bbs_report_matches_post(DIRPATH, &list[1]));

    // Resolve one; it may be reported again then.
    bof_resolve_report_t rreq = {
        .community = BOARD, .report_id = 1, .resolved = 1,
    };
    EXPECT_OK(bof_resolve_report(&mod, &rreq, &r));
    EXPECT_STR(r.resolver, "boss");
    lreq.unresolved_only = 1;
    EXPECT_OK(bof_list_reports(NULL, &lreq, &lres));
    EXPECT_INT(lres.count, 1);
    EXPECT_INT(lres.bbs_unresolved, 1);
    creq.bbs_floor = 0;
    creq.bbs_comment_text = NULL;
    EXPECT_OK(bof_create_report(&reader, &creq, &r));
    EXPECT_INT(r.id, 3);
    rreq.report_id = 9;
    EXPECT_INT(bof_resolve_report(&mod, &rreq, &r),
               BOF_ERR_COULDNT_RESOLVE_REPORT);

    // An edited post no longer has the content reported.
    spit(BDIR "/M.1700000091.A.091", "edited\n");
    EXPECT(!bof_bbs_report_matches_post(DIRPATH, &list[0]));

    // The reports of a comment, then of the post and its comments.
    bof_bbs_resolve_item_reports_t ireq = {
        .community = BOARD, .bbs_post_file = "M.1700000091.A.091",
        .bbs_floor = 2, .resolved = 1,
    };
    EXPECT_OK(bof_bbs_resolve_item_reports(&mod, &ireq, &n));
    EXPECT_INT(n, 1);
    ireq.bbs_floor = 0;
    EXPECT_OK(bof_bbs_resolve_item_reports(&mod, &ireq, &n));
    EXPECT_INT(n, 1);
    lreq.unresolved_only = 0;
    EXPECT_OK(bof_list_reports(NULL, &lreq, &lres));
    EXPECT_INT(lres.bbs_unresolved, 0);
    ireq.resolved = 0;
    EXPECT_OK(bof_bbs_resolve_item_reports(&mod, &ireq, &n));
    EXPECT_INT(n, 3);
    ireq.bbs_post_file = "../x";
    EXPECT_INT(bof_bbs_resolve_item_reports(&mod, &ireq, &n),
               BOF_ERR_INVALID_BODY_FIELD);
}

static void
test_remove_post_modlog(void)
{
    bof_post_t recs[64];
    bof_actor_t mod = { .name = "boss", .bbs_role = "BM" };
    bof_post_result_t res;
    bof_modlog_t bad, plain;
    char buf[8192];
    int n;

    modlog_record(&bad, "badpost one");
    modlog_record(&plain, "removed one");
    make_post("M.1700000101.A.101", "zed", "to remove", 0);
    n = read_dir(recs, 64);
    bof_remove_post_t req = {
        .post = ref(recs, n), .removed = 1, .reason = "rules",
        .bbs_modlog = &bad, .bbs_modlog_unarchived = &plain,
    };
    bof_actor_t reader = { .name = "nina" };
    bof_create_report_t creq = { .post = ref(recs, n), .reason = "spam" };
    bof_report_t r;
    EXPECT_OK(bof_create_report(&reader, &creq, &r));
    EXPECT_OK(bof_remove_post(&mod, &req, &res));
    slurp(BDIR "/" FN_MODLOG, buf, sizeof(buf));
    EXPECT(strstr(buf, " BM badpost one: rules\n") != NULL);
    // Its reports are resolved, as Lemmy does.
    bof_report_t list[8];
    bof_list_reports_t lreq = { .community = BOARD, .limit = 8 };
    bof_list_reports_response_t lres = { .reports = list };
    EXPECT_OK(bof_list_reports(NULL, &lreq, &lres));
    EXPECT_INT(list[0].id, r.id);
    EXPECT_INT(list[0].resolved, 1);
    EXPECT_STR(list[0].resolver, "boss");
    EXPECT(strstr(buf, "removed one") == NULL);

    // Its content gone already: not archived, so the other record.
    make_post("M.1700000102.A.102", "zed", "no file", 0);
    unlink(BDIR "/M.1700000102.A.102");
    n = read_dir(recs, 64);
    modlog_record(&bad, "badpost two");
    modlog_record(&plain, "removed two");
    req.post = ref(recs, n);
    EXPECT_OK(bof_remove_post(&mod, &req, &res));
    slurp(BDIR "/" FN_MODLOG, buf, sizeof(buf));
    EXPECT(strstr(buf, "removed two") != NULL);
    EXPECT(strstr(buf, "badpost two") == NULL);
}

static void
test_report_limits(void)
{
    bof_post_t recs[64];
    bof_actor_t pest = { .name = "pest" };
    bof_report_t r, list[16];
    char fn[32];
    int n;

    mkdir("etc", 0755);
    // A few posts reported against the site rules by one person.
    for (int i = 0; i < BOF_REPORT_RATE_MAX + 1; i++) {
        snprintf(fn, sizeof(fn), "M.17000002%02d.A.%03d", i, i);
        make_post(fn, "victim", "post", 0);
    }
    n = read_dir(recs, 64);
    for (int i = 0; i < BOF_REPORT_RATE_MAX; i++) {
        bof_create_report_t req = {
            .post = ref(recs, n - BOF_REPORT_RATE_MAX + i),
            .reason = "site", .violates_instance_rules = 1,
        };
        EXPECT_OK(bof_create_report(&pest, &req, &r));
        EXPECT_STR(r.bbs_community, BOARD);
    }
    bof_create_report_t more = {
        .post = ref(recs, n - BOF_REPORT_RATE_MAX - 1), .reason = "again",
    };
    EXPECT_INT(bof_create_report(&pest, &more, &r), BOF_ERR_RATE_LIMITED);

    // The site's list has them, with their boards.
    bof_list_reports_t lreq = { .community = NULL, .limit = 16 };
    bof_list_reports_response_t lres = { .reports = list };
    EXPECT_OK(bof_list_reports(NULL, &lreq, &lres));
    EXPECT(lres.count >= BOF_REPORT_RATE_MAX);
    EXPECT_STR(list[0].bbs_community, BOARD);
    EXPECT_INT(list[0].violates_instance_rules, 1);

    // The board's list has none of them: they are for the site.
    lreq.community = BOARD;
    EXPECT_OK(bof_list_reports(NULL, &lreq, &lres));
    for (int i = 0; i < lres.count; i++)
        EXPECT_INT(list[i].violates_instance_rules, 0);
}

// The last record archived in the time capsule of the board.
static int
last_archived(bof_post_t *fh)
{
    fileheader_t rec;
    int n = timecapsule_get_max_archive_number(DIRPATH, sizeof(rec));
    if (n < 1 || timecapsule_get_archive_blobs(DIRPATH, n - 1, 1, &rec,
                                               sizeof(rec)) < 1)
        return 0;
    bof_post_import_stored(fh, &rec);
    return 1;
}

static void
test_restore_post(void)
{
    bof_post_t recs[64], ar, updated;
    bof_actor_t mod = { .name = "boss", .from = "here", .bbs_role = "BM" };
    bof_post_result_t res;
    bof_post_response_t pres = { .bbs_header = &updated };
    bof_modlog_t log;
    char buf[4096];
    int n, i;

    // Removed with a tombstone: back in its place.
    make_post("M.1700000301.A.301", "yuki", "keep me", 0);
    make_post("M.1700000302.A.302", "yuki", "after", 0);
    n = read_dir(recs, 64);
    bof_remove_post_t rm = {
        .post = ref(recs, n - 1), .removed = 1, .reason = "oops",
        .bbs_keep_record = 1,
    };
    EXPECT_OK(bof_remove_post(&mod, &rm, &res));
    EXPECT(!exists(BDIR "/M.1700000301.A.301"));
    EXPECT(last_archived(&ar));
    EXPECT_STR(ar.bbs_post_file, "M.1700000301.A.301");
    // The recycle bin of bof has it last.
    {
        bof_post_t bin[4];
        bof_bbs_list_archived_posts_t lr = {
            .community = BOARD, .bbs_dir = DIRPATH, .limit = 4,
        };
        bof_bbs_list_archived_posts_response_t lo = { .posts = bin };
        EXPECT_OK(bof_bbs_list_archived_posts(&lr, &lo));
        EXPECT(lo.bbs_total >= 1);
        lr.start = lo.bbs_total - 1;
        EXPECT_OK(bof_bbs_list_archived_posts(&lr, &lo));
        EXPECT_INT(lo.count, 1);
        EXPECT_STR(bin[0].bbs_post_file, "M.1700000301.A.301");
        EXPECT_STR(bin[0].name, "keep me");
        lr.start = lo.bbs_total;
        EXPECT_OK(bof_bbs_list_archived_posts(&lr, &lo));
        EXPECT_INT(lo.count, 0);
    }
    modlog_record(&log, "restore");
    bof_bbs_restore_post_t rs = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_archived = &ar,
        .reason = "mistake", .bbs_modlog = &log,
    };
    EXPECT_OK(bof_bbs_restore_post(&mod, &rs, &pres));
    // The tombstone stays, and it is put back in the order of time.
    EXPECT_INT(read_dir(recs, 64), n + 1);
    n = read_dir(recs, 64);
    for (i = 0; i < n && strcmp(recs[i].bbs_post_file, "M.1700000301.A.301"); i++)
        ;
    EXPECT(i < n);
    EXPECT_STR(recs[i].name, "keep me");
    EXPECT_STR(recs[i].creator_name, "yuki");
    EXPECT_STR(recs[i + 1].bbs_post_file, "M.1700000302.A.302");
    slurp(BDIR "/M.1700000301.A.301", buf, sizeof(buf));
    EXPECT(strstr(buf, "the content of M.1700000301.A.301") != NULL);
    EXPECT(strstr(buf, "Restored by: boss (here)") != NULL);
    EXPECT(strstr(slurp(BDIR "/" FN_MODLOG, buf, sizeof(buf)),
                  " BM restore: mistake\n") != NULL);
    // Twice: it is there already.
    EXPECT_INT(bof_bbs_restore_post(&mod, &rs, &pres),
               BOF_ERR_COULDNT_UPDATE_POST);

    // Dropped from the list: back in the order of time.
    rm.post = ref(recs, i + 1);
    rm.bbs_keep_record = 0;
    EXPECT_OK(bof_remove_post(&mod, &rm, &res));
    EXPECT_INT(read_dir(recs, 64), n - 1);
    EXPECT(last_archived(&ar));
    EXPECT_OK(bof_bbs_restore_post(&mod, &rs, &pres));
    EXPECT_INT(read_dir(recs, 64), n);
    for (i = 0; i < n && strcmp(recs[i].bbs_post_file, "M.1700000301.A.301"); i++)
        ;
    EXPECT(i < n);
    EXPECT_STR(recs[i + 1].bbs_post_file, "M.1700000302.A.302");
}

static void
test_comment_from_text(void)
{
    bof_post_t recs[64];
    bof_actor_t me = { .name = "kate", .from = "1.2.3.4" };
    bof_comment_t cs[4];
    char line[ANSILINELEN], longtext[200];
    int n;

    // The room: the screen less the mark, the author and the date.
    int w = bof_bbs_comment_width("kate", 0);
    EXPECT_INT(bof_bbs_comment_width("kate", 1), w - 15);
    EXPECT_INT(bof_bbs_comment_width("kate12", 0), w - 2);
    // A line, cut to the room, control characters made spaces.
    memset(longtext, 'x', sizeof(longtext) - 1);
    longtext[sizeof(longtext) - 1] = 0;
    longtext[0] = '\t';
    bof_bbs_format_comment(line, sizeof(line), 1, "kate", longtext, NULL,
                           1700000000);
    EXPECT(strstr(line, "kate") != NULL);
    EXPECT(strchr(line, '\t') == NULL);
    EXPECT(line[strlen(line) - 1] == '\n');
    EXPECT(strlen(line) < 120);

    // CreateComment with only what was typed, as a gateway gives it.
    make_post("M.1700000501.A.501", "yuki", "talk", 0);
    n = read_dir(recs, 64);
    bof_create_comment_t c = {
        .post = ref(recs, n), .bbs_text = "hello\nthere", .bbs_vote = 1,
    };
    EXPECT_OK(bof_create_comment(&me, &c, NULL));
    bof_get_comments_t get = { .post = ref(recs, n), .limit = 4 };
    bof_get_comments_response_t gres = { .comments = cs };
    EXPECT_OK(bof_get_comments(&get, &gres));
    EXPECT_INT(gres.count, 1);
    EXPECT_STR(cs[0].creator, "kate");
    EXPECT_STR(cs[0].content, "hello there");
    EXPECT_INT(cs[0].bbs_width, w);
    // Neither content nor text.
    c.bbs_text = NULL;
    EXPECT_INT(bof_create_comment(&me, &c, NULL), BOF_ERR_INVALID_BODY_FIELD);
}

static void
test_files_extras(void)
{
    bof_post_t recs[64];
    bof_actor_t me = { .name = "voter" };
    bof_post_version_t ver;
    int n;

    make_post("M.1700000401.A.401", "abe", "extras", 0);
    n = read_dir(recs, 64);
    bof_post_ref_t post = ref(recs, n);

    // Counting comments in the record.
    fileheader_t counted;
    EXPECT_INT(bof_files_count_comments(DIRPATH, n, recs[n - 1].bbs_post_file,
                                        1700000999, 1, 0, 2, &counted), 0);
    EXPECT_INT(counted.comments, 2);
    EXPECT_INT(counted.upvote, 1);
    EXPECT_INT(counted.modified, 1700000999);

    // A vote alone is not kept by files.
    bof_create_post_like_t like = { .post = post, .score = 1 };
    EXPECT_INT(bof_create_post_like(&me, &like, NULL),
               BOF_ERR_BBS_STORAGE_NOT_SUPPORTED);

    // The version of the content, through the storage.
    EXPECT_OK(bof_bbs_get_post_body(&post, "extras.tmp", &ver));
    EXPECT(bof_bbs_post_version_matches(&post, &ver));
    spit(BDIR "/M.1700000401.A.401", "changed\n");
    EXPECT(!bof_bbs_post_version_matches(&post, &ver));
    unlink("extras.tmp");

    // The file to read: the post's own.
    char path[PATHLEN];
    EXPECT_OK(bof_bbs_get_post_file(&post, path, sizeof(path)));
    EXPECT_STR(path, BDIR "/M.1700000401.A.401");
    EXPECT_INT(bof_bbs_get_post_file(&post, path, 4),
               BOF_ERR_INVALID_BODY_FIELD);
    unlink(BDIR "/M.1700000401.A.401");
    EXPECT_INT(bof_bbs_get_post_file(&post, path, sizeof(path)),
               BOF_ERR_COULDNT_FIND_POST);
}

static void
test_create_with_content(void)
{
    bof_post_t fh, got, recs[64];
    bof_actor_t me = { .name = "erin", .from = "10.0.0.1" };
    bof_post_response_t res = { .bbs_header = &got };
    char path[PATHLEN], buf[4096];
    int n;

    // Named by bof, the content copied from the caller's file.
    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.creator_name, "erin", sizeof(fh.creator_name));
    strlcpy(fh.name, "drafted", sizeof(fh.name));
    spit("draft.tmp", "the whole post\n");
    bof_create_post_t req = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_header = &fh,
        .bbs_content_path = "draft.tmp",
    };
    EXPECT_OK(bof_create_post(&me, &req, &res));
    EXPECT(strncmp(got.bbs_post_file, "M.", 2) == 0);
    EXPECT(got.bbs_date[0] != 0);
    EXPECT_INT(got.updated_at, 0);         // the caller's (none here)
    EXPECT_STR(got.name, "drafted");
    n = read_dir(recs, 64);
    EXPECT_STR(recs[n - 1].bbs_post_file, got.bbs_post_file);
    snprintf(path, sizeof(path), BDIR "/%s", got.bbs_post_file);
    EXPECT_STR(slurp(path, buf, sizeof(buf)), "the whole post\n");
    EXPECT(exists("draft.tmp"));        // the caller's file stays
    unlink("draft.tmp");

    // With its site signature, written after the content.
    char want[512];
    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.creator_name, "erin", sizeof(fh.creator_name));
    spit("draft.tmp", "body\n");
    req.bbs_from = "10.0.0.2 (TW)";
    req.bbs_url = "https://example.org/x.html";
    EXPECT_OK(bof_create_post(&me, &req, &res));
    snprintf(path, sizeof(path), BDIR "/%s", got.bbs_post_file);
    snprintf(want, sizeof(want), "body\n\n--\n" STR_POST_MARK STR_POST_ORIGIN
             " " BBSNAME "(" MYHOSTNAME "), " STR_POST_FROM " 10.0.0.2 (TW)\n"
             STR_POST_MARK URL_DISPLAYNAME ": https://example.org/x.html\n");
    EXPECT_STR(slurp(path, buf, sizeof(buf)), want);
    req.bbs_from = req.bbs_url = NULL;
    unlink("draft.tmp");

    // Files have no Markdown: only nest.svc renders it.
    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.creator_name, "erin", sizeof(fh.creator_name));
    strlcpy(fh.name, "md", sizeof(fh.name));
    bof_create_post_t md = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_header = &fh,
        .body = "# md", .bbs_body_format = BOF_BODY_FORMAT_MARKDOWN,
    };
    n = read_dir(recs, 64);
    EXPECT_INT(bof_create_post(&me, &md, &res), BOF_ERR_BBS_STORAGE_NOT_SUPPORTED);
    EXPECT_INT(read_dir(recs, 64), n);

    // Named beforehand (to put its address in it).
    memset(&fh, 0, sizeof(fh));
    EXPECT_OK(bof_bbs_name_post(BOARD, &fh));
    EXPECT(strncmp(fh.bbs_post_file, "M.", 2) == 0);
    snprintf(path, sizeof(path), BDIR "/%s", fh.bbs_post_file);
    EXPECT(exists(path));
    EXPECT_INT(bof_bbs_name_post("NoSuchBoard", &fh),
               BOF_ERR_COULDNT_FIND_COMMUNITY);

    // From the body alone (a Lemmy client): written as the editor does.
    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.creator_name, "erin", sizeof(fh.creator_name));
    strlcpy(fh.name, "from the web", sizeof(fh.name));
    req.bbs_content_path = NULL;
    req.body = "line one\n\x1e" "line two";  // no comment lines from it
    req.bbs_nickname = "Erin";
    EXPECT_OK(bof_create_post(&me, &req, &res));
    snprintf(path, sizeof(path), BDIR "/%s", got.bbs_post_file);
    slurp(path, buf, sizeof(buf));
    EXPECT(strstr(buf, STR_AUTHOR1 " erin (Erin) " STR_POST1 " " BOARD "\n")
           == buf);
    EXPECT(strstr(buf, "\n" STR_POST_TITLE " from the web\n") != NULL);
    EXPECT(strstr(buf, "\n\nline one\nline two\n\n--\n" STR_POST_MARK
                  STR_POST_ORIGIN) != NULL);
    EXPECT(strstr(buf, STR_POST_FROM " 10.0.0.1\n") != NULL);

    // Not both.
    req.bbs_content_path = "x";
    EXPECT_INT(bof_create_post(&me, &req, &res), BOF_ERR_INVALID_BODY_FIELD);
}

static void
test_tombstone_titles(void)
{
    fileheader_t fh;
    bof_post_t p;

    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.filename, "M.1700000009.A.009", sizeof(fh.filename));
    strlcpy(fh.owner, "erin", sizeof(fh.owner));
    bof_files_set_tombstone(&fh, NULL, "erin");
    bof_post_import(&p, &fh);
    EXPECT_STR(p.name, STR_SAFEDEL_TITLE " [erin]");
    EXPECT_STR(fh.owner, "-");

    // The fields are rewritten whole: nothing is left of the old values after
    // the end of the new ones (what was after the end of the new value is
    // cleared).
    memset(&fh, 'x', sizeof(fh));
    fh.filemode = 0;
    strlcpy(fh.filename, "M.1700000009.A.009", sizeof(fh.filename));
    strlcpy(fh.owner, "erin", sizeof(fh.owner));
    bof_files_set_tombstone(&fh, NULL, "erin");
    bof_post_import(&p, &fh);
    EXPECT_STR(p.name, STR_SAFEDEL_TITLE " [erin]");
    EXPECT_STR(fh.owner, "-");
    for (size_t k = strlen(fh.owner); k < sizeof(fh.owner); k++)
        EXPECT_INT(fh.owner[k], 0);
    for (size_t k = strlen(fh.filename); k < sizeof(fh.filename); k++)
        EXPECT_INT(fh.filename[k], 0);
    for (size_t k = strlen(fh.title); k < sizeof(fh.title); k++)
        EXPECT_INT(fh.title[k], 0);
}

// The comments of a post are the lines after its origin line: lines of the
// body that look like comments (a crosspost copies another post with its
// comments) are not.
static void
test_comments_after_origin(void)
{
    bof_post_t recs[64];
    bof_actor_t zed = { .name = "zed" }, mod = { .name = "boss" };
    bof_comment_t cs[4];
    char copied[ANSILINELEN], mine[ANSILINELEN], origin[ANSILINELEN];
    char buf[4096];
    int n;

    make_post("M.1700000801.A.801", "kate", "crossposted", 0);
    n = read_dir(recs, 64);
    bof_format_comment_line(copied, sizeof(copied), RECTYPE_GOOD, "zed", 20,
                             "copied", " 01/01 00:00");
    bof_format_comment_line(mine, sizeof(mine), RECTYPE_GOOD, "ivan", 20,
                             "real", " 01/02 00:00");
    snprintf(origin, sizeof(origin), "%s",
             STR_POST_MARK STR_POST_ORIGIN " " BBSNAME "(" MYHOSTNAME ")");
    // The copied post (with its origin and comments), then the origin of
    // this one, then its comments.
    snprintf(buf, sizeof(buf), "body\n--\n%s\n%s\n--\n%s\n%s", origin, copied,
             origin, mine);
    spit(BDIR "/M.1700000801.A.801", buf);

    bof_get_comments_t get = { .post = ref(recs, n), .limit = 4 };
    bof_get_comments_response_t gres = { .comments = cs };
    EXPECT_OK(bof_get_comments(&get, &gres));
    EXPECT_INT(gres.count, 1);
    EXPECT_STR(cs[0].creator, "ivan");
    EXPECT_INT(cs[0].bbs_floor, 1);

    // The line copied cannot be edited or removed as a comment.
    bof_edit_comment_t ec = {
        .post = ref(recs, n), .bbs_floor = 1, .bbs_creator = "zed",
        .bbs_old_content = "copied", .content = "changed",
    };
    EXPECT(bof_edit_comment(&zed, &ec, NULL) != BOF_OK);
    bof_remove_comment_t rm = {
        .removed = 1,
        .post = ref(recs, n), .bbs_vote = 1, .bbs_author = "zed",
        .bbs_content = "copied", .reason = "x",
    };
    EXPECT_INT(bof_remove_comment(&mod, &rm, NULL),
               BOF_ERR_COULDNT_FIND_COMMENT);
    rm.bbs_author = "ivan";
    rm.bbs_content = "real";
    EXPECT_OK(bof_remove_comment(&mod, &rm, NULL));
    // The body is as it was.
    EXPECT(strstr(slurp(BDIR "/M.1700000801.A.801", buf, sizeof(buf)),
                  "copied") != NULL);
}

static void
test_ids(void)
{
    bof_post_t recs[64], fh;
    bof_post_id_t id = 1;
    bof_post_key_t key;
    int n = read_dir(recs, 64);

    // Comment IDs are the post and the floor, as nest.svc makes them.
    bof_post_id_t p;
    int floor;
    EXPECT(bof_comment_id(123, 4) == ((int64_t)123 << 16 | 4));
    EXPECT_INT(bof_comment_id_split(bof_comment_id(123, 4), &p, &floor), 1);
    EXPECT_INT(p, 123);
    EXPECT_INT(floor, 4);
    EXPECT(bof_comment_id(0, 1) == 0);
    EXPECT(bof_comment_id(1, BOF_FLOOR_MAX + 1) == 0);
    EXPECT_INT(bof_comment_id_split(5, &p, &floor), 0);

    // The files keep no IDs.
    bof_post_ref_t r = ref(recs, 2);
    EXPECT_INT(bof_bbs_get_post_id(&r, &id), BOF_ERR_BBS_STORAGE_NOT_SUPPORTED);
    EXPECT_INT(id, 0);
    EXPECT_INT(bof_bbs_get_post_key(1, &key),
               BOF_ERR_BBS_STORAGE_NOT_SUPPORTED);

    // A post found by its board and file.
    bof_found_post_t found = { .bbs_header = &fh };
    memset(&key, 0, sizeof(key));
    strlcpy(key.community, BOARD, sizeof(key.community));
    strlcpy(key.bbs_post_file, recs[n - 1].bbs_post_file,
            sizeof(key.bbs_post_file));
    EXPECT_OK(bof_bbs_find_post(&key, &found));
    EXPECT_INT(found.bbs_index, n);
    EXPECT_STR(fh.bbs_post_file, recs[n - 1].bbs_post_file);
    EXPECT_STR(found.bbs_dir, DIRPATH);
    strlcpy(key.bbs_post_file, "M.1.A.000", sizeof(key.bbs_post_file));
    EXPECT_INT(bof_bbs_find_post(&key, &found), BOF_ERR_COULDNT_FIND_POST);
    strlcpy(key.community, "NoSuchBoard", sizeof(key.community));
    EXPECT_INT(bof_bbs_find_post(&key, &found),
               BOF_ERR_COULDNT_FIND_COMMUNITY);
    strlcpy(key.community, "../x", sizeof(key.community));
    EXPECT_INT(bof_bbs_find_post(&key, &found), BOF_ERR_INVALID_BODY_FIELD);
}

// An actor with a person (a gateway): bof takes the post from the files,
// not from the request, and the post or comment is the actor's.
static void
test_gateway_actor(void)
{
    bof_post_t recs[64], fh, forged, made;
    bof_person_t lin = {
        .id = 9, .name = "lin", .bbs_local_user = 9,
        .bbs_perms = PERM_BASIC | PERM_ACCEPTED | PERM_POST,
        .bbs_numlogindays = 100,
    };
    bof_actor_t me = { .name = "lin", .from = "1.2.3.4", .bbs_person = &lin };
    bof_comment_t cs[4];
    char line[ANSILINELEN], buf[4096];
    int n;

    // The board in the board cache, as the BBS keeps it.
    SHM = calloc(1, sizeof(SHM_t));
    bcache = SHM->bcache;
    strlcpy(bcache[0].brdname, BOARD, sizeof(bcache[0].brdname));
    SHM->Bnumber = 1;
    SHM->bsorted[0][0] = 0;

    // CreatePost: from its title and body only, as the actor's.
    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.name, "hi", sizeof(fh.name));
    strlcpy(fh.creator_name, "sysop", sizeof(fh.creator_name));
    fh.bbs_modes = FILE_MARKED;
    fh.bbs_money = 100;
    bof_create_post_t cp = {
        .community = BOARD, .bbs_dir = "home/l/lin/.DIR", .bbs_header = &fh,
        .body = "hello\n",
    };
    bof_post_response_t pres = { .bbs_header = &made };
    EXPECT_OK(bof_create_post(&me, &cp, &pres));
    n = read_dir(recs, 64);
    EXPECT_STR(recs[n - 1].creator_name, "lin");
    EXPECT_STR(recs[n - 1].name, "hi");
    EXPECT_INT(recs[n - 1].bbs_modes, 0);
    EXPECT_INT(recs[n - 1].bbs_money, 0);
    // Not from a file of the caller's, nor with a title of control codes.
    cp.bbs_content_path = "/etc/passwd";
    cp.body = NULL;
    EXPECT_INT(bof_create_post(&me, &cp, NULL), BOF_ERR_INVALID_BODY_FIELD);
    cp.bbs_content_path = NULL;
    cp.body = "x";
    strlcpy(fh.name, "\033[1;31mred", sizeof(fh.name));
    EXPECT_INT(bof_create_post(&me, &cp, NULL), BOF_ERR_INVALID_BODY_FIELD);

    // A post of someone else, with a record made up by the caller: the
    // record in the list is what counts.
    make_post("M.1700000901.A.901", "kate", "theirs", 0);
    n = read_dir(recs, 64);
    forged = recs[n - 1];
    strlcpy(forged.creator_name, "lin", sizeof(forged.creator_name));
    bof_post_ref_t r = {
        .community = BOARD, .bbs_dir = "home/k/kate/.DIR", .bbs_index = 1,
        .bbs_header = &forged,
    };
    bof_edit_post_t edit = { .post = r, .name = "mine" };
    EXPECT_INT(bof_edit_post(&me, &edit, NULL), BOF_ERR_NO_POST_EDIT_ALLOWED);
    bof_delete_post_t del = { .post = r, .deleted = 1 };
    EXPECT_INT(bof_delete_post(&me, &del, NULL), BOF_ERR_NO_POST_EDIT_ALLOWED);
    EXPECT_INT(read_dir(recs, 64), n);
    // DeletePost is the creator's only, not a moderator's (as in Lemmy):
    // moderators remove others' posts with RemovePost.
    bof_person_t boss = {
        .name = "boss", .bbs_perms = PERM_BASIC | PERM_ACCEPTED | PERM_POST,
        .admin = 1,
    };
    bof_actor_t mod = { .name = "boss", .bbs_person = &boss };
    EXPECT_INT(bof_delete_post(&mod, &del, NULL), BOF_ERR_NO_POST_EDIT_ALLOWED);
    EXPECT_INT(read_dir(recs, 64), n);
    // Nor an account made after the post, with the name of its creator.
    bof_person_t later = { .name = "kate", .published = 1800000000 };
    bof_actor_t kate = { .name = "kate", .bbs_person = &later };
    EXPECT_INT(bof_delete_post(&kate, &del, NULL),
               BOF_ERR_NO_POST_EDIT_ALLOWED);
    EXPECT_INT(read_dir(recs, 64), n);

    // CreateComment: the line is bof's, not the caller's.
    bof_create_comment_t cc = {
        .post = r, .content = "\033[1;37m\xb1\xc0 sysop: forged\n",
    };
    EXPECT_INT(bof_create_comment(&me, &cc, NULL), BOF_ERR_INVALID_BODY_FIELD);
    cc.content = NULL;
    cc.bbs_text = "nice";
    cc.bbs_vote = 1;
    EXPECT_OK(bof_create_comment(&me, &cc, NULL));
    bof_get_comments_t get = { .post = ref(recs, n), .limit = 4 };
    bof_get_comments_response_t gres = { .comments = cs };
    EXPECT_OK(bof_get_comments(&get, &gres));
    EXPECT_INT(gres.count, 1);
    EXPECT_STR(cs[0].creator, "lin");

    // EditComment: only one's own, as the file has it.
    bof_format_comment_line(line, sizeof(line), RECTYPE_GOOD, "kate", 20,
                             "by kate", " 01/01 00:00");
    snprintf(buf, sizeof(buf), "body\n%s", line);
    spit(BDIR "/M.1700000901.A.901", buf);
    bof_edit_comment_t ec = {
        .post = r, .bbs_floor = 1, .bbs_creator = "lin",
        .bbs_old_content = "by kate", .content = "by lin",
    };
    EXPECT_INT(bof_edit_comment(&me, &ec, NULL),
               BOF_ERR_NO_COMMENT_EDIT_ALLOWED);
    ec.bbs_creator = "kate";
    EXPECT_INT(bof_edit_comment(&me, &ec, NULL),
               BOF_ERR_NO_COMMENT_EDIT_ALLOWED);
    ec.bbs_floor = 9;
    ec.bbs_creator = "lin";
    EXPECT_INT(bof_edit_comment(&me, &ec, NULL), BOF_ERR_COULDNT_FIND_COMMENT);

    // Names that would leave the board, from any caller.
    bof_actor_t sys = { .name = "sysop" };
    strlcpy(fh.name, "t", sizeof(fh.name));
    strlcpy(fh.bbs_post_file, ".DIR", sizeof(fh.bbs_post_file));
    cp.bbs_dir = DIRPATH;
    EXPECT_INT(bof_create_post(&sys, &cp, NULL), BOF_ERR_INVALID_BODY_FIELD);
    bof_get_posts_t gp = {
        .community = BOARD, .bbs_dir = "home/k/kate/.DIR", .bbs_start = 1,
        .limit = 4,
    };
    bof_get_posts_response_t gpres = { .posts = recs };
    EXPECT_INT(bof_get_posts(&gp, &gpres), BOF_ERR_INVALID_BODY_FIELD);
    gp.bbs_dir = BDIR "/../../../etc/x";
    EXPECT_INT(bof_get_posts(&gp, &gpres), BOF_ERR_INVALID_BODY_FIELD);
    bof_post_version_t ver;
    EXPECT_INT(bof_bbs_get_post_body(&get.post, "../x", &ver),
               BOF_ERR_INVALID_BODY_FIELD);

    free(SHM);
    SHM = NULL;
    bcache = NULL;
}


// EditPost with the body in memory and no version: over what is there.
static void
test_edit_body_in_memory(void)
{
    bof_post_t recs[64], updated;
    bof_actor_t me = { .name = "sysop" };
    bof_post_response_t res = { .bbs_header = &updated };
    char buf[256];
    int n;

    make_post("M.1700000090.A.090", "frank", "in memory", 0);
    n = read_dir(recs, 64);
    EXPECT_STR(recs[n - 1].bbs_post_file, "M.1700000090.A.090");
    bof_edit_post_t mem = { .post = ref(recs, n), .body = "new body\n" };
    EXPECT_OK(bof_edit_post(&me, &mem, &res));
    EXPECT_INT(res.bbs_body_saved, 1);
    EXPECT_STR(slurp(BDIR "/M.1700000090.A.090", buf, sizeof(buf)), "new body\n");
    EXPECT_INT(read_dir(recs, 64), n);
    mem.bbs_body_path = "draft.tmp";
    EXPECT_INT(bof_edit_post(&me, &mem, &res), BOF_ERR_INVALID_BODY_FIELD);
    // Files have no Markdown.
    bof_body_format_t md = BOF_BODY_FORMAT_MARKDOWN;
    mem.bbs_body_path = NULL;
    mem.bbs_body_format = &md;
    EXPECT_INT(bof_edit_post(&me, &mem, &res), BOF_ERR_BBS_STORAGE_NOT_SUPPORTED);
}

int
main(void)
{
    setup();
    RUN(test_delete_post);
    RUN(test_remove_post);
    RUN(test_edit_post);
    RUN(test_hide_feature_score);
    RUN(test_prune);
    RUN(test_create_post_and_comment);
    RUN(test_remove_comment);
    RUN(test_old_removed_note);
    RUN(test_edit_post_body);
    RUN(test_replace_post_other_fs);
    RUN(test_mask_post);
    RUN(test_crosspost);
    RUN(test_remove_posts);
    RUN(test_modlog_with_actions);
    RUN(test_get_posts);
    RUN(test_get_posts_read);
    RUN(test_edit_comment);
    RUN(test_reports);
    RUN(test_remove_post_modlog);
    RUN(test_report_limits);
    RUN(test_restore_post);
    RUN(test_comment_from_text);
    RUN(test_files_extras);
    RUN(test_tombstone_titles);
    RUN(test_quiet_edit_and_purge);
    RUN(test_comments_after_origin);
    RUN(test_ids);
    RUN(test_create_with_content);
    RUN(test_gateway_actor);
    RUN(test_hide_kept);
    RUN(test_edit_body_in_memory);
    cleanup();
    return bof_test_report();
}
