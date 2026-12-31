/*
 * Tests of the nest.svc backend of bof, against a fake nest.svc that
 * answers each command with a canned reply and records what it got.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "bbs.h"
#include "bof_test.h"
#include "records.h"
#include "files.h"
#include "bof_storage.h"
#include "svcmsg.h"

// Accounts for bof (bof_accounts_set()), instead of the person SHM: at
// slots 1 to 8.
static bof_bbs_account_t test_accounts[8];

static int
test_account_search(const char *userid)
{
    for (int i = 0; i < 8; i++)
        if (test_accounts[i].name[0] && !strcasecmp(test_accounts[i].name, userid))
            return test_accounts[i].id;
    return 0;
}

static int
test_account_query(int id, bof_bbs_account_t *out)
{
    for (int i = 0; i < 8; i++)
        if (test_accounts[i].name[0] && test_accounts[i].id == id) {
            *out = test_accounts[i];
            return 0;
        }
    return -1;
}

static const bof_accounts_ops_t test_accounts_ops = {
    test_account_search, test_account_query,
};

static void
add_test_account(int unum, const char *userid, uint32_t firstlogin,
                 uint32_t person_id)
{
    bof_bbs_account_t *u = &test_accounts[unum - 1];
    memset(u, 0, sizeof(*u));
    strlcpy(u->name, userid, sizeof(u->name));
    u->published_at = firstlogin;
    u->id = (bof_person_id_t)person_id;
    u->bbs_perms = PERM_BASIC;
    bof_accounts_set(&test_accounts_ops);
    // No person.svc in tests.
    person_svc_set_socket("/nonexistent/person.svc.sock");
}
#include "fake_svc.h"
#include <sys/un.h>

// A record whose action has a text to look for.
static bof_modlog_t *
modlog_record(bof_modlog_t *m, const char *action)
{
    bof_modlog_init(m, BOF_MODLOG_REMOVE_POST);
    strlcpy(m->action, action, sizeof(m->action));
    return m;
}

int bof_test_failures;

#define BOARD "Test"
#define BDIR "boards/T/" BOARD
#define DIRPATH BDIR "/.DIR"
#define SOCK "nest.svc.sock"   /* bof_nest_set_socket() */

/* ------------------------------------------------------------------------
 * The fake nest.svc
 * ------------------------------------------------------------------------ */

static pthread_mutex_t lock = PTHREAD_MUTEX_INITIALIZER;
// The requests: the command, then a line "<key>=<value>" for each field.
static char got[64][4096];
static int ngot;
static struct {
    char cmd[64], head[8];
    svcmsg_t fields;
} replies[64];
static int nreplies;
// What nest.svc does besides answering (e.g. writing files), if set; it
// gives the name of an error, or NULL.
static const char *(*effect)(const char *cmd, const svcmsg_t *req);

// The reply to cmd from now on: OK or ERR, and its fields "<key>=<value>".
#define reply(...) set_reply(__VA_ARGS__, NULL)

static void
set_reply(const char *cmd, const char *head, ...)
{
    const char *f;
    va_list ap;
    int i;

    pthread_mutex_lock(&lock);
    for (i = 0; i < nreplies && strcmp(replies[i].cmd, cmd) != 0; i++)
        ;
    if (i >= (int)(sizeof(replies) / sizeof(replies[0]))) {
        fprintf(stderr, "too many replies\n");
        abort();
    }
    if (i == nreplies)
        nreplies++;
    strlcpy(replies[i].cmd, cmd, sizeof(replies[i].cmd));
    strlcpy(replies[i].head, head, sizeof(replies[i].head));
    svcmsg_free(&replies[i].fields);
    va_start(ap, head);
    while ((f = va_arg(ap, const char *))) {
        char key[64];
        size_t n = strcspn(f, "=");
        snprintf(key, sizeof(key), "%.*s", (int)n, f);
        svcmsg_add_str(&replies[i].fields, key, f + n + 1);
    }
    va_end(ap);
    pthread_mutex_unlock(&lock);
}

static void
forget(void)
{
    pthread_mutex_lock(&lock);
    ngot = 0;
    pthread_mutex_unlock(&lock);
}

// Whether a request cmd with all of the fields "<key>=<value>" was received.
#define received(...) find_request(__VA_ARGS__, NULL)

static int
find_request(const char *cmd, ...)
{
    int found = 0;

    pthread_mutex_lock(&lock);
    for (int i = 0; i < ngot && !found; i++) {
        size_t n = strlen(cmd);
        const char *f;
        va_list ap;

        found = strncmp(got[i], cmd, n) == 0 && got[i][n] == '\n';
        va_start(ap, cmd);
        while (found && (f = va_arg(ap, const char *))) {
            char line[2048];
            snprintf(line, sizeof(line), "\n%s\n", f);
            found = strstr(got[i], line) != NULL;
        }
        va_end(ap);
    }
    pthread_mutex_unlock(&lock);
    return found;
}

// Whether a request cmd with a field key was received.
static int
received_key(const char *cmd, const char *key)
{
    char k[64];
    int found = 0;

    snprintf(k, sizeof(k), "\n%s=", key);
    pthread_mutex_lock(&lock);
    for (int i = 0; i < ngot && !found; i++)
        found = strncmp(got[i], cmd, strlen(cmd)) == 0 &&
            got[i][strlen(cmd)] == '\n' && strstr(got[i], k);
    pthread_mutex_unlock(&lock);
    return found;
}

static void
note_request(const char *cmd, const svcmsg_t *req)
{
    const char *key, *v;
    size_t pos = 0;

    if (ngot == 64)
        return;
    char *out = got[ngot++];
    snprintf(out, sizeof(got[0]), "%s\n", cmd);
    while ((v = svcmsg_next(req, &pos, &key, NULL))) {
        size_t n = strlen(out);
        snprintf(out + n, sizeof(got[0]) - n, "%s=%s\n", key, v);
    }
}

static const char *
answer(const char *cmd, const svcmsg_t *req, svcmsg_t *reply)
{
    const char *head = "ERR", *error = "unknown";

    pthread_mutex_lock(&lock);
    note_request(cmd, req);
    for (int i = 0; i < nreplies; i++)
        if (strcmp(replies[i].cmd, cmd) == 0) {
            const svcmsg_t *f = &replies[i].fields;

            head = replies[i].head;
            svcmsg_free(reply);
            if (f->len && (reply->buf = malloc(f->len))) {
                memcpy(reply->buf, f->buf, f->len);
                reply->len = f->len;
            }
            error = NULL;
        }
    const char *e = effect ? effect(cmd, req) : NULL;
    pthread_mutex_unlock(&lock);
    if (e)
        error = e;
    if (error) {
        head = "ERR";
        svcmsg_free(reply);
        svcmsg_add_str(reply, "error", error);
    }
    return head;
}

/* ------------------------------------------------------------------------
 * The board
 * ------------------------------------------------------------------------ */

static bof_post_t
make_post(const char *filename)
{
    bof_post_t fh;
    char path[PATHLEN];
    FILE *fp;

    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.bbs_post_file, filename, sizeof(fh.bbs_post_file));
    strlcpy(fh.creator_name, "alice", sizeof(fh.creator_name));
    strlcpy(fh.name, "hello", sizeof(fh.name));
    strlcpy(fh.bbs_date, " 1/01", sizeof(fh.bbs_date));
    snprintf(path, sizeof(path), BDIR "/%s", filename);
    fp = fopen(path, "w");
    fprintf(fp, "the content of %s\n", filename);
    fclose(fp);
    fp = fopen(DIRPATH, "a");
    write_records(fp, &fh, 1);
    fclose(fp);
    return fh;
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

static const bof_actor_t alice = {
    .name = "alice", .from = "127.0.0.1", .bbs_local_user = 42,
};

// The fields of a post, and the person IDs of the actors in nest.svc.
#define POST_IN(board, file) "community_name=" board, "bbs_post_file=" file
#define POST(file) POST_IN(BOARD, file)
#define ALICE_ID "9223372036854775850"
#define BOSS_ID "9223372036854775815"
#define SPAMMER_ID "9223372036854775907"
#define CREATOR_ALICE "creator_name=alice", "creator_id=" ALICE_ID
#define BY_ALICE "person_name=alice", "person_id=" ALICE_ID
#define BY_BOSS "person_name=boss", "person_id=" BOSS_ID

/* ------------------------------------------------------------------------
 * Tests
 * ------------------------------------------------------------------------ */

static void
test_create_post(void)
{
    bof_post_t fh, recs[4];
    FILE *fp = fopen("draft.tmp", "w");

    fprintf(fp, "a new post\n");
    fclose(fp);
    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.bbs_post_file, "M.100.A.AAA", sizeof(fh.bbs_post_file));
    strlcpy(fh.creator_name, "alice", sizeof(fh.creator_name));
    strlcpy(fh.name, "new", sizeof(fh.name));

    bof_create_post_t req = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_header = &fh,
        .bbs_content_path = "draft.tmp",
    };

    // nest.svc fails: nothing in the list.
    forget();
    reply("CREATE_POST", "ERR", "error=down");
    EXPECT_INT(bof_create_post(&alice, &req, NULL),
               BOF_ERR_COULDNT_CREATE_POST);
    EXPECT_INT(read_dir(recs, 4), 0);

    forget();
    reply("CREATE_POST", "OK");
    EXPECT_OK(bof_create_post(&alice, &req, NULL));
    EXPECT(received("CREATE_POST", POST("M.100.A.AAA"), CREATOR_ALICE,
                    "name=new", "body=a new post\n", "bbs_body_format=bbs"));
    EXPECT(!received_key("CREATE_POST", "bbs_from"));
    EXPECT(!received_key("CREATE_POST", "bbs_new_id"));
    EXPECT_INT(read_dir(recs, 4), 1);
    EXPECT_STR(recs[0].bbs_post_file, "M.100.A.AAA");

    // A crosspost names where it came from.
    strlcpy(fh.bbs_post_file, "M.101.A.BBB", sizeof(fh.bbs_post_file));
    req.bbs_crosspost_community = "Other";
    req.bbs_crosspost_file = "M.99.A.CCC";
    reply("BBS_CREATE_CROSSPOST", "OK");
    forget();
    EXPECT_OK(bof_create_post(&alice, &req, NULL));
    EXPECT(received("BBS_CREATE_CROSSPOST", POST_IN("Other", "M.99.A.CCC"),
                    "to_community_name=" BOARD, "to_bbs_post_file=M.101.A.BBB",
                    CREATOR_ALICE, "bbs_exempt=0"));

    // An exempt one says so.
    strlcpy(fh.bbs_post_file, "M.102.A.DDD", sizeof(fh.bbs_post_file));
    req.bbs_crosspost_exempt = 1;
    forget();
    EXPECT_OK(bof_create_post(&alice, &req, NULL));
    EXPECT(received("BBS_CREATE_CROSSPOST", POST_IN("Other", "M.99.A.CCC"),
                    "to_community_name=" BOARD, "to_bbs_post_file=M.102.A.DDD",
                    CREATOR_ALICE, "bbs_exempt=1"));

    // The site signature goes apart from the content.
    strlcpy(fh.bbs_post_file, "M.103.A.EEE", sizeof(fh.bbs_post_file));
    req.bbs_crosspost_community = req.bbs_crosspost_file = NULL;
    req.bbs_crosspost_exempt = 0;
    req.bbs_url = "u";
    forget();
    EXPECT_OK(bof_create_post(&alice, &req, NULL));
    // STR_POST_MARK URL_DISPLAYNAME ": u\n" in UTF-8
    EXPECT(received("CREATE_POST", POST("M.103.A.EEE"),
                    "bbs_url=u"));
    req.bbs_url = NULL;
    unlink("draft.tmp");
}

// A dual-color character (its DBCS split by SGR), as in a signature,
// reaches nest.svc as SGR 66 (merged into the SGR before it, as
// big5uao.DecodeSGR66 does) and the whole character.
static void
test_create_post_dual_color(void)
{
    bof_post_t fh;
    FILE *fp = fopen("draft.tmp", "w");

    // Big5 "\xa7\xda" is U+6211.
    fprintf(fp, "body\n--\n\x1b[33m\xa7\x1b[1;31m\xda\x1b[m\xa7\x1b[32m\xda\n");
    fclose(fp);
    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.bbs_post_file, "M.110.A.AAA", sizeof(fh.bbs_post_file));
    strlcpy(fh.creator_name, "alice", sizeof(fh.creator_name));
    strlcpy(fh.name, "dual", sizeof(fh.name));

    bof_create_post_t req = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_header = &fh,
        .bbs_content_path = "draft.tmp",
    };

    forget();
    reply("CREATE_POST", "OK");
    EXPECT_OK(bof_create_post(&alice, &req, NULL));
    EXPECT(received("CREATE_POST", "body=body\n--\n"
                    "\x1b[33;66;1;31m\xe6\x88\x91"
                    "\x1b[;66;32m\xe6\x88\x91\n"));
    unlink("draft.tmp");
}

// The names of system posters (Big5 on a Big5 BBS) go to nest.svc in
// UTF-8 and come back in Big5.
static void
test_system_owner_names(void)
{
#define SYS_UTF8 "[\xe7\xb3\xbb\xe7\xb5\xb1]"

    bof_post_t fh;
    FILE *fp = fopen("draft.tmp", "w");

    fprintf(fp, "a system post\n");
    fclose(fp);
    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.bbs_post_file, "M.120.A.AAA", sizeof(fh.bbs_post_file));
    strlcpy(fh.creator_name, SYS_UTF8, sizeof(fh.creator_name));
    strlcpy(fh.name, "sys", sizeof(fh.name));

    bof_create_post_t req = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_header = &fh,
        .bbs_content_path = "draft.tmp",
    };

    forget();
    reply("CREATE_POST", "OK");
    EXPECT_OK(bof_create_post(&alice, &req, NULL));
    EXPECT(received("CREATE_POST", POST("M.120.A.AAA"),
                    "creator_name=" SYS_UTF8, "creator_id=0"));
    unlink("draft.tmp");

    bof_post_t post = make_post("M.121.A.AAA"), recs[8];
    bof_crosspost_t cps[1];
    bof_list_crossposts_t lreq = {
        .post = {
            .community = BOARD, .bbs_dir = DIRPATH,
            .bbs_index = read_dir(recs, 8), .bbs_header = &post,
        },
        .limit = 1,
    };
    bof_list_crossposts_response_t res = { .crossposts = cps };

    forget();
    reply("BBS_GET_CROSSPOSTS", "OK", POST_IN("Other", "M.1.A.AAA"),
          "creator_name=" SYS_UTF8, "published_at=1700000000");
    EXPECT_OK(bof_list_crossposts(&alice, &lreq, &res));
    EXPECT_INT(res.count, 1);
    EXPECT_STR(cps[0].creator, SYS_UTF8);
#undef SYS_UTF8
}

static void
test_comments(void)
{
    bof_post_t fh = make_post("M.200.A.AAA"), updated, recs[8];
    int n = read_dir(recs, 8);
    bof_create_comment_t req = {
        .post = {
            .community = BOARD, .bbs_dir = DIRPATH, .bbs_index = n,
            .bbs_header = &fh,
        },
        .content = "nice", .bbs_text = "nice", .bbs_vote = 1,
    };
    bof_comment_response_t res = { .bbs_header = &updated };

    forget();
    reply("CREATE_COMMENT", "OK", "bbs_floor=3", "published_at=1700000000",
          "bbs_merged=0");
    EXPECT_OK(bof_create_comment(&alice, &req, &res));
    EXPECT(received("CREATE_COMMENT", POST("M.200.A.AAA"), CREATOR_ALICE,
                    "bbs_ip=127.0.0.1", "bbs_type=1", "content=nice"));
    EXPECT_INT(res.bbs_floor, 3);
    EXPECT_INT(res.bbs_merged, 0);
    EXPECT_INT(updated.comments, 1);
    EXPECT_INT(updated.updated_at, 1700000000);
    read_dir(recs, 8);
    EXPECT_INT(recs[n - 1].comments, 1);

    // Merged into the previous one: no new comment.
    fh = updated;
    reply("CREATE_COMMENT", "OK", "bbs_floor=3", "published_at=1700000001",
          "bbs_merged=1");
    EXPECT_OK(bof_create_comment(&alice, &req, &res));
    EXPECT_INT(res.bbs_merged, 1);
    EXPECT_INT(updated.comments, 1);
    EXPECT_INT(updated.updated_at, 1700000001);

    // nest.svc fails: the record stays.
    fh = updated;
    reply("CREATE_COMMENT", "ERR", "error=down");
    EXPECT_INT(bof_create_comment(&alice, &req, &res),
               BOF_ERR_COULDNT_CREATE_COMMENT);
    read_dir(recs, 8);
    EXPECT_INT(recs[n - 1].updated_at, 1700000001);

    // The post has too many of them.
    reply("CREATE_COMMENT", "ERR", "error=bbs_post_too_large");
    EXPECT_INT(bof_create_comment(&alice, &req, &res),
               BOF_ERR_BBS_POST_TOO_LARGE);
}

// A write to a locked community fails with its own error, also kept as
// the last write error; other failures keep theirs.
static void
test_community_locked(void)
{
    bof_post_t fh = make_post("M.250.A.AAA"), updated, recs[8];
    int n = read_dir(recs, 8);
    bof_create_comment_t req = {
        .post = {
            .community = BOARD, .bbs_dir = DIRPATH, .bbs_index = n,
            .bbs_header = &fh,
        },
        .content = "nice", .bbs_text = "nice", .bbs_vote = 1,
    };
    bof_comment_response_t res = { .bbs_header = &updated };

    reply("CREATE_COMMENT", "ERR", "error=bbs_community_locked",
          "message=Test by sysop: restoring");
    EXPECT_INT(bof_create_comment(&alice, &req, &res),
               BOF_ERR_BBS_COMMUNITY_LOCKED);
    EXPECT_INT(bof_last_write_error(), BOF_ERR_BBS_COMMUNITY_LOCKED);
    EXPECT_STR(bof_error_name(BOF_ERR_BBS_COMMUNITY_LOCKED),
               "bbs_community_locked");

    reply("CREATE_COMMENT", "ERR", "error=down");
    EXPECT_INT(bof_create_comment(&alice, &req, &res),
               BOF_ERR_COULDNT_CREATE_COMMENT);
    EXPECT_INT(bof_last_write_error(), BOF_ERR_COULDNT_CREATE_COMMENT);

    reply("CREATE_COMMENT", "OK", "bbs_floor=1", "published_at=1700000000",
          "bbs_merged=0");
    EXPECT_OK(bof_create_comment(&alice, &req, &res));
    EXPECT_INT(bof_last_write_error(), BOF_OK);
}

static void
test_votes(void)
{
    bof_post_t fh = make_post("M.300.A.AAA"), updated, recs[8];
    int n = read_dir(recs, 8);
    bof_create_post_like_t req = {
        .post = {
            .community = BOARD, .bbs_dir = DIRPATH, .bbs_index = n,
            .bbs_header = &fh,
        },
        .score = 1,
    };
    bof_post_like_response_t res = { .bbs_header = &updated };

    forget();
    reply("CREATE_POST_LIKE", "OK", "bbs_upvotes_change=1",
          "bbs_downvotes_change=0");
    EXPECT_OK(bof_create_post_like(&alice, &req, &res));
    EXPECT(received("CREATE_POST_LIKE", POST("M.300.A.AAA"), CREATOR_ALICE,
                    "score=1", "bbs_ip=127.0.0.1"));
    EXPECT_INT(res.bbs_upvote_delta, 1);
    EXPECT_INT(res.bbs_downvote_delta, 0);
    EXPECT_INT(updated.upvotes, 1);
    EXPECT_INT(updated.downvotes, 0);

    // The same vote again changes nothing.
    fh = updated;
    reply("CREATE_POST_LIKE", "OK", "bbs_upvotes_change=0",
          "bbs_downvotes_change=0");
    EXPECT_OK(bof_create_post_like(&alice, &req, &res));
    EXPECT_INT(res.bbs_upvote_delta, 0);
    EXPECT_INT(res.bbs_downvote_delta, 0);
    read_dir(recs, 8);
    EXPECT_INT(bof_post_score(&recs[n - 1]), 1);

    // Changed to a boo: one up less, one down more.
    reply("CREATE_POST_LIKE", "OK", "bbs_upvotes_change=-1",
          "bbs_downvotes_change=1");
    req.score = -1;
    EXPECT_OK(bof_create_post_like(&alice, &req, &res));
    EXPECT_INT(res.bbs_upvote_delta, -1);
    EXPECT_INT(res.bbs_downvote_delta, 1);
    read_dir(recs, 8);
    EXPECT_INT(recs[n - 1].upvotes, 0);
    EXPECT_INT(recs[n - 1].downvotes, 1);
    EXPECT_INT(bof_post_score(&recs[n - 1]), -1);
}

static void
test_list_post_likes(void)
{
    bof_post_t fh = make_post("M.310.A.AAA"), recs[8];
    int n = read_dir(recs, 8);
    bof_post_like_t likes[2];
    bof_list_post_likes_t req = {
        .post = {
            .community = BOARD, .bbs_dir = DIRPATH, .bbs_index = n,
            .bbs_header = &fh,
        },
        .limit = 2,
    };
    bof_list_post_likes_response_t res = { .post_likes = likes };
    bof_person_t user = { .name = "alice" };
    bof_actor_t person = alice;

    forget();
    reply("LIST_POST_LIKES", "OK",
          "person_name=alice", "person_id=42", "score=1",
          "published_at=1700000000", "bbs_ip=10.0.0.1",
          "person_name=spammer", "person_id=" SPAMMER_ID, "score=-1",
          "published_at=1700000001", "bbs_ip=10.0.0.2",
          "person_name=carol", "person_id=44", "published_at=1700000002");
    EXPECT_OK(bof_list_post_likes(&alice, &req, &res));
    EXPECT(received("LIST_POST_LIKES", POST("M.310.A.AAA")));
    EXPECT_INT(res.bbs_total, 3);
    EXPECT_INT(res.count, 2);
    EXPECT_STR(likes[0].creator, "alice");
    // nest.svc gives person IDs; an old form it could not tell is nobody.
    EXPECT_INT(likes[0].bbs_local_user, 0);
    EXPECT_INT(likes[0].score, 1);
    EXPECT_INT(likes[0].published, 1700000000);
    EXPECT_STR(likes[0].bbs_from, "10.0.0.1");
    EXPECT_INT(likes[1].score, -1);
    // Lemmy's creator_id: the person ID of the account, where known.
    EXPECT_INT(likes[0].creator_id, 0);
    EXPECT_INT(likes[1].creator_id, 99);
    EXPECT(bof_bbs_person_id(likes[1].bbs_local_user) == 99);

    // The second page.
    req.page = 2;
    EXPECT_OK(bof_list_post_likes(&alice, &req, &res));
    EXPECT_INT(res.count, 1);
    EXPECT_STR(likes[0].creator, "carol");
    EXPECT_INT(likes[0].score, 0);

    // Where they came from is for admins only.
    person.bbs_person = &user;
    req.page = 1;
    EXPECT_OK(bof_list_post_likes(&person, &req, &res));
    EXPECT_INT(res.count, 2);
    EXPECT_STR(likes[0].creator, "alice");
    EXPECT_STR(likes[0].bbs_from, "");
    user.admin = 1;
    EXPECT_OK(bof_list_post_likes(&person, &req, &res));
    EXPECT_STR(likes[0].bbs_from, "10.0.0.1");

    // Votes kept with comments only: not in the files.
    bof_community_set(&bof_community_files, NULL);
    EXPECT_INT(bof_list_post_likes(&alice, &req, &res),
               BOF_ERR_BBS_STORAGE_NOT_SUPPORTED);
    bof_community_set(&bof_community_nest, NULL);
}

static void
test_list_crossposts(void)
{
    bof_post_t fh = make_post("M.311.A.AAA"), recs[8];
    int n = read_dir(recs, 8);
    bof_crosspost_t cps[2];
    bof_list_crossposts_t req = {
        .post = {
            .community = BOARD, .bbs_dir = DIRPATH, .bbs_index = n,
            .bbs_header = &fh,
        },
        .limit = 2,
    };
    bof_list_crossposts_response_t res = { .crossposts = cps };

    forget();
    reply("BBS_GET_CROSSPOSTS", "OK",
          POST_IN("Other", "M.1.A.AAA"), "creator_name=alice",
          "published_at=1700000000",
          POST_IN("Third", "M.2.A.BBB"), "creator_name=bob",
          "published_at=1700000001",
          POST_IN("Other", "M.3.A.CCC"), "creator_name=carol",
          "published_at=1700000002");
    EXPECT_OK(bof_list_crossposts(&alice, &req, &res));
    EXPECT(received("BBS_GET_CROSSPOSTS", POST("M.311.A.AAA")));
    EXPECT_INT(res.bbs_total, 3);
    EXPECT_INT(res.count, 2);
    EXPECT_STR(cps[0].community, "Other");
    EXPECT_STR(cps[0].bbs_file, "M.1.A.AAA");
    EXPECT_STR(cps[0].creator, "alice");
    EXPECT_INT(cps[0].published, 1700000000);
    EXPECT_STR(cps[1].community, "Third");

    req.page = 2;
    EXPECT_OK(bof_list_crossposts(&alice, &req, &res));
    EXPECT_INT(res.count, 1);
    EXPECT_STR(cps[0].creator, "carol");

    // The files backend notes crossposts in the article.
    bof_community_set(&bof_community_files, NULL);
    EXPECT_INT(bof_list_crossposts(&alice, &req, &res),
               BOF_ERR_BBS_STORAGE_NOT_SUPPORTED);
    bof_community_set(&bof_community_nest, NULL);
}

static void
test_check_crosspost(void)
{
    bof_post_t fh = make_post("M.312.A.AAA"), recs[8];
    int n = read_dir(recs, 8);
    bof_check_crosspost_t req = {
        .post = {
            .community = BOARD, .bbs_dir = DIRPATH, .bbs_index = n,
            .bbs_header = &fh,
        },
        .community = "Other",
    };
    bof_check_crosspost_response_t res;
    static const struct {
        const char *error, *message;
        bof_error_t err;
        int limit;
    } cases[] = {
        { NULL, "", BOF_OK, 0 },
        { "error=bbs_already_crossposted", "message=",
          BOF_ERR_BBS_ALREADY_CROSSPOSTED, 0 },
        { "error=bbs_crosspost_back_to_origin", "message=",
          BOF_ERR_BBS_CROSSPOST_BACK_TO_ORIGIN, 0 },
        { "error=bbs_crosspost_person_limit", "message=5",
          BOF_ERR_BBS_CROSSPOST_PERSON_LIMIT, 5 },
        { "error=bbs_crosspost_post_limit", "message=20",
          BOF_ERR_BBS_CROSSPOST_POST_LIMIT, 20 },
        { "error=couldnt_find_post", "message=", BOF_ERR_COULDNT_FIND_POST,
          0 },
        { "error=down", "message=", BOF_ERR_UNKNOWN, 0 },
    };

    for (size_t i = 0; i < sizeof(cases) / sizeof(cases[0]); i++) {
        forget();
        reply("BBS_CHECK_CROSSPOST", cases[i].error ? "ERR" : "OK",
              cases[i].error, cases[i].message);
        res.bbs_limit = -1;
        EXPECT_INT(bof_check_crosspost(&alice, &req, &res), cases[i].err);
        EXPECT_INT(res.bbs_limit, cases[i].limit);
    }
    EXPECT(received("BBS_CHECK_CROSSPOST", POST("M.312.A.AAA"),
                    "to_community_name=Other", CREATOR_ALICE,
                    "bbs_exempt=0"));
    req.bbs_exempt = 1;
    forget();
    EXPECT_INT(bof_check_crosspost(&alice, &req, NULL), BOF_ERR_UNKNOWN);
    EXPECT(received("BBS_CHECK_CROSSPOST", POST("M.312.A.AAA"),
                    "to_community_name=Other", CREATOR_ALICE,
                    "bbs_exempt=1"));

    req.community = "bad board";
    EXPECT_INT(bof_check_crosspost(&alice, &req, &res),
               BOF_ERR_INVALID_BODY_FIELD);
    req.community = "Other";

    // The files keep no crossposts: mbbsd allows it.
    bof_community_set(&bof_community_files, NULL);
    EXPECT_INT(bof_check_crosspost(&alice, &req, &res),
               BOF_ERR_BBS_STORAGE_NOT_SUPPORTED);
    bof_community_set(&bof_community_nest, NULL);
}

static void
test_crosspost_parent(void)
{
    bof_post_t fh = make_post("M.311.A.AAA"), recs[8];
    int n = read_dir(recs, 8);
    bof_get_crosspost_parent_t req = {
        .post = {
            .community = BOARD, .bbs_dir = DIRPATH, .bbs_index = n,
            .bbs_header = &fh,
        },
    };
    bof_post_key_t key;

    forget();
    reply("BBS_GET_CROSSPOST_PARENT",
          "OK", "post_id=7", POST_IN("Other", "M.1.A.AAA"),
          "creator_name=alice", "name=title", "bbs_crossposted_by=bob",
          "bbs_crossposted_at=1700000000");
    EXPECT_OK(bof_get_crosspost_parent(&alice, &req, &key));
    EXPECT(received("BBS_GET_CROSSPOST_PARENT", POST("M.311.A.AAA")));
    EXPECT_STR(key.community, "Other");
    EXPECT_STR(key.bbs_post_file, "M.1.A.AAA");

    reply("BBS_GET_CROSSPOST_PARENT", "ERR", "error=couldnt_find_post",
          "message=not a crosspost");
    EXPECT_INT(bof_get_crosspost_parent(&alice, &req, &key),
               BOF_ERR_COULDNT_FIND_POST);

    bof_community_set(&bof_community_files, NULL);
    EXPECT_INT(bof_get_crosspost_parent(&alice, &req, &key),
               BOF_ERR_BBS_STORAGE_NOT_SUPPORTED);
    bof_community_set(&bof_community_nest, NULL);
}

static void
test_body_and_refresh(void)
{
    bof_post_t fh = make_post("M.400.A.AAA");
    bof_post_ref_t post = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_header = &fh,
    };
    bof_post_version_t ver = { 0 };

    // The version of the body is its time in nest.svc.
    forget();
    reply("BBS_FETCH_POST", "OK", "updated_at=1700000500");
    EXPECT_OK(bof_bbs_get_post_body(&post, "edit.tmp", &ver));
    EXPECT(received("BBS_FETCH_POST", POST("M.400.A.AAA"), "path=edit.tmp"));
    EXPECT_INT((long long)ver.hash, 1700000500);
    EXPECT_INT(bof_bbs_post_version_matches(&post, &ver), 1);
    reply("BBS_FETCH_POST", "OK", "updated_at=1700000600");
    EXPECT_INT(bof_bbs_post_version_matches(&post, &ver), 0);

    // The file is there (nest.svc writes it): not rendered again.
    forget();
    reply("BBS_RENDER_POST", "OK");
    char path[PATHLEN];
    EXPECT_OK(bof_bbs_get_post_file(&post, path, sizeof(path)));
    EXPECT_STR(path, BDIR "/M.400.A.AAA");
    EXPECT(!received("BBS_RENDER_POST"));
    // Missing: rendered.
    unlink(BDIR "/M.400.A.AAA");
    EXPECT_OK(bof_bbs_get_post_file(&post, path, sizeof(path)));
    EXPECT(received("BBS_RENDER_POST", POST("M.400.A.AAA"),
                    "path=" BDIR "/M.400.A.AAA"));
}

static void
test_comment_lines_and_revisions(void)
{
    bof_post_t fh = make_post("M.600.A.AAA");
    bof_comment_t cs[4];
    bof_comment_revision_t revs[4];
    bof_get_comments_t req = {
        .post = { .community = BOARD, .bbs_dir = DIRPATH, .bbs_header = &fh },
        .limit = 4,
    };
    bof_get_comments_response_t res = { .comments = cs };

    // A comment of several lines keeps them.
    reply("BBS_GET_COMMENT_RECORDS",
          "OK", "total=1", "comment_id=9", "bbs_floor=1",
          "creator_name=bob", "published_at=1700000000", "bbs_type=1",
          "content=line one\nline two");
    EXPECT_OK(bof_get_comments(&req, &res));
    EXPECT_INT(res.count, 1);
    EXPECT_STR(cs[0].content, "line one\nline two");
    EXPECT_STR(cs[0].creator, "bob");
    EXPECT_INT(cs[0].bbs_vote, 1);

    bof_get_comment_revisions_t rreq = {
        .post = req.post, .bbs_floor = 1, .limit = 4,
    };
    bof_get_comment_revisions_response_t rres = { .revisions = revs };
    reply("BBS_GET_COMMENT_REVISIONS",
          "OK", "bbs_revision=1", "edited_at=1700000000", "editor_name=bob",
          "bbs_action=edit", "content=old\nlines",
          "bbs_revision=2", "edited_at=1700000100", "editor_name=boss",
          "bbs_action=remove", "reason=spam", "content=bad",
          "bbs_revision=3", "edited_at=1700000200", "editor_name=boss",
          "bbs_action=restore", "reason=appeal", "content=bad");
    forget();
    EXPECT_OK(bof_get_comment_revisions(&rreq, &rres));
    EXPECT(received("BBS_GET_COMMENT_REVISIONS", POST("M.600.A.AAA"),
                    "bbs_floor=1"));
    EXPECT_INT(rres.count, 3);
    EXPECT_INT(revs[0].number, 1);
    EXPECT_STR(revs[0].content, "old\nlines");
    EXPECT_INT(revs[0].deleted + revs[0].removed, 0);
    EXPECT_STR(revs[1].editor, "boss");
    EXPECT_INT(revs[1].deleted, 0);
    EXPECT_INT(revs[1].removed, 1);
    EXPECT_STR(revs[1].reason, "spam");
    EXPECT_INT(revs[1].edited_at, 1700000100);
    EXPECT_INT(revs[2].deleted + revs[2].removed, 0);
    EXPECT_INT(revs[2].bbs_restored, 1);
    EXPECT_STR(revs[2].reason, "appeal");
    EXPECT_STR(revs[2].content, "bad");
}

static int
select_500(const bof_post_t *fh, int index GCC_UNUSED, void *ctx GCC_UNUSED)
{
    return strncmp(fh->bbs_post_file, "M.500.", 6) == 0;
}

static void
test_purge(void)
{
    bof_post_t recs[16];
    bof_actor_t sys = { .name = "system" };
    int n, count;

    make_post("M.500.A.AAA");
    make_post("M.501.A.AAA");
    n = read_dir(recs, 16);
    bof_purge_posts_t req = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_selected = select_500,
        .reason = "expire",
    };
    // nest.svc keeps it as removed by the system; the cache drops it.
    forget();
    reply("REMOVE_POST", "OK");
    EXPECT_OK(bof_purge_posts(&sys, &req, &count));
    EXPECT_INT(count, 1);
    EXPECT(received("REMOVE_POST", POST("M.500.A.AAA"), "person_name=system",
                    "person_id=0", "reason=expire"));
    EXPECT(!received("REMOVE_POST", POST("M.501.A.AAA")));
    EXPECT_INT(read_dir(recs, 16), n - 1);
    EXPECT(access(BDIR "/M.500.A.AAA", F_OK) != 0);
}

// DeletePost and RemovePost go to nest.svc as such: deleted by the
// creator without a reason, or removed by a moderator with one.
static void
test_delete_and_remove(void)
{
    bof_post_t recs[16];
    bof_actor_t mod = { .name = "boss", .bbs_local_user = 7 };
    bof_post_result_t res;
    int n;

    make_post("M.510.A.AAA");
    make_post("M.511.A.AAA");
    n = read_dir(recs, 16);
    reply("DELETE_POST", "OK");
    reply("REMOVE_POST", "OK");

    forget();
    bof_delete_post_t del = {
        .post = {
            .community = BOARD, .bbs_dir = DIRPATH, .bbs_index = n - 1,
            .bbs_header = &recs[n - 2],
        },
        .deleted = 1,
    };
    EXPECT_OK(bof_delete_post(&alice, &del, &res));
    EXPECT(received("DELETE_POST", POST("M.510.A.AAA"), BY_ALICE));
    EXPECT(!received_key("DELETE_POST", "reason"));
    EXPECT(!received("REMOVE_POST"));

    forget();
    n = read_dir(recs, 16);
    bof_remove_post_t rm = {
        .post = {
            .community = BOARD, .bbs_dir = DIRPATH, .bbs_index = n,
            .bbs_header = &recs[n - 1],
        },
        .removed = 1, .reason = "spam",
    };
    EXPECT_OK(bof_remove_post(&mod, &rm, &res));
    EXPECT(received("REMOVE_POST", POST("M.511.A.AAA"), BY_BOSS,
                    "reason=spam"));
    EXPECT(!received("DELETE_POST"));
}

static void
test_create_named_and_from_body(void)
{
    bof_post_t fh, got;
    bof_post_response_t res = { .bbs_header = &got };
    char path[PATHLEN], buf[1024];
    FILE *fp;
    size_t n;

    // No name yet and only the body (a Lemmy client): named by bof,
    // written as a post of the BBS, sent to nest.svc by that name.
    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.creator_name, "alice", sizeof(fh.creator_name));
    strlcpy(fh.name, "from the web", sizeof(fh.name));
    bof_create_post_t req = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_header = &fh,
        .body = "line one \xf0\x9f\x98\x80",  // not in Big5: kept
    };
    forget();
    reply("CREATE_POST", "OK");
    EXPECT_OK(bof_create_post(&alice, &req, &res));
    EXPECT(strncmp(got.bbs_post_file, "M.", 2) == 0);
    snprintf(buf, sizeof(buf), "bbs_post_file=%s", got.bbs_post_file);
    EXPECT(received("CREATE_POST", "community_name=" BOARD, buf,
                    CREATOR_ALICE));
    EXPECT(received("CREATE_POST", "body=line one \xf0\x9f\x98\x80\n",
                    "bbs_render_headers=1"));
    EXPECT(received_key("CREATE_POST", "bbs_from"));
    snprintf(path, sizeof(path), BDIR "/%s", got.bbs_post_file);
    fp = fopen(path, "r");
    n = fp ? fread(buf, 1, sizeof(buf) - 1, fp) : 0;
    if (fp)
        fclose(fp);
    buf[n] = '\0';
    EXPECT(strstr(buf, "line one ?\n") != NULL);
}

// What nest.svc does on BBS_RENDER_POST: writes the file.
static const char *
render_file(const char *cmd, const svcmsg_t *req)
{
    const char *path = svcmsg_get(req, "path", NULL);
    FILE *fp;

    if (strcmp(cmd, "BBS_RENDER_POST") == 0 && path &&
        (fp = fopen(path, "w"))) {
        fputs("rendered\n", fp);
        fclose(fp);
    }
    return NULL;
}

// A Markdown body goes to nest.svc as it is (in UTF-8), with its format
// and the site signature of the actor; nest.svc writes the file.
static void
test_create_markdown(void)
{
    bof_post_t fh, got;
    bof_post_response_t res = { .bbs_header = &got };
    char path[PATHLEN], buf[256] = "";
    bof_actor_t from = alice;
    FILE *fp;

    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.creator_name, "alice", sizeof(fh.creator_name));
    strlcpy(fh.name, "md", sizeof(fh.name));
    from.from = "10.0.0.9";
    bof_create_post_t req = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_header = &fh,
        .body = "# Hi\n\n**bold**\n", .bbs_nickname = "Al",
        .bbs_body_format = BOF_BODY_FORMAT_MARKDOWN,
    };
    forget();
    reply("CREATE_POST", "OK");
    reply("BBS_RENDER_POST", "OK");
    effect = render_file;
    EXPECT_OK(bof_create_post(&from, &req, &res));
    // The body as it is: no header, no origin in it.
    EXPECT(received("CREATE_POST", "community_name=" BOARD, "name=md",
                    "body=# Hi\n\n**bold**\n", "bbs_body_format=markdown",
                    "bbs_nickname=Al"));
    // The origin of the actor is in the site signature.
    EXPECT(received_key("CREATE_POST", "bbs_from"));
    EXPECT(received("BBS_RENDER_POST", "community_name=" BOARD));
    snprintf(path, sizeof(path), BDIR "/%s", got.bbs_post_file);
    if ((fp = fopen(path, "r"))) {
        if (!fgets(buf, sizeof(buf), fp))
            buf[0] = '\0';
        fclose(fp);
    }
    EXPECT_STR(buf, "rendered\n");
    effect = NULL;

    // Or a file of it (as the editor of the BBS writes it): sent as it
    // is, the copy in the board left to nest.svc.
    FILE *dfp = fopen("draft.tmp", "w");
    fputs("# From a file\n", dfp);
    fclose(dfp);
    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.creator_name, "alice", sizeof(fh.creator_name));
    strlcpy(fh.name, "md2", sizeof(fh.name));
    req.body = NULL;
    req.bbs_content_path = "draft.tmp";
    forget();
    effect = render_file;
    EXPECT_OK(bof_create_post(&from, &req, &res));
    effect = NULL;
    EXPECT(received("CREATE_POST", "community_name=" BOARD, "name=md2",
                    "body=# From a file\n", "bbs_body_format=markdown"));
    snprintf(path, sizeof(path), BDIR "/%s", got.bbs_post_file);
    EXPECT(dashs(path) > 0);
    EXPECT(dashf("draft.tmp"));
    unlink("draft.tmp");

    // Markdown needs one of them, not both.
    req.bbs_content_path = NULL;
    EXPECT_INT(bof_create_post(&alice, &req, NULL), BOF_ERR_INVALID_BODY_FIELD);
    req.body = "x";
    req.bbs_content_path = "draft.tmp";
    EXPECT_INT(bof_create_post(&alice, &req, NULL), BOF_ERR_INVALID_BODY_FIELD);
    req.bbs_content_path = NULL;
    req.body = "x";
    req.bbs_body_format = (bof_body_format_t)7;
    EXPECT_INT(bof_create_post(&alice, &req, NULL), BOF_ERR_INVALID_BODY_FIELD);
}

// The format of a body read, the preview of Markdown, and edits with the
// body in memory.
static void
test_markdown_body_and_preview(void)
{
    bof_post_t fh = make_post("M.430.A.AAA"), recs[64];
    bof_post_ref_t post = {
        .community = BOARD, .bbs_dir = DIRPATH,
        .bbs_index = read_dir(recs, 64), .bbs_header = &fh,
    };
    bof_post_version_t ver = { 0 };
    char *out = NULL;

    reply("BBS_FETCH_POST", "OK", "updated_at=1700000500", "name=md",
          "bbs_body_format=markdown");
    EXPECT_OK(bof_bbs_get_post_body(&post, "edit.tmp", &ver));
    EXPECT_INT(ver.bbs_body_format, BOF_BODY_FORMAT_MARKDOWN);
    reply("BBS_FETCH_POST", "OK", "updated_at=1700000500", "name=md",
          "bbs_body_format=bbs");
    EXPECT_OK(bof_bbs_get_post_body(&post, "edit.tmp", &ver));
    EXPECT_INT(ver.bbs_body_format, BOF_BODY_FORMAT_BBS);
    reply("BBS_FETCH_POST", "OK", "updated_at=1700000500");
    EXPECT_OK(bof_bbs_get_post_body(&post, "edit.tmp", &ver));
    EXPECT_INT(ver.bbs_body_format, BOF_BODY_FORMAT_BBS);

    forget();
    reply("BBS_RENDER_MARKDOWN", "OK", "content=\x1b[1mhi\x1b[m\n");
    EXPECT_OK(bof_bbs_render_markdown("**hi**", &out));
    EXPECT_STR(out ? out : "", "\x1b[1mhi\x1b[m\n");
    free(out);
    EXPECT(received("BBS_RENDER_MARKDOWN", "body=**hi**"));
    reply("BBS_RENDER_MARKDOWN", "ERR", "error=bad");
    EXPECT_INT(bof_bbs_render_markdown("x", &out), BOF_ERR_INVALID_BODY_FIELD);
    bof_nest_set_socket("/nonexistent/nest.sock");
    EXPECT_INT(bof_bbs_render_markdown("x", &out),
               BOF_ERR_BBS_STORAGE_NOT_SUPPORTED);
    bof_nest_set_socket(SOCK);

    // EditPost with the body in memory: sent as it is, without a version
    // (the last writer wins); not with a file too.
    forget();
    reply("EDIT_POST", "OK", "bbs_revision=1", "updated_at=1700000700");
    reply("BBS_RENDER_POST", "OK");
    bof_edit_post_t req = { .post = post, .body = "## new body\n" };
    bof_post_response_t res = { 0 };
    EXPECT_OK(bof_edit_post(&alice, &req, &res));
    EXPECT_INT(res.bbs_body_saved, 1);
    EXPECT(received("EDIT_POST", POST("M.430.A.AAA"), BY_ALICE, "name=hello",
                    "body=## new body\n", "bbs_expected_updated_at=0",
                    "bbs_body_only=0"));
    EXPECT(!received_key("EDIT_POST", "bbs_body_format"));
    EXPECT(!received_key("EDIT_POST", "bbs_edit_mark"));
    req.bbs_body_path = "tmp/x";
    EXPECT_INT(bof_edit_post(&alice, &req, &res), BOF_ERR_INVALID_BODY_FIELD);

    // A new format goes with the body; none without.
    bof_body_format_t md = BOF_BODY_FORMAT_MARKDOWN;
    read_dir(recs, 64);
    fh = recs[post.bbs_index - 1];      // as the edit left it
    req.bbs_body_path = NULL;
    req.bbs_body_format = &md;
    forget();
    EXPECT_OK(bof_edit_post(&alice, &req, &res));
    EXPECT(received("EDIT_POST", POST("M.430.A.AAA"), BY_ALICE,
                    "body=## new body\n", "bbs_body_format=markdown",
                    "bbs_body_only=0"));
    // Without the header lines: told so, with or without a format.
    read_dir(recs, 64);
    fh = recs[post.bbs_index - 1];
    req.bbs_body_only = 1;
    forget();
    EXPECT_OK(bof_edit_post(&alice, &req, &res));
    EXPECT(received("EDIT_POST", POST("M.430.A.AAA"), BY_ALICE,
                    "body=## new body\n", "bbs_body_format=markdown",
                    "bbs_body_only=1"));
    read_dir(recs, 64);
    fh = recs[post.bbs_index - 1];
    req.bbs_body_format = NULL;
    forget();
    EXPECT_OK(bof_edit_post(&alice, &req, &res));
    EXPECT(received("EDIT_POST", POST("M.430.A.AAA"), BY_ALICE,
                    "body=## new body\n", "bbs_body_only=1"));
    EXPECT(!received_key("EDIT_POST", "bbs_body_format"));

    // Edited meanwhile: the edit is not made. The line of an edit goes with
    // it, and the version it is of.
    bof_post_version_t of = { .hash = 1700000500 };
    read_dir(recs, 64);
    fh = recs[post.bbs_index - 1];
    req.bbs_edit_mark = "edited\n";
    req.bbs_body_version = &of;
    reply("EDIT_POST", "ERR", "error=bbs_edit_conflict", "message=1700000900");
    forget();
    EXPECT_INT(bof_edit_post(&alice, &req, &res), BOF_ERR_COULDNT_UPDATE_POST);
    EXPECT_INT(res.bbs_body_saved, 0);
    EXPECT(received("EDIT_POST", "bbs_expected_updated_at=1700000500",
                    "bbs_edit_mark=edited\n"));
    EXPECT(!received("BBS_RENDER_POST"));
    req.bbs_edit_mark = NULL;
    req.bbs_body_version = NULL;

    // The title alone: without a body, which stays.
    bof_edit_post_t title = { .post = post, .name = "new title" };
    reply("EDIT_POST", "OK", "bbs_revision=1");
    forget();
    EXPECT_OK(bof_edit_post(&alice, &title, &res));
    EXPECT(received("EDIT_POST", POST("M.430.A.AAA"), BY_ALICE,
                    "name=new title"));
    EXPECT(!received_key("EDIT_POST", "body"));
    req.body = NULL;
    req.bbs_body_format = &md;
    EXPECT_INT(bof_edit_post(&alice, &req, &res), BOF_ERR_INVALID_BODY_FIELD);
}

static void
test_ids_and_revisions(void)
{
    bof_post_t fh = make_post("M.700.A.AAA");
    bof_post_ref_t post = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_index = 1,
        .bbs_header = &fh,
    };
    bof_post_id_t id = 0;
    bof_post_key_t key;
    bof_community_id_t cid = 0;
    char path[PATHLEN];
    int revs = 0;

    // Post IDs and their keys are nest.svc's.
    reply("BBS_GET_POST_RECORD", "OK", "post_id=42", POST("M.700.A.AAA"),
          CREATOR_ALICE, "published_at=1");
    forget();
    EXPECT_OK(bof_bbs_get_post_id(&post, &id));
    EXPECT_INT(id, 42);
    EXPECT(received("BBS_GET_POST_RECORD", POST("M.700.A.AAA")));
    EXPECT_OK(bof_bbs_get_post_key(42, &key));
    EXPECT(received("BBS_GET_POST_RECORD", "post_id=42"));
    EXPECT_STR(key.community, BOARD);
    EXPECT_STR(key.bbs_post_file, "M.700.A.AAA");
    reply("BBS_GET_POST_RECORD", "ERR", "error=couldnt_find_post");
    EXPECT_INT(bof_bbs_get_post_key(43, &key), BOF_ERR_COULDNT_FIND_POST);
    // So are those of communities.
    reply("GET_COMMUNITY", "OK", "community_id=7",
          "text=Encoding: utf-8\nID: 7\nName: " BOARD);
    EXPECT_OK(bof_bbs_community_id(BOARD, &cid));
    EXPECT_INT(cid, 7);

    // The versions nest.svc keeps, oldest first; one fetched by its rev.
    reply("BBS_GET_POST_REVISIONS",
          "OK", "bbs_revision=3", "edited_at=1700000000", "editor_name=alice",
          "name=old title", "bbs_revision=5", "edited_at=1700000100",
          "editor_name=bob");
    reply("BBS_GET_POST_REVISION", "OK", "bbs_revision=5");
    EXPECT_OK(bof_get_post_revisions(&post, &revs));
    EXPECT_INT(revs, 2);
    forget();
    EXPECT_OK(bof_get_post_revision_file(&post, 2, path, sizeof(path)));
    EXPECT(received("BBS_GET_POST_REVISION", POST("M.700.A.AAA"),
                    "bbs_revision=5"));
    EXPECT(received_key("BBS_GET_POST_REVISION", "path"));
    EXPECT_INT(bof_get_post_revision_file(&post, 3, path, sizeof(path)),
               BOF_ERR_COULDNT_FIND_POST);
    // Who saved them and when.
    bof_bbs_post_revision_t info[4];
    bof_list_post_revisions_t lreq = { .post = post, .limit = 4 };
    bof_list_post_revisions_response_t lres = { .revisions = info };
    EXPECT_OK(bof_list_post_revisions(&lreq, &lres));
    EXPECT_INT(lres.bbs_total, 2);
    EXPECT_INT(lres.count, 2);
    EXPECT_INT(info[1].number, 2);
    EXPECT_INT(info[1].edited_at, 1700000100);
    EXPECT_STR(info[1].editor, "bob");
    EXPECT_STR(info[0].name, "old title");
    lreq.start = 1;
    EXPECT_OK(bof_list_post_revisions(&lreq, &lres));
    EXPECT_INT(lres.count, 1);
    EXPECT_STR(info[0].editor, "bob");
    // None there: the time capsule of the files (none either).
    reply("BBS_GET_POST_REVISIONS", "OK");
    EXPECT_OK(bof_get_post_revisions(&post, &revs));
    EXPECT_INT(revs, 0);
}

// The fixes of what came from pttbbs.cmd: the record of a post made while
// the cache could not be written, comments by page, and addresses only
// where the board shows them.
static void
test_cache_failure_pages_and_addresses(void)
{
    bof_post_t fh, got;
    bof_post_response_t res = { .bbs_header = &got };
    bof_comment_t cs[4];

    // nest.svc has the post, the list of the cache cannot take it: the
    // record is still given, as nest.svc has it.
    mkdir(BDIR "/broken.DIR", 0755);
    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.creator_name, "alice", sizeof(fh.creator_name));
    strlcpy(fh.name, "cached later", sizeof(fh.name));
    bof_create_post_t req = {
        .community = BOARD, .bbs_dir = BDIR "/broken.DIR", .bbs_header = &fh,
        .body = "text", .bbs_from = "127.0.0.1",
    };
    memset(&got, 0, sizeof(got));
    forget();
    reply("CREATE_POST", "OK");
    EXPECT_OK(bof_create_post(&alice, &req, &res));
    // Where from is in the site signature, apart from the body.
    EXPECT(received_key("CREATE_POST", "bbs_from"));
    EXPECT(strncmp(got.bbs_post_file, "M.", 2) == 0);
    EXPECT_STR(got.name, "cached later");
    EXPECT(access(BOF_STORAGE_LOG, F_OK) == 0);    // to bring in step

    // Comments by page: of all, from the floor; of one person, counted.
    bof_post_t p = make_post("M.700.A.AAA");
    bof_get_comments_t get = {
        .post = { .community = BOARD, .bbs_dir = DIRPATH, .bbs_header = &p },
        .page = 3, .limit = 2,
    };
    bof_get_comments_response_t gres = { .comments = cs };
    reply("BBS_GET_COMMENT_RECORDS",
          "OK", "total=6", "comment_id=9", "bbs_floor=5", "creator_name=bob",
          "bbs_ip=1.2.3.4", "published_at=1700000000", "bbs_type=1",
          "content=five", "comment_id=10", "bbs_floor=6", "creator_name=bob",
          "bbs_ip=1.2.3.4", "published_at=1700000000", "bbs_type=1",
          "content=six");
    forget();
    EXPECT_OK(bof_get_comments(&get, &gres));
    EXPECT(received("BBS_GET_COMMENT_RECORDS", POST("M.700.A.AAA"),
                    "bbs_start=5", "limit=2"));
    EXPECT(!received_key("BBS_GET_COMMENT_RECORDS", "creator_name"));
    EXPECT_INT(gres.count, 2);
    EXPECT_INT(cs[0].bbs_floor, 5);
    // The address is private on a board that does not show it.
    EXPECT(strstr(cs[0].bbs_tail, "1.2.3.4") == NULL);
    get.page = 2;
    get.bbs_creator = "bob";
    forget();
    EXPECT_OK(bof_get_comments(&get, &gres));
    EXPECT(received("BBS_GET_COMMENT_RECORDS", POST("M.700.A.AAA"),
                    "bbs_start=1", "limit=4", "creator_name=bob"));
    EXPECT_INT(gres.count, 0);  // the first two of bob are skipped
    // Shown where the board shows it.
    bcache[0].brdattr |= BRD_COMMENT_SHOWIP;
    get.page = 1;
    get.bbs_creator = NULL;
    EXPECT_OK(bof_get_comments(&get, &gres));
    EXPECT(strstr(cs[0].bbs_tail, "1.2.3.4") != NULL);

    bcache[0].brdattr = 0;
}

/* ------------------------------------------------------------------------
 * What nest.svc does to the files of the board
 * ------------------------------------------------------------------------ */

static void
spit(const char *path, const char *text)
{
    FILE *fp = fopen(path, "w");

    if (fp) {
        fputs(text, fp);
        fclose(fp);
    }
}

// The content of path ("" if none), in a static buffer.
static const char *
slurp(const char *path)
{
    static char buf[4096];
    FILE *fp = fopen(path, "r");
    size_t n = fp ? fread(buf, 1, sizeof(buf) - 1, fp) : 0;

    if (fp)
        fclose(fp);
    buf[n] = '\0';
    STORAGE_TO_UTF8(buf, buf, sizeof(buf));
    return buf;
}

// As nest.svc: it writes a note over the article of a post it takes down,
// the article again when it takes one back, and the body into the path of
// BBS_FETCH_POST. recover_fails: BBS_RESTORE_POST fails (recover_fails_next:
// that many times); fail_file: commands on that file fail.
static int recover_fails, recover_fails_next;
static const char *fail_file;

static const char *
like_nest(const char *cmd, const svcmsg_t *req)
{
    const char *board = svcmsg_get(req, "community_name", NULL);
    const char *file = svcmsg_get(req, "bbs_post_file", NULL);
    const char *target = svcmsg_get(req, "path", NULL);
    char path[PATHLEN];

    if (!board || !file)
        return NULL;
    snprintf(path, sizeof(path), "boards/%c/%s/%s", board[0], board, file);
    if (fail_file && strcmp(file, fail_file) == 0)
        return "failed";
    if (!strcmp(cmd, "DELETE_POST") || !strcmp(cmd, "REMOVE_POST")) {
        if (access(path, F_OK) == 0)
            spit(path, "[deleted]\n");
    } else if (!strcmp(cmd, "BBS_RESTORE_POST")) {
        if (recover_fails || (recover_fails_next > 0 && recover_fails_next--))
            return "couldnt_find_post";
        spit(path, "rendered by nest.svc\n");
    } else if (!strcmp(cmd, "BBS_FETCH_POST") && target) {
        spit(target, "body line\nsecret here\n");
    }
    return NULL;
}

static void
test_version_only(void)
{
    bof_post_t fh = make_post("M.410.A.AAA");
    bof_post_ref_t post = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_header = &fh,
    };
    bof_post_version_t ver = { .hash = 1700000500 };

    effect = like_nest;
    forget();
    reply("BBS_FETCH_POST", "OK", "updated_at=1700000500");
    EXPECT_INT(bof_bbs_post_version_matches(&post, &ver), 1);
    EXPECT(received("BBS_FETCH_POST", POST("M.410.A.AAA")));
    EXPECT(!received_key("BBS_FETCH_POST", "path"));
    effect = NULL;
}

static int
find_record(const char *filename, bof_post_t *out)
{
    bof_post_t recs[64];
    int n = read_dir(recs, 64);

    for (int i = 0; i < n; i++)
        if (strcmp(recs[i].bbs_post_file, filename) == 0) {
            if (out)
                *out = recs[i];
            return i + 1;
        }
    return 0;
}

// nest.svc keeps what it takes down (its recycle bin and history), so the
// time capsule gets nothing; the caller still gets the article (not the
// note nest.svc writes over it), e.g. to mail it back. Restoring has
// nest.svc take the post back and puts its record back, with the article
// nest.svc writes.
static void
test_recycle_bin_and_restore(void)
{
    bof_actor_t mod = { .name = "boss", .bbs_local_user = 7 };
    bof_post_t fh, kept, ar;
    bof_post_result_t res;
    int i, archived;

    effect = like_nest;
    reply("DELETE_POST", "OK");
    reply("REMOVE_POST", "OK");
    make_post("M.520.A.AAA");
    i = find_record("M.520.A.AAA", &fh);
    archived = timecapsule_get_max_archive_number(DIRPATH, sizeof(fileheader_t));

    // nest.svc fails: all stays.
    fail_file = "M.520.A.AAA";
    bof_delete_post_t del = {
        .post = {
            .community = BOARD, .bbs_dir = DIRPATH, .bbs_index = i,
            .bbs_header = &fh,
        },
        .deleted = 1,
    };
    EXPECT_INT(bof_delete_post(&alice, &del, &res),
               BOF_ERR_COULDNT_UPDATE_POST);
    EXPECT_STR(slurp(BDIR "/M.520.A.AAA"), "the content of M.520.A.AAA\n");
    EXPECT(find_record("M.520.A.AAA", NULL) > 0);
    EXPECT(res.bbs_archived_path[0] == '\0');
    fail_file = NULL;

    EXPECT_OK(bof_delete_post(&alice, &del, &res));
    EXPECT(find_record("M.520.A.AAA", NULL) == 0);
    EXPECT(access(BDIR "/M.520.A.AAA", F_OK) != 0);
    EXPECT_INT(res.bbs_content_result, DELETE_FILE_CONTENT_SUCCESS);
    EXPECT(res.bbs_archived_path[0] != '\0');
    EXPECT(strstr(slurp(res.bbs_archived_path),
                  "the content of M.520.A.AAA") != NULL);
    EXPECT(strstr(slurp(res.bbs_archived_path), "Deleted by: alice") != NULL);
    EXPECT(strstr(slurp(res.bbs_archived_path), "[deleted]") == NULL);
    EXPECT_INT(timecapsule_get_max_archive_number(DIRPATH, sizeof(fileheader_t)),
               archived);
    EXPECT(timecapsule_get_max_revision_number(BDIR "/M.520.A.AAA") <= 0);

    // Neither nest.svc nor the time capsule has it: the note left by an
    // older version stays.
    ar = fh;
    ar.bbs_modes = FILE_MARKED;
    ar.bbs_money = 30;
    bof_bbs_restore_post_t rs = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_archived = &ar,
    };
    bof_post_response_t pres = { .bbs_header = &kept };
    spit(BDIR "/M.520.A.AAA", "[deleted]\n");
    recover_fails = 1;
    forget();
    EXPECT_INT(bof_bbs_restore_post(&mod, &rs, &pres),
               BOF_ERR_COULDNT_FIND_POST);
    EXPECT(received("BBS_RESTORE_POST", POST("M.520.A.AAA")));
    EXPECT(find_record("M.520.A.AAA", NULL) == 0);
    EXPECT_STR(slurp(BDIR "/M.520.A.AAA"), "[deleted]\n");
    recover_fails = 0;
    reply("BBS_RESTORE_POST", "OK");

    // Taken back: the record as listed (its marks and money), and the
    // article as nest.svc writes it.
    EXPECT_OK(bof_bbs_restore_post(&mod, &rs, &pres));
    EXPECT_STR(kept.bbs_post_file, "M.520.A.AAA");
    EXPECT(find_record("M.520.A.AAA", &kept) > 0);
    EXPECT_INT(kept.bbs_modes, FILE_MARKED);
    EXPECT_INT(kept.bbs_money, 30);
    EXPECT_STR(kept.creator_name, "alice");
    EXPECT_STR(slurp(BDIR "/M.520.A.AAA"), "rendered by nest.svc\n");
    // Restored already.
    EXPECT_INT(bof_bbs_restore_post(&mod, &rs, &pres),
               BOF_ERR_COULDNT_UPDATE_POST);

    // Removed by a moderator: the same, with the reason.
    i = find_record("M.520.A.AAA", &fh);
    bof_remove_post_t rm = {
        .post = {
            .community = BOARD, .bbs_dir = DIRPATH, .bbs_index = i,
            .bbs_header = &fh,
        },
        .removed = 1, .reason = "spam", .bbs_keep_record = 1,
    };
    EXPECT_OK(bof_remove_post(&mod, &rm, &res));
    EXPECT(strstr(slurp(res.bbs_archived_path), "rendered by nest.svc"));
    EXPECT(strstr(slurp(res.bbs_archived_path), "spam"));
    EXPECT_INT(res.bbs_record_kept, 1);
    EXPECT(find_record("M.520.A.AAA", NULL) == 0);
    EXPECT(access(BDIR "/M.520.A.AAA", F_OK) != 0);
    EXPECT_INT(timecapsule_get_max_archive_number(DIRPATH, sizeof(fileheader_t)),
               archived);
    effect = NULL;
}

#define TBOARD "Trash"
#define TDIR "boards/T/" TBOARD
#define TDIRPATH TDIR "/.DIR"

// The recycle bin: what the time capsule archived before nest.svc kept
// them first, then what nest.svc keeps taken down. A post archived before
// is put back from the time capsule, then taken back by nest.svc.
static void
test_list_archived_posts(void)
{
    bof_actor_t mod = { .name = "boss", .bbs_local_user = 7 };
    bof_post_t posts[4], fh, kept;
    bof_bbs_list_archived_posts_t req = {
        .community = TBOARD, .bbs_dir = TDIRPATH, .limit = 2,
    };
    bof_bbs_list_archived_posts_response_t res = { .posts = posts };
    char path[PATHLEN];
    FILE *fp;

    mkdir(TDIR, 0755);
    reply("BBS_GET_DELETED_POSTS",
          "OK", "total=5",
          "post_id=1", POST_IN(TBOARD, "M.600.A.AAA"), "creator_name=bob",
          "published_at=1700000000", "bbs_modes=2", "bbs_money=10",
          "name=one", "removed=1", "deleted_at=1700000500",
          "bbs_deleted_by=boss",
          "post_id=2", POST_IN(TBOARD, "M.601.A.AAA"), "creator_name=alice",
          "published_at=1700000100", "name=two", "deleted=1",
          "deleted_at=1700000600", "bbs_deleted_by=alice");
    forget();
    EXPECT_OK(bof_bbs_list_archived_posts(&req, &res));
    EXPECT(received("BBS_GET_DELETED_POSTS", "community_name=" TBOARD,
                    "offset=0", "limit=2"));
    EXPECT_INT(res.bbs_total, 5);
    EXPECT_INT(res.count, 2);
    EXPECT_STR(posts[0].bbs_post_file, "M.600.A.AAA");
    EXPECT_STR(posts[0].creator_name, "bob");
    EXPECT_STR(posts[0].name, "one");
    EXPECT_INT(posts[0].bbs_modes, 2);
    EXPECT_INT(posts[0].bbs_money, 10);
    EXPECT(posts[0].bbs_date[0] != '\0');
    EXPECT_STR(posts[1].bbs_post_file, "M.601.A.AAA");

    // One archived by the time capsule before.
    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.bbs_post_file, "M.590.A.AAA", sizeof(fh.bbs_post_file));
    strlcpy(fh.creator_name, "carol", sizeof(fh.creator_name));
    strlcpy(fh.name, "legacy", sizeof(fh.name));
    strlcpy(fh.bbs_date, " 1/01", sizeof(fh.bbs_date));
    snprintf(path, sizeof(path), TDIR "/%s", fh.bbs_post_file);
    fp = fopen(path, "w");
    fputs("the legacy post\n", fp);
    fclose(fp);
    fileheader_t stored = stored_record(&fh);
    EXPECT(timecapsule_archive_new_revision(path, &stored, sizeof(stored), NULL,
                                            0));
    unlink(path);

    res.count = 0;
    forget();
    EXPECT_OK(bof_bbs_list_archived_posts(&req, &res));
    EXPECT_INT(res.bbs_total, 6);
    EXPECT_INT(res.count, 2);
    EXPECT_STR(posts[0].bbs_post_file, "M.590.A.AAA");
    EXPECT_STR(posts[1].bbs_post_file, "M.600.A.AAA");
    EXPECT(received("BBS_GET_DELETED_POSTS", "community_name=" TBOARD,
                    "offset=0", "limit=1"));
    req.start = 2;
    res.count = 0;
    forget();
    EXPECT_OK(bof_bbs_list_archived_posts(&req, &res));
    EXPECT(received("BBS_GET_DELETED_POSTS", "community_name=" TBOARD,
                    "offset=1", "limit=2"));
    EXPECT_STR(posts[0].bbs_post_file, "M.600.A.AAA");

    // nest.svc does not answer: the time capsule only.
    reply("BBS_GET_DELETED_POSTS", "ERR", "error=down");
    req.start = 0;
    res.count = 0;
    EXPECT_OK(bof_bbs_list_archived_posts(&req, &res));
    EXPECT_INT(res.bbs_total, 1);
    EXPECT_INT(res.count, 1);

    // Restoring it: nest.svc does not have it until the article is back.
    effect = like_nest;
    reply("BBS_RESTORE_POST", "OK");
    recover_fails_next = 1;
    bof_bbs_restore_post_t rs = {
        .community = TBOARD, .bbs_dir = TDIRPATH, .bbs_archived = &posts[0],
    };
    bof_post_response_t pres = { .bbs_header = &kept };
    EXPECT_OK(bof_bbs_restore_post(&mod, &rs, &pres));
    EXPECT_INT(recover_fails_next, 0);
    EXPECT_STR(kept.bbs_post_file, "M.590.A.AAA");
    EXPECT_STR(kept.creator_name, "carol");
    EXPECT_STR(slurp(path), "rendered by nest.svc\n");
    effect = NULL;
}

static int
select_53x(const bof_post_t *fh, int index GCC_UNUSED, void *ctx)
{
    (*(int *)ctx)++;
    return strncmp(fh->bbs_post_file, "M.53", 4) == 0;
}

static int removed_53x;

static void
count_removed(const bof_post_t *fh GCC_UNUSED, void *ctx)
{
    if (ctx)
        removed_53x++;
}

// Those nest.svc does not take down stay in the cache.
static void
test_remove_posts(void)
{
    int calls = 0, count = 0;

    effect = like_nest;
    reply("REMOVE_POST", "OK");
    make_post("M.530.A.AAA");
    make_post("M.531.A.AAA");
    fail_file = "M.531.A.AAA";
    bof_remove_posts_t req = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_selected = select_53x,
        .bbs_removed = count_removed, .bbs_ctx = &calls, .reason = "x",
    };
    removed_53x = 0;
    EXPECT_OK(bof_remove_posts(&alice, &req, &count));
    EXPECT_INT(count, 1);
    EXPECT_INT(removed_53x, 1);
    EXPECT(calls > 0);
    EXPECT(find_record("M.530.A.AAA", NULL) == 0);
    EXPECT(find_record("M.531.A.AAA", NULL) > 0);
    EXPECT_STR(slurp(BDIR "/M.531.A.AAA"), "the content of M.531.A.AAA\n");
    fail_file = NULL;
    effect = NULL;
}

// Comments: the size of the article for live readers; edits as checked by
// the files backend; removing one without its floor; how they are read.
static void
test_comment_checks(void)
{
    bof_post_t fh = make_post("M.540.A.AAA"), updated;
    int i = find_record("M.540.A.AAA", NULL);
    bof_post_ref_t post = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_index = i,
        .bbs_header = &fh,
    };
    bof_comment_response_t res = { .bbs_header = &updated };
    bof_create_comment_t cr = {
        .post = post, .content = "hi", .bbs_text = "hi", .bbs_vote = 1,
    };

    reply("CREATE_COMMENT", "OK", "bbs_floor=1", "published_at=1700000000",
          "bbs_merged=0");
    EXPECT_OK(bof_create_comment(&alice, &cr, &res));
    EXPECT_INT(res.bbs_file_size, strlen("the content of M.540.A.AAA\n"));
    EXPECT_INT(bof_post_score(&updated), 0);   // votes are apart (rating)

    reply("BBS_GET_COMMENT_RECORDS",
          "OK", "total=1", "comment_id=5", "bbs_floor=1",
          "creator_name=alice", "published_at=1700000000", "bbs_type=1",
          "content=old");
    reply("EDIT_COMMENT", "OK");
    reply("BBS_RENDER_POST", "OK");
    bof_edit_comment_t ed = {
        .post = post, .bbs_floor = 1, .bbs_creator = "alice",
        .bbs_old_content = "old", .content = "new",
    };
    forget();
    EXPECT_OK(bof_edit_comment(&alice, &ed, &res));
    EXPECT(received("EDIT_COMMENT", POST("M.540.A.AAA"), "bbs_floor=1",
                    BY_ALICE, "content=new"));
    // It said something else meanwhile.
    ed.bbs_old_content = "older";
    forget();
    EXPECT_INT(bof_edit_comment(&alice, &ed, &res),
               BOF_ERR_COULDNT_UPDATE_COMMENT);
    EXPECT(!received("EDIT_COMMENT"));
    // Someone else's.
    ed.bbs_old_content = "old";
    ed.bbs_creator = "bob";
    EXPECT_INT(bof_edit_comment(&alice, &ed, &res),
               BOF_ERR_NO_COMMENT_EDIT_ALLOWED);
    bof_actor_t bob = { .name = "bob" };
    EXPECT_INT(bof_edit_comment(&bob, &ed, &res),
               BOF_ERR_COULDNT_UPDATE_COMMENT);
    // Not plain text.
    ed.bbs_creator = "alice";
    ed.content = "a\ttab";
    EXPECT_INT(bof_edit_comment(&alice, &ed, &res),
               BOF_ERR_INVALID_BODY_FIELD);
    // Several lines, as nest.svc keeps them.
    reply("BBS_GET_COMMENT_RECORDS",
          "OK", "total=1", "comment_id=5", "bbs_floor=1",
          "creator_name=alice", "published_at=1700000000", "bbs_type=1",
          "content=old\nlines");
    reply("EDIT_COMMENT", "OK");
    reply("BBS_RENDER_POST", "OK");
    ed.bbs_old_content = "old\nlines";
    ed.content = "two\nlines";
    forget();
    EXPECT_OK(bof_edit_comment(&alice, &ed, &res));
    EXPECT(received("EDIT_COMMENT", POST("M.540.A.AAA"), "bbs_floor=1",
                    BY_ALICE, "content=two\nlines"));

    // Without its floor: a line of a comment merged of several.
    reply("BBS_GET_COMMENT_RECORDS",
          "OK", "total=2", "comment_id=5", "bbs_floor=1",
          "creator_name=alice", "published_at=1700000000", "bbs_type=1",
          "content=first", "comment_id=6", "bbs_floor=2",
          "creator_name=alice", "published_at=1700000000", "bbs_type=1",
          "content=second\nthird");
    reply("REMOVE_COMMENT", "OK");
    bof_actor_t mod = { .name = "boss", .bbs_local_user = 7 };
    bof_remove_comment_t rm = {
        .removed = 1,
        .post = post, .bbs_author = "alice", .bbs_content = "third",
        .reason = "spam",
    };
    forget();
    EXPECT_OK(bof_remove_comment(&mod, &rm, &res));
    EXPECT(received("BBS_GET_COMMENT_RECORDS", POST("M.540.A.AAA"),
                    "bbs_start=1", "limit=256", "creator_name=alice"));
    EXPECT(received("REMOVE_COMMENT", POST("M.540.A.AAA"), "bbs_floor=2",
                    BY_BOSS, "reason=spam"));
    rm.bbs_content = "fourth";
    EXPECT_INT(bof_remove_comment(&mod, &rm, &res),
               BOF_ERR_COULDNT_FIND_COMMENT);

    // Many at once: asked and rendered once, and their reports resolved.
    bof_comment_t many[2] = { { .bbs_floor = 1 }, { .bbs_floor = 3 } };
    bof_bbs_remove_comments_t rms = {
        .post = post, .bbs_comments = many, .bbs_ncomments = 2,
        .reason = "spam",
    };
    int removed = 0;
    reply("BBS_REMOVE_COMMENTS", "OK", "removed=2");
    reply("BBS_RESOLVE_ITEM_REPORTS", "OK", "count=1");
    forget();
    EXPECT_OK(bof_bbs_remove_comments(&mod, &rms, &removed));
    EXPECT_INT(removed, 2);
    EXPECT(received("BBS_REMOVE_COMMENTS", POST("M.540.A.AAA"), "bbs_floor=1",
                    "bbs_floor=3", BY_BOSS, "reason=spam"));
    EXPECT(received("BBS_RESOLVE_ITEM_REPORTS", POST("M.540.A.AAA"),
                    "bbs_floor=1", "bbs_floor=3", "resolved=1",
                    "person_name=boss"));
    reply("BBS_REMOVE_COMMENTS", "OK", "removed=0");
    EXPECT_INT(bof_bbs_remove_comments(&mod, &rms, &removed),
               BOF_ERR_COULDNT_FIND_COMMENT);
    many[1].bbs_floor = 1;
    EXPECT_INT(bof_bbs_remove_comments(&mod, &rms, &removed),
               BOF_ERR_INVALID_BODY_FIELD);

    // Restored by its floor; nest.svc refuses one its creator deleted.
    rm.removed = 0;
    rm.reason = "appeal";
    EXPECT_INT(bof_remove_comment(&mod, &rm, &res),
               BOF_ERR_INVALID_BODY_FIELD);
    rm.bbs_floor = 2;
    reply("BBS_RESTORE_COMMENT", "OK");
    forget();
    EXPECT_OK(bof_remove_comment(&mod, &rm, &res));
    EXPECT(received("BBS_RESTORE_COMMENT", POST("M.540.A.AAA"),
                    "bbs_floor=2", BY_BOSS, "reason=appeal"));
    reply("BBS_RESTORE_COMMENT", "ERR", "error=couldnt_find_comment");
    EXPECT_INT(bof_remove_comment(&mod, &rm, &res),
               BOF_ERR_COULDNT_FIND_COMMENT);

    // Removed or deleted ones say nothing (as in the files); an
    // edited one has the mark; the room is that of the longest line.
    bof_comment_t cs[4];
    bof_get_comments_t get = { .post = post, .limit = 4 };
    bof_get_comments_response_t gres = { .comments = cs };
    reply("BBS_GET_COMMENT_RECORDS",
          "OK", "total=4",
          "comment_id=5", "bbs_floor=1", "creator_name=bob",
          "published_at=1700000000", "bbs_type=1", "removed=1",
          "reason=spam", "content=bad words",
          "comment_id=6", "bbs_floor=2", "creator_name=alice",
          "published_at=1700000000", "updated_at=1700000100", "bbs_type=3",
          "content=ab\na\tcd",
          "comment_id=7", "bbs_floor=3", "creator_name=carol",
          "published_at=1700000000", "bbs_type=1", "deleted=1",
          "content=mine",
          "comment_id=8", "bbs_floor=4", "creator_name=dave",
          "published_at=1700000000", "bbs_type=1", "removed=1", "deleted=1",
          "reason=evading", "content=both");
    EXPECT_OK(bof_get_comments(&get, &gres));
    EXPECT_INT(gres.count, 4);
    EXPECT_INT(cs[3].removed, 1);
    EXPECT_INT(cs[3].deleted, 1);
    EXPECT_INT(cs[0].removed, 1);
    EXPECT_INT(cs[0].deleted, 0);
    EXPECT_INT(cs[2].removed, 0);
    EXPECT_INT(cs[2].deleted, 1);
    EXPECT_STR(cs[2].content, "");
    EXPECT_STR(cs[0].creator, "bob");
    EXPECT_STR(cs[0].content, "");
    EXPECT_STR(cs[1].content, "ab\na cd");
    EXPECT_INT(cs[1].bbs_edited, 1);
    EXPECT(cs[1].bbs_tail[0] == BOF_COMMENT_EDITED_MARK);
    EXPECT_INT(cs[1].bbs_width, 4);
}

// A hidden post (FILE_HIDE) is rendered into its own file: nest.svc
// writes the placeholder there.
static void
test_locked_file(void)
{
    bof_post_t fh;
    bof_post_ref_t post = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_header = &fh,
    };
    char path[PATHLEN];

    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.bbs_post_file, "M.801.A.AAA", sizeof(fh.bbs_post_file));
    fh.bbs_modes = FILE_HIDE;
    reply("BBS_RENDER_POST", "OK");
    forget();
    EXPECT_OK(bof_bbs_get_post_file(&post, path, sizeof(path)));
    EXPECT(received("BBS_RENDER_POST", POST("M.801.A.AAA"),
                    "path=" BDIR "/M.801.A.AAA"));
}

// Modes go to nest.svc first: if it does not take them, the cache stays.
static void
test_modes_first(void)
{
    bof_post_t fh = make_post("M.550.A.AAA"), updated, rec;
    int i = find_record("M.550.A.AAA", NULL);
    bof_post_response_t res = { .bbs_header = &updated };
    bof_actor_t mod = { .name = "boss", .bbs_local_user = 7 };
    bof_feature_post_t req = {
        .post = {
            .community = BOARD, .bbs_dir = DIRPATH, .bbs_index = i,
            .bbs_header = &fh,
        },
        .featured = 1,
    };
    char want[128];

    reply("BBS_SET_POST_META", "ERR", "error=down");
    EXPECT_INT(bof_feature_post(&mod, &req, &res),
               BOF_ERR_COULDNT_UPDATE_POST);
    find_record("M.550.A.AAA", &rec);
    EXPECT_INT(rec.bbs_modes & FILE_BOTTOM, 0);
    reply("BBS_SET_POST_META", "OK");
    forget();
    EXPECT_OK(bof_feature_post(&mod, &req, &res));
    snprintf(want, sizeof(want), "bbs_modes=%d", FILE_BOTTOM | FILE_MARKED);
    EXPECT(received("BBS_SET_POST_META", POST("M.550.A.AAA"), want,
                    "bbs_money=0"));
    find_record("M.550.A.AAA", &rec);
    EXPECT(rec.bbs_modes & FILE_BOTTOM);
    EXPECT(updated.bbs_modes & FILE_BOTTOM);

    // The money of an edit, too.
    int32_t money = 30;
    bof_edit_post_t ed = { .post = req.post, .bbs_money = &money };
    ed.post.bbs_header = &rec;
    reply("BBS_SET_POST_META", "ERR", "error=down");
    EXPECT_INT(bof_edit_post(&mod, &ed, &res), BOF_ERR_COULDNT_UPDATE_POST);
    find_record("M.550.A.AAA", &rec);
    EXPECT_INT(rec.bbs_money, 0);
    reply("BBS_SET_POST_META", "OK");
    EXPECT_OK(bof_edit_post(&mod, &ed, &res));
    EXPECT(received("BBS_SET_POST_META", "bbs_money=30"));
    find_record("M.550.A.AAA", &rec);
    EXPECT_INT(rec.bbs_money, 30);
}

// The archive of a board: a list for each year. A post marked is in the list
// of the board too, and both change; a deleted one leaves a record.
static void
test_archive(void)
{
#define ARCDIR DIRPATH ".a2019"
#define ARC1 "M.1560000001.A.AAA"
#define ARC2 "M.1560000002.A.AAA"
#define ARC3 "M.1560000003.A.AAA"
    static const char *const files[] = { ARC1, ARC2, ARC3 };
    bof_bbs_archive_year_t years[4];
    bof_post_t posts[3], updated, rec;
    bof_post_response_t pres = { .bbs_header = &updated };
    bof_actor_t mod = { .name = "boss", .bbs_local_user = 7 };
    int n = 0;

    memset(posts, 0, sizeof(posts));
    for (int i = 0; i < 3; i++) {
        strlcpy(posts[i].bbs_post_file, files[i], sizeof(posts[i].bbs_post_file));
        strlcpy(posts[i].creator_name, "alice", sizeof(posts[i].creator_name));
        strlcpy(posts[i].name, "old", sizeof(posts[i].name));
    }
    FILE *fp = fopen(ARCDIR, "w");
    write_records(fp, posts, 3);
    fclose(fp);

    EXPECT_OK(bof_bbs_get_archive_years(BOARD, years, 4, &n));
    EXPECT_INT(n, 1);
    EXPECT_INT(years[0].year, 2019);
    EXPECT_INT(years[0].count, 3);

    // Found there, for who only has its name.
    bof_post_key_t key = { .community = BOARD, .bbs_post_file = ARC2 };
    bof_found_post_t found = { .bbs_header = &rec };
    EXPECT_OK(bof_bbs_find_post(&key, &found));
    EXPECT_STR(found.bbs_dir, ARCDIR);
    EXPECT_INT(found.bbs_index, 2);

    bof_post_ref_t post = {
        .community = BOARD, .bbs_dir = ARCDIR, .bbs_index = 1,
        .bbs_header = &posts[0],
    };
    bof_create_comment_t cmt = {
        .post = post, .content = "late", .bbs_text = "late", .bbs_vote = 1,
    };
    forget();
    reply("CREATE_COMMENT", "ERR", "error=locked");
    EXPECT_INT(bof_create_comment(&alice, &cmt, NULL), BOF_ERR_LOCKED);
    EXPECT(!received("CREATE_COMMENT", "bbs_allow_archived=1"));
    cmt.bbs_allow_archived = 1;
    reply("CREATE_COMMENT", "OK", "bbs_floor=8", "published_at=1700000000");
    EXPECT_OK(bof_create_comment(&alice, &cmt, NULL));
    EXPECT(received("CREATE_COMMENT", "bbs_allow_archived=1"));

    bof_bbs_set_post_modes_t mark = { .post = post, .enable = FILE_MARKED };
    reply("BBS_SET_POST_META", "OK");
    EXPECT_OK(bof_bbs_set_post_modes(&mod, &mark, &pres));
    EXPECT(updated.bbs_modes & FILE_MARKED);
    EXPECT(find_record(ARC1, &rec) > 0);
    EXPECT(rec.bbs_modes & FILE_MARKED);
    // A comment from either list.
    int n1 = rec.comments;
    posts[0].bbs_modes |= FILE_MARKED;
    reply("CREATE_COMMENT", "OK", "bbs_floor=9", "published_at=1700000001");
    EXPECT_OK(bof_create_comment(&alice, &cmt, NULL));
    EXPECT_INT(find_record(ARC1, &rec) > 0 ? rec.comments : -1, n1 + 1);
    cmt.post.bbs_dir = DIRPATH;
    cmt.post.bbs_index = find_record(ARC1, NULL);
    EXPECT_OK(bof_create_comment(&alice, &cmt, NULL));
    bof_post_t both[3];
    fp = fopen(ARCDIR, "r");
    EXPECT_INT(read_records(fp, both, 3), 3);
    fclose(fp);
    EXPECT_STR(both[0].bbs_post_file, ARC1);
    EXPECT_INT(both[0].comments, n1 + 2);
    EXPECT(both[0].bbs_modes & FILE_MARKED);

    bof_feature_post_t pin = { .post = post, .featured = 1 };
    pin.post.bbs_index = 2;
    pin.post.bbs_header = &posts[1];
    EXPECT_OK(bof_feature_post(&mod, &pin, &pres));
    EXPECT(find_record(ARC2, &rec) > 0);
    EXPECT(rec.bbs_modes & FILE_BOTTOM);

    bof_delete_post_t del = { .post = post, .deleted = 1 };
    bof_post_result_t dres;
    del.post.bbs_index = 3;
    del.post.bbs_header = &posts[2];
    reply("DELETE_POST", "OK");
    EXPECT_OK(bof_delete_post(&alice, &del, &dres));
    EXPECT_INT(find_record(ARC3, &rec), 0);

    // Deleted, a post leaves both.
    del.post.bbs_dir = DIRPATH;
    del.post.bbs_index = find_record(ARC1, NULL);
    del.post.bbs_header = &posts[0];
    EXPECT_OK(bof_delete_post(&alice, &del, &dres));
    EXPECT_INT(find_record(ARC1, &rec), 0);

    fp = fopen(ARCDIR, "r");
    EXPECT_INT(read_records(fp, posts, 3), 3);
    fclose(fp);
    EXPECT_STR(posts[0].bbs_post_file, ".d1560000001.A.AAA");
    EXPECT_STR(posts[1].bbs_post_file, ARC2);
    EXPECT(posts[1].bbs_modes & FILE_BOTTOM);
    EXPECT_STR(posts[2].bbs_post_file, ".d1560000003.A.AAA");
    EXPECT_STR(posts[2].creator_name, "-");
    unlink(ARCDIR);
}

// The versions from before nest.svc (the time capsule) come first.
static void
test_merged_revisions(void)
{
    bof_post_t fh = make_post("M.560.A.AAA");
    bof_post_ref_t post = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_index = 1,
        .bbs_header = &fh,
    };
    bof_bbs_post_revision_t info[4];
    bof_list_post_revisions_t lreq = { .post = post, .limit = 4 };
    bof_list_post_revisions_response_t lres = { .revisions = info };
    char path[PATHLEN];
    int revs = 0;

    // A version from before nest.svc.
    fileheader_t stored = stored_record(&fh);
    timecapsule_archive_new_revision(BDIR "/M.560.A.AAA", &stored,
                                     sizeof(stored), NULL, 0);
    reply("BBS_GET_POST_REVISIONS",
          "OK", "bbs_revision=3", "edited_at=1700000000", "editor_name=alice",
          "bbs_revision=5", "edited_at=1700000100", "editor_name=bob");
    reply("BBS_GET_POST_REVISION", "OK", "bbs_revision=5");
    EXPECT_OK(bof_get_post_revisions(&post, &revs));
    EXPECT_INT(revs, 3);
    EXPECT_OK(bof_get_post_revision_file(&post, 1, path, sizeof(path)));
    EXPECT(strstr(slurp(path), "the content of M.560.A.AAA") != NULL);
    forget();
    EXPECT_OK(bof_get_post_revision_file(&post, 3, path, sizeof(path)));
    EXPECT(received("BBS_GET_POST_REVISION", POST("M.560.A.AAA"),
                    "bbs_revision=5"));
    EXPECT(received_key("BBS_GET_POST_REVISION", "path"));
    EXPECT_INT(bof_get_post_revision_file(&post, 4, path, sizeof(path)),
               BOF_ERR_COULDNT_FIND_POST);
    EXPECT_OK(bof_list_post_revisions(&lreq, &lres));
    EXPECT_INT(lres.bbs_total, 3);
    EXPECT_INT(lres.count, 3);
    EXPECT_INT(info[0].number, 1);
    EXPECT_INT(info[1].number, 2);
    EXPECT_STR(info[1].editor, "alice");
    EXPECT_INT(info[2].number, 3);
    EXPECT_STR(info[2].editor, "bob");
    lreq.start = 2;
    EXPECT_OK(bof_list_post_revisions(&lreq, &lres));
    EXPECT_INT(lres.count, 1);
    EXPECT_INT(info[0].number, 3);
}

// The note of a reset score and masking go into the body nest.svc keeps;
// masking covers the comments too.
static void
test_reset_and_mask(void)
{
    bof_post_t fh = make_post("M.570.A.AAA"), updated, rec;
    int i = find_record("M.570.A.AAA", NULL);
    bof_post_ref_t post = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_index = i,
        .bbs_header = &fh,
    };
    bof_post_response_t res = { .bbs_header = &updated };
    bof_actor_t mod = { .name = "boss", .bbs_local_user = 7 };

    effect = like_nest;
    reply("BBS_RESET_POST_SCORE", "OK");
    reply("BBS_FETCH_POST", "OK", "updated_at=1700000500");
    reply("EDIT_POST", "OK", "bbs_revision=2", "updated_at=1700000600");
    reply("BBS_RENDER_POST", "OK");
    reply("EDIT_COMMENT", "OK");
    bof_bbs_reset_post_score_t rs = { .post = post };
    forget();
    EXPECT_OK(bof_bbs_reset_post_score(&mod, &rs, &res));
    EXPECT(received("BBS_RESET_POST_SCORE", POST("M.570.A.AAA")));
    EXPECT(received("EDIT_POST", POST("M.570.A.AAA"), BY_BOSS,
                    "bbs_expected_updated_at=1700000500"));
    EXPECT_INT(updated.upvotes, 0);
    EXPECT_INT(updated.downvotes, 0);
    // The cache does not get the note (nest.svc writes the article).
    EXPECT_STR(slurp(BDIR "/M.570.A.AAA"), "the content of M.570.A.AAA\n");

    reply("BBS_GET_COMMENT_RECORDS",
          "OK", "total=2", "comment_id=5", "bbs_floor=1", "creator_name=bob",
          "published_at=1700000000", "bbs_type=1", "content=clean",
          "comment_id=6", "bbs_floor=2", "creator_name=bob",
          "published_at=1700000000", "bbs_type=3", "content=ok\na secret");
    bof_bbs_mask_post_t mk = { .post = post, .pattern = "secret" };
    forget();
    EXPECT_OK(bof_bbs_mask_post(&mod, &mk, &res));
    EXPECT(received("EDIT_POST", POST("M.570.A.AAA"), BY_BOSS,
                    "bbs_expected_updated_at=1700000500"));
    EXPECT(received("EDIT_POST", "bbs_allow_archived=1"));
    EXPECT(received("EDIT_COMMENT", POST("M.570.A.AAA"), "bbs_floor=2",
                    BY_BOSS, "bbs_allow_archived=1"));
    EXPECT(!received("EDIT_COMMENT", "bbs_floor=1"));
    mk.pattern = "nowhere";
    EXPECT_INT(bof_bbs_mask_post(&mod, &mk, &res), BOF_ERR_NOT_FOUND);
    find_record("M.570.A.AAA", &rec);
    effect = NULL;
}

// The modlog goes to nest.svc first, then to both files (the audit record
// is its cache); even if nest.svc does not take it.
static void
test_modlog_in_nest(void)
{
    bof_actor_t mod = { .name = "boss", .from = "1.2.3.4", .bbs_role = "BM",
                        .bbs_local_user = 7 };
    bof_modlog_t m;

    unlink(BDIR "/" FN_MODLOG);
    unlink(BDIR "/" FN_MODLOG_AUDIT);
    modlog_record(&m, "act");
    bof_modlog_add_audit(&m, "secret", "x");
    reply("BBS_CREATE_MODLOG", "OK");
    forget();
    EXPECT_INT(bof_modlog_write(BOARD, &mod, "why", 0, &m), 0);
#define MOD_BOSS "community_name=" BOARD, "mod_person_name=boss",           \
                 "mod_person_id=" BOSS_ID, "bbs_mod_role=BM"
    EXPECT(received("BBS_CREATE_MODLOG", MOD_BOSS, "bbs_undo=0",
                    "bbs_action=act", "reason=why", "bbs_from=1.2.3.4"));
    EXPECT(received_key("BBS_CREATE_MODLOG", "bbs_text"));
    EXPECT(received_key("BBS_CREATE_MODLOG", "bbs_audit_text"));
    EXPECT(strstr(slurp(BDIR "/" FN_MODLOG), "BM act: why\n") != NULL);
    EXPECT(strstr(slurp(BDIR "/" FN_MODLOG), "secret") == NULL);
    EXPECT(strstr(slurp(BDIR "/" FN_MODLOG_AUDIT), "secret: x") != NULL);

    // The reason of an action in the police log is not a column.
    forget();
    EXPECT_INT(bof_modlog_write(BOARD, &mod, "why", 1, &m), 0);
    EXPECT(received("BBS_CREATE_MODLOG", "bbs_action=act"));
    EXPECT(!received_key("BBS_CREATE_MODLOG", "reason"));

    // Nor is who did it, of one hidden in the audit record.
    mod.bbs_hidden_in_audit = 1;
    forget();
    EXPECT_INT(bof_modlog_write(BOARD, &mod, "why", 0, &m), 0);
    EXPECT(received("BBS_CREATE_MODLOG", "bbs_mod_role=BM"));
    EXPECT(!received_key("BBS_CREATE_MODLOG", "mod_person_name"));
    EXPECT(!received_key("BBS_CREATE_MODLOG", "mod_person_id"));
    EXPECT(!received_key("BBS_CREATE_MODLOG", "bbs_from"));
    mod.bbs_hidden_in_audit = 0;

    reply("BBS_CREATE_MODLOG", "ERR", "error=down");
    EXPECT_INT(bof_modlog_write(BOARD, &mod, "later", 0, &m), -1);
    EXPECT(strstr(slurp(BDIR "/" FN_MODLOG), "BM act: later\n") != NULL);

    reply("BBS_CREATE_MODLOG", "OK");
    forget();
    EXPECT_INT(bof_modlog_note_edit(BOARD, &mod), 0);
    EXPECT(received("BBS_CREATE_MODLOG", MOD_BOSS, "kind=bbs_edit_modlog"));
    EXPECT(strstr(slurp(BDIR "/" FN_MODLOG_AUDIT), bof_str_modlog_edited) != NULL);

    // A ban goes to nest.svc (which writes the file in the home) with the
    // account bof found, and its record names who was banned.
    bof_ban_from_community_t ban = {
        .community = BOARD, .person = { .name = "spammer" }, .ban = 1,
        .expires = 2000000000, .reason = "ad", .bbs_modlog = &m,
    };
    reply("BAN_FROM_COMMUNITY", "OK");
    reply("BBS_CREATE_MODLOG", "OK");
    forget();
    EXPECT_INT(bof_ban_from_community(&mod, &ban), BOF_OK);
#define BAN_SPAMMER "community_name=" BOARD, "person_name=spammer",         \
                    "person_id=" SPAMMER_ID, "mod_person_name=boss"
    EXPECT(received("BAN_FROM_COMMUNITY", BAN_SPAMMER, "ban=1",
                    "expires_at=2000000000", "reason=ad"));
    EXPECT(received("BBS_CREATE_MODLOG", MOD_BOSS,
                    "kind=mod_ban_from_community", "bbs_undo=0",
                    "other_person_name=spammer", "bbs_action=act",
                    "reason=ad"));
    ban.ban = 0;
    forget();
    EXPECT_INT(bof_ban_from_community(&mod, &ban), BOF_OK);
    EXPECT(received("BAN_FROM_COMMUNITY", BAN_SPAMMER, "ban=0",
                    "expires_at=0"));
    EXPECT(received("BBS_CREATE_MODLOG", MOD_BOSS,
                    "kind=mod_ban_from_community", "bbs_undo=1"));
    reply("BAN_FROM_COMMUNITY", "ERR", "error=down");
    EXPECT_INT(bof_ban_from_community(&mod, &ban),
               BOF_ERR_COULDNT_UPDATE_COMMUNITY);

    // Without a BBS that keeps it at hand, nest.svc is asked for it.
    static const bof_site_ops_t none;
    bof_site_set(&none);
    reply("BBS_LIST_COMMUNITY_BANS", "OK");
    EXPECT_INT(bof_site_ban_expires("spammer", BOARD), 0);
    EXPECT(received("BBS_LIST_COMMUNITY_BANS", "community_name=" BOARD,
                    "person_name=spammer"));
    reply("BBS_LIST_COMMUNITY_BANS", "OK", "community_name=" BOARD,
          "person_name=spammer", "person_id=" SPAMMER_ID,
          "published_at=1700000000", "expires_at=4000000000",
          "mod_person_name=boss", "reason=ad");
    EXPECT(bof_site_ban_expires("spammer", BOARD) == 4000000000LL);
    reply("BBS_LIST_COMMUNITY_BANS", "ERR", "error=down");
    EXPECT_INT(bof_site_ban_expires("spammer", BOARD), -1);
    bof_site_set(NULL);

    // bof tells the kind and the post of an action on a post.
    bof_post_t fh = make_post("M.580.A.AAA"), updated;
    bof_post_ref_t post = {
        .community = BOARD, .bbs_dir = DIRPATH,
        .bbs_index = find_record("M.580.A.AAA", NULL), .bbs_header = &fh,
    };
    bof_post_response_t res = { .bbs_header = &updated };
    effect = like_nest;
    reply("BBS_RESET_POST_SCORE", "OK");
    reply("BBS_FETCH_POST", "OK", "updated_at=1700000500");
    reply("EDIT_POST", "OK", "bbs_revision=2", "updated_at=1700000600");
    reply("BBS_RENDER_POST", "OK");
    bof_bbs_reset_post_score_t rs = { .post = post, .bbs_modlog = &m };
    forget();
    EXPECT_OK(bof_bbs_reset_post_score(&mod, &rs, &res));
    effect = NULL;
    EXPECT(received("BBS_CREATE_MODLOG", MOD_BOSS,
                    "bbs_post_file=M.580.A.AAA", "kind=bbs_reset_post_score",
                    "bbs_floor=0", "bbs_undo=0"));
}

// GetModlog reads nest.svc's modlog (GET_MODLOG).
static void
test_get_modlog_in_nest(void)
{
    bof_actor_t sys = { .name = "boss" };
    static bof_modlog_entry_t list[3];
    bof_get_modlog_t req = {
        .community = BOARD, .type_ = "mod_ban_from_community",
        .bbs_other_person = "spammer", .bbs_before_id = 9, .limit = 3,
        .bbs_audit = 1,
    };
    bof_get_modlog_response_t res = { .entries = list };

    reply("GET_MODLOG",
          "OK", "id=8", "kind=mod_ban_from_community",
          "published_at=1700000100", "community_name=" BOARD, "bbs_undo=1",
          "mod_person_id=" BOSS_ID, "mod_person_name=boss",
          "bbs_mod_role=BM", "other_person_name=spammer",
          "bbs_action=unmute", "reason=ok\tnow", "bbs_text=pub\n",
          "bbs_audit_text=aud\n  by: boss (1.2.3.4)\n", "bbs_from=1.2.3.4",
          "expires_at=2000000000",
          "id=5", "kind=mod_remove_comment", "published_at=1700000000",
          "community_name=" BOARD, "bbs_mod_role=BM", "post_id=12",
          "comment_id=786435", "bbs_action=remove");
    forget();
    EXPECT_OK(bof_get_modlog(&sys, &req, &res));
    EXPECT(received("GET_MODLOG", "community_name=" BOARD,
                    "kind=mod_ban_from_community", "mod_person_id=0",
                    "other_person_name=spammer", "post_id=0", "comment_id=0",
                    "before_id=9", "limit=3", "audit=1"));
    EXPECT_INT(res.count, 2);
    EXPECT_INT((int)list[0].id, 8);
    EXPECT_INT(list[0].bbs_undo, 1);
    EXPECT(list[0].mod_person_id == 9223372036854775815ULL);
    EXPECT_STR(list[0].mod_person_name, "boss");
    EXPECT_STR(list[0].other_person_name, "spammer");
    EXPECT_STR(list[0].reason, "ok\tnow");
    EXPECT_STR(list[0].bbs_text, "pub\n");
    EXPECT_STR(list[0].bbs_audit_text, "aud\n  by: boss (1.2.3.4)\n");
    EXPECT_STR(list[0].bbs_from, "1.2.3.4");
    EXPECT(list[0].expires == 2000000000);
    EXPECT(list[1].expires == 0);
    EXPECT_INT(list[1].post_id, 12);
    EXPECT_INT((int)list[1].comment_id, (int)bof_comment_id(12, 3));
    EXPECT_STR(list[1].mod_person_name, "");

    // Not a name.
    req.bbs_other_person = "a b";
    EXPECT_INT(bof_get_modlog(&sys, &req, &res), BOF_ERR_INVALID_BODY_FIELD);
    req.bbs_other_person = NULL;
    reply("GET_MODLOG", "ERR", "error=couldnt_find_community",
          "message=nowhere");
    EXPECT_INT(bof_get_modlog(&sys, &req, &res),
               BOF_ERR_COULDNT_FIND_COMMUNITY);
    req.limit = 0;
    EXPECT_INT(bof_get_modlog(&sys, &req, &res), BOF_ERR_INVALID_BODY_FIELD);
}

// Reports are nest.svc's (CREATE_*_REPORT, BBS_LIST_REPORTS, RESOLVE_*).
static void
test_reports_in_nest(void)
{
    bof_post_t fh = make_post("M.590.A.AAA");
    bof_post_ref_t post = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_header = &fh,
    };
    bof_report_t r, list[4];

    reply("CREATE_POST_REPORT",
          "OK", "bbs_report_type=1", "report_id=9",
          "published_at=1700000000", "violates_instance_rules=1",
          "bbs_size=20", "bbs_hash=30", "creator_name=alice",
          POST("M.590.A.AAA"), "original_post_name=hello", "reason=spam");
    bof_create_report_t req = {
        .post = post, .reason = "spam", .violates_instance_rules = 1,
    };
    reply("BBS_FETCH_POST", "OK", "updated_at=1700000500");
    forget();
    EXPECT_OK(bof_create_report(&alice, &req, &r));
    // The version is nest.svc's (the time the content changed).
    EXPECT(received("CREATE_POST_REPORT", POST("M.590.A.AAA"), CREATOR_ALICE,
                    "violates_instance_rules=1", "bbs_hash=1700000500",
                    "original_post_name=hello", "reason=spam"));
    EXPECT_INT(r.id, 9);
    EXPECT_INT(r.type, BOF_REPORT_POST);
    EXPECT_INT(r.violates_instance_rules, 1);
    EXPECT_INT((int)r.bbs_size, 20);
    EXPECT_STR(r.bbs_post_file, "M.590.A.AAA");
    EXPECT_STR(r.reason, "spam");

    // The lines marked go with it.
    EXPECT(!received_key("CREATE_POST_REPORT", "bbs_line_from"));
    req.bbs_line_from = 2;
    req.bbs_line_to = 3;
    req.bbs_lines = "l2\nl3";
    forget();
    EXPECT_OK(bof_create_report(&alice, &req, &r));
    EXPECT(received("CREATE_POST_REPORT", "bbs_line_from=2", "bbs_line_to=3",
                    "original_post_body=l2\nl3"));

    req.bbs_floor = 3;
    req.bbs_comment_text = "rude";
    reply("CREATE_COMMENT_REPORT", "ERR", "error=bbs_already_reported");
    forget();
    EXPECT_INT(bof_create_report(&alice, &req, NULL),
               BOF_ERR_BBS_ALREADY_REPORTED);
    EXPECT(received("CREATE_COMMENT_REPORT", POST("M.590.A.AAA"),
                    "bbs_floor=3", CREATOR_ALICE,
                    "original_comment_text=rude"));
    reply("CREATE_COMMENT_REPORT", "ERR", "error=rate_limit_error");
    EXPECT_INT(bof_create_report(&alice, &req, NULL), BOF_ERR_RATE_LIMITED);

    reply("BBS_LIST_REPORTS",
          "OK", "unresolved=1",
          "bbs_report_type=2", "report_id=4", "published_at=1700000100",
          "bbs_floor=3", "bbs_size=20", "bbs_hash=30", "creator_name=alice",
          POST("M.590.A.AAA"), "original_post_name=hello",
          "original_comment_text=rude\nwords", "reason=bad",
          "bbs_report_type=1", "report_id=9", "published_at=1700000000",
          "updated_at=1", "resolved=1", "violates_instance_rules=1",
          "bbs_size=20", "bbs_hash=30", "creator_name=alice",
          "resolver_name=boss", POST("M.590.A.AAA"),
          "original_post_name=hello", "reason=spam", "bbs_line_from=2",
          "bbs_line_to=3", "original_post_body=l2\nl\\3");
    bof_list_reports_t lr = { .community = BOARD, .limit = 4 };
    bof_list_reports_response_t lres = { .reports = list };
    forget();
    EXPECT_OK(bof_list_reports(&alice, &lr, &lres));
    EXPECT(received("BBS_LIST_REPORTS", "community_name=" BOARD,
                    "unresolved_only=0", "limit=4"));
    EXPECT_INT(lres.count, 2);
    EXPECT_INT(lres.bbs_unresolved, 1);
    EXPECT_INT(list[0].type, BOF_REPORT_COMMENT);
    EXPECT_INT(list[0].bbs_floor, 3);
    EXPECT_STR(list[0].original_comment_text, "rude words");
    EXPECT_STR(list[1].resolver, "boss");
    // The lines marked.
    EXPECT_INT(list[1].bbs_line_from, 2);
    EXPECT_INT(list[1].bbs_line_to, 3);
    EXPECT_STR(list[1].original_post_body, "l2\nl\\3");
    lr.community = NULL;
    lr.limit = 1;
    forget();
    EXPECT_OK(bof_list_reports(&alice, &lr, &lres));
    EXPECT(received("BBS_LIST_REPORTS", "limit=1"));
    EXPECT(!received_key("BBS_LIST_REPORTS", "community_name"));
    EXPECT_INT(lres.count, 1);

    reply("RESOLVE_COMMENT_REPORT",
          "OK", "bbs_report_type=2", "report_id=4",
          "published_at=1700000100", "updated_at=1700000200", "resolved=1",
          "bbs_floor=3", "creator_name=alice", "resolver_name=boss",
          POST("M.590.A.AAA"), "reason=bad");
    bof_actor_t mod = { .name = "boss" };
    bof_resolve_report_t rr = {
        .community = BOARD, .type = BOF_REPORT_COMMENT, .report_id = 4,
        .resolved = 1,
    };
    forget();
    EXPECT_OK(bof_resolve_report(&mod, &rr, &r));
    EXPECT(received("RESOLVE_COMMENT_REPORT", "community_name=" BOARD,
                    "report_id=4", "resolved=1", "person_name=boss"));
    EXPECT_INT(r.resolved, 1);
    reply("RESOLVE_COMMENT_REPORT", "ERR", "error=couldnt_resolve_report");
    EXPECT_INT(bof_resolve_report(&mod, &rr, NULL),
               BOF_ERR_COULDNT_RESOLVE_REPORT);
    rr.type = 0;
    EXPECT_INT(bof_resolve_report(&mod, &rr, NULL),
               BOF_ERR_INVALID_BODY_FIELD);

    reply("BBS_RESOLVE_ITEM_REPORTS", "OK", "count=3");
    bof_bbs_resolve_item_reports_t ir = {
        .community = BOARD, .bbs_post_file = "M.590.A.AAA", .resolved = 1,
    };
    int n = 0;
    forget();
    EXPECT_OK(bof_bbs_resolve_item_reports(&mod, &ir, &n));
    EXPECT(received("BBS_RESOLVE_ITEM_REPORTS", POST("M.590.A.AAA"),
                    "bbs_floor=0", "resolved=1", "person_name=boss"));
    EXPECT_INT(n, 3);

    // Hiding the post resolves its reports.
    bof_post_t updated;
    bof_post_response_t res = { .bbs_header = &updated };
    reply("BBS_HIDE_POST", "OK");
    reply("BBS_RENDER_POST", "OK");
    bof_bbs_hide_post_t hide = {
        .post = { .community = BOARD, .bbs_dir = DIRPATH,
                  .bbs_index = find_record("M.590.A.AAA", NULL),
                  .bbs_header = &fh },
        .hidden = 1,
    };
    forget();
    EXPECT_OK(bof_bbs_hide_post(&mod, &hide, &res));
    // The moderator is the editor of the revision nest.svc keeps.
    EXPECT(received("BBS_HIDE_POST", POST("M.590.A.AAA"), "hidden=1",
                    "person_name=boss"));
    EXPECT(updated.bbs_modes & FILE_HIDE);
    EXPECT(received("BBS_RESOLVE_ITEM_REPORTS", POST("M.590.A.AAA"),
                    "bbs_floor=0", "resolved=1", "person_name=boss"));
}

static int
dir_exists(const char *path)
{
    struct stat st;
    return stat(path, &st) == 0 && S_ISDIR(st.st_mode);
}

static void
test_communities(void)
{
    bof_bbs_rename_community_t rn = { .community = "Old", .new_name = "New" };
    bof_remove_community_t rm = { .community = "Gone", .removed = 1 };
    bof_remove_community_response_t rmres;
    bof_bbs_merge_communities_t mg = { .from = "Old", .to = BOARD };
    bof_bbs_merge_communities_response_t mgres;
    bof_bbs_rebuild_community_t rb = { .community = BOARD };
    bof_bbs_rebuild_community_response_t rbres;

    // A board header goes into .BRD, then nest.svc is told of the slot; if
    // nest.svc does not take it, .BRD has it all the same.
    boardheader_t bh = { 0 };
    int made = 0;
    strlcpy(bh.brdname, BOARD, sizeof(bh.brdname));
    // Into an empty board cache.
    SHM_t *shm = SHM;
    SHM = calloc(1, sizeof(SHM_t));
    bcache = SHM->bcache;
    forget();
    reply("BBS_SYNC_BOARD", "OK");
    EXPECT_OK(bof_create_board_header(&alice, 0, &bh, &made));
    EXPECT_INT(made, 1);
    EXPECT(received("BBS_SYNC_BOARD", "bbs_board_id=1"));
    forget();
    reply("BBS_SYNC_BOARD", "ERR", "error=down");
    strlcpy(bh.desc, "edited", sizeof(bh.desc));
    EXPECT_OK(bof_edit_board_header(&alice, 1, &bh));
    EXPECT(received("BBS_SYNC_BOARD", "bbs_board_id=1"));
    EXPECT_STR(getbcache(1)->desc, "edited");
    free(SHM);
    SHM = shm;
    bcache = SHM->bcache;

    mkdir("boards/O", 0755);
    mkdir("boards/O/Old", 0755);
    mkdir("boards/N", 0755);
    mkdir("boards/G", 0755);
    mkdir("boards/G/Gone", 0755);
    mkdir("tmp", 0755);

    // nest.svc first: if it cannot, nothing is renamed.
    forget();
    reply("BBS_RENAME_COMMUNITY", "ERR", "error=unknown",
          "message=community name already in use");
    EXPECT_INT(bof_bbs_rename_community(&alice, &rn),
               BOF_ERR_COULDNT_UPDATE_COMMUNITY);
    EXPECT(dir_exists("boards/O/Old"));
    // Logged for the operators.
    EXPECT(strstr(slurp(BOF_STORAGE_LOG), " nest BBS_RENAME_COMMUNITY Old New: "
                  "unknown community name already in use\n") != NULL);
    reply("BBS_RENAME_COMMUNITY", "OK", "community_id=7");
    EXPECT_OK(bof_bbs_rename_community(&alice, &rn));
    EXPECT(received("BBS_RENAME_COMMUNITY", "community_name=Old",
                    "new_community_name=New"));
    EXPECT(dir_exists("boards/N/New") && !dir_exists("boards/O/Old"));
    // The directories cannot be renamed: the community is put back.
    forget();
    mkdir("boards/O/Old", 0755);
    EXPECT_INT(bof_bbs_rename_community(&alice, &rn),
               BOF_ERR_COULDNT_UPDATE_COMMUNITY);
    EXPECT(received("BBS_RENAME_COMMUNITY", "community_name=New",
                    "new_community_name=Old"));

    // Removed by the site: nest.svc keeps the posts, the files go.
    forget();
    reply("REMOVE_COMMUNITY", "ERR", "error=down");
    EXPECT_INT(bof_remove_community(&alice, &rm, &rmres),
               BOF_ERR_COULDNT_UPDATE_COMMUNITY);
    EXPECT(dir_exists("boards/G/Gone"));
    reply("REMOVE_COMMUNITY", "OK", "community_id=9");
    rm.reason = "closed";
    EXPECT_OK(bof_remove_community(&alice, &rm, &rmres));
    EXPECT(received("REMOVE_COMMUNITY", "community_name=Gone",
                    "person_id=" ALICE_ID, "reason=closed"));
    EXPECT_INT(rmres.bbs_posts_kept, 1);
    EXPECT(!dir_exists("boards/G/Gone"));

    // Merged in nest.svc, then both boards made again from it.
    forget();
    reply("BBS_MERGE_COMMUNITY", "OK", "moved=3", "collisions=1");
    reply("BBS_SYNC_DIR", "OK", "records=0");
    EXPECT_OK(bof_bbs_merge_communities(&alice, &mg, &mgres));
    EXPECT_INT(mgres.moved, 3);
    EXPECT_INT(mgres.collisions, 1);
    EXPECT(received("BBS_SYNC_DIR", "community_name=" BOARD, "rebuild=1"));
    EXPECT(received("BBS_SYNC_DIR", "community_name=Old", "rebuild=1"));

    forget();
    EXPECT_OK(bof_bbs_rebuild_community(&alice, &rb, &rbres));
    EXPECT_INT(rbres.in_background, 0);
    reply("BBS_SYNC_DIR", "ERR", "error=couldnt_find_community",
          "message=Test");
    EXPECT_INT(bof_bbs_rebuild_community(&alice, &rb, &rbres),
               BOF_ERR_COULDNT_FIND_COMMUNITY);
    reply("BBS_SYNC_DIR", "ERR", "error=unknown", "message=disk full");
    EXPECT_INT(bof_bbs_rebuild_community(&alice, &rb, &rbres),
               BOF_ERR_COULDNT_UPDATE_COMMUNITY);
}

int
main(void)
{
    char dir[] = "/tmp/bof_test_XXXXXX", cmd[PATHLEN];

    if (!mkdtemp(dir) || chdir(dir) != 0) {
        perror("setup");
        return 1;
    }
    mkdir("boards", 0755);
    mkdir("boards/T", 0755);
    mkdir(BDIR, 0755);
    mkdir("log", 0755);
    add_test_account(2, "spammer", 1600000000, 99);
    // The board cache, as the BBS keeps it in shared memory.
    SHM = calloc(1, sizeof(SHM_t));
    bcache = SHM->bcache;
    strlcpy(bcache[0].brdname, BOARD, sizeof(bcache[0].brdname));
    SHM->Bnumber = 1;
    fake_svc_start(SOCK, answer);
    bof_nest_set_socket(SOCK);
    bof_community_reset();
    bof_community_set(&bof_community_nest, NULL);

    RUN(test_create_post);
    RUN(test_create_post_dual_color);
    RUN(test_comments);
    RUN(test_community_locked);
    RUN(test_votes);
    RUN(test_list_post_likes);
    RUN(test_list_crossposts);
    RUN(test_crosspost_parent);
    RUN(test_check_crosspost);
    RUN(test_body_and_refresh);
    RUN(test_purge);
    RUN(test_delete_and_remove);
    RUN(test_comment_lines_and_revisions);
    RUN(test_modlog_in_nest);
    RUN(test_get_modlog_in_nest);
    RUN(test_reports_in_nest);
    RUN(test_create_named_and_from_body);
    RUN(test_create_markdown);
    RUN(test_markdown_body_and_preview);
    RUN(test_ids_and_revisions);
    RUN(test_cache_failure_pages_and_addresses);
    RUN(test_communities);
    RUN(test_version_only);
    RUN(test_recycle_bin_and_restore);
    RUN(test_list_archived_posts);
    RUN(test_remove_posts);
    RUN(test_comment_checks);
    RUN(test_locked_file);
    RUN(test_modes_first);
    RUN(test_archive);
    RUN(test_merged_revisions);
    RUN(test_reset_and_mask);
    RUN(test_system_owner_names);

    bof_community_reset();
    free(SHM);
    snprintf(cmd, sizeof(cmd), "rm -rf '%s'", dir);
    if (system(cmd) != 0)
        fprintf(stderr, "could not remove %s\n", dir);
    return bof_test_report();
}
