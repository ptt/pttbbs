/*
 * Tests of the nest.svc backend of bof, against a fake nest.svc that
 * answers each command with a canned response and records what it got.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "bbs.h"
#include "bof_test.h"
#include "bof_files.h"
#include "bof_storage.h"

// Accounts for bof (bof_accounts_set()), instead of the person SHM: at
// slots 1 to 8.
static userec_t test_accounts[8];

static int
test_account_search(const char *userid)
{
    for (int i = 0; i < 8; i++)
        if (test_accounts[i].userid[0] && !strcasecmp(test_accounts[i].userid, userid))
            return (int)test_accounts[i].person_id;
    return 0;
}

static int
test_account_query(int id, userec_t *out)
{
    for (int i = 0; i < 8; i++)
        if (test_accounts[i].userid[0] && (int)test_accounts[i].person_id == id) {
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
    userec_t *u = &test_accounts[unum - 1];
    memset(u, 0, sizeof(*u));
    strlcpy(u->userid, userid, sizeof(u->userid));
    u->firstlogin = (time4_t)firstlogin;
    u->person_id = person_id;
    u->userlevel = PERM_BASIC;
    bof_accounts_set(&test_accounts_ops);
    // No person.svc in tests.
    person_svc_set_socket("/nonexistent/person.svc.sock");
}
#include <poll.h>
#include <pthread.h>
#include <sys/socket.h>
#include <sys/un.h>

int bof_test_failures;

#define BOARD "Test"
#define BDIR "boards/T/" BOARD
#define DIRPATH BDIR "/.DIR"
#define SOCK "nest.svc.sock"   /* bof_nest_set_socket() */

/* ------------------------------------------------------------------------
 * The fake nest.svc
 * ------------------------------------------------------------------------ */

static pthread_mutex_t lock = PTHREAD_MUTEX_INITIALIZER;
static char got[64][256];       // the first line of each request
static int ngot;
static char replies[64][2][256];    // command -> response
static int nreplies;
static int listen_fd = -1;
// What nest.svc does besides answering (e.g. writing files), if set; it
// may change the response.
static void (*effect)(const char *req, char *resp, size_t sz);

static void
reply(const char *cmd, const char *resp)
{
    pthread_mutex_lock(&lock);
    for (int i = 0; i < nreplies; i++)
        if (strcmp(replies[i][0], cmd) == 0) {
            strlcpy(replies[i][1], resp, sizeof(replies[i][1]));
            pthread_mutex_unlock(&lock);
            return;
        }
    if (nreplies >= (int)(sizeof(replies) / sizeof(replies[0]))) {
        fprintf(stderr, "too many replies\n");
        abort();
    }
    strlcpy(replies[nreplies][0], cmd, sizeof(replies[0][0]));
    strlcpy(replies[nreplies][1], resp, sizeof(replies[0][1]));
    nreplies++;
    pthread_mutex_unlock(&lock);
}

static void
forget(void)
{
    pthread_mutex_lock(&lock);
    ngot = 0;
    pthread_mutex_unlock(&lock);
}

// Whether a request starting with prefix was received.
static int
received(const char *prefix)
{
    int found = 0;

    pthread_mutex_lock(&lock);
    for (int i = 0; i < ngot && !found; i++)
        found = strncmp(got[i], prefix, strlen(prefix)) == 0;
    pthread_mutex_unlock(&lock);
    return found;
}

// Whether a request starting with prefix and ending with suffix came.
static int
received_ending(const char *prefix, const char *suffix)
{
    int found = 0;

    pthread_mutex_lock(&lock);
    for (int i = 0; i < ngot && !found; i++) {
        size_t n = strlen(got[i]), m = strlen(suffix);
        found = strncmp(got[i], prefix, strlen(prefix)) == 0 && n >= m &&
            strcmp(got[i] + n - m, suffix) == 0;
    }
    pthread_mutex_unlock(&lock);
    return found;
}

static void *
serve(void *arg GCC_UNUSED)
{
    int fd;

    while ((fd = accept(listen_fd, NULL, NULL)) >= 0) {
        char buf[8192], cmd[64] = "", resp[300] = "ERR unknown\n";
        size_t len = 0;
        struct pollfd p = { .fd = fd, .events = POLLIN };
        ssize_t n;

        // The request, with its payloads: until the client goes quiet.
        while (len < sizeof(buf) - 1 && poll(&p, 1, 100) > 0 &&
               (n = read(fd, buf + len, sizeof(buf) - 1 - len)) > 0)
            len += n;
        buf[len] = '\0';
        sscanf(buf, "%63s", cmd);
        pthread_mutex_lock(&lock);
        if (ngot < 64) {
            char *nl = strchr(buf, '\n');
            strlcpy(got[ngot], buf, sizeof(got[0]));
            if (nl && nl - buf < (int)sizeof(got[0]))
                got[ngot][nl - buf] = '\0';
            ngot++;
        }
        for (int i = 0; i < nreplies; i++)
            if (strcmp(replies[i][0], cmd) == 0)
                snprintf(resp, sizeof(resp), "%s\n", replies[i][1]);
        if (effect)
            effect(buf, resp, sizeof(resp));
        pthread_mutex_unlock(&lock);
        if (write(fd, resp, strlen(resp)) < 0)
            perror("write");
        close(fd);
    }
    return NULL;
}

static void
start_server(void)
{
    struct sockaddr_un addr = { .sun_family = AF_UNIX };
    pthread_t t;

    strlcpy(addr.sun_path, SOCK, sizeof(addr.sun_path));
    listen_fd = socket(AF_UNIX, SOCK_STREAM, 0);
    if (listen_fd < 0 ||
        bind(listen_fd, (struct sockaddr *)&addr, sizeof(addr)) != 0 ||
        listen(listen_fd, 8) != 0 ||
        pthread_create(&t, NULL, serve, NULL) != 0) {
        perror("fake nest.svc");
        exit(1);
    }
    pthread_detach(t);
}

/* ------------------------------------------------------------------------
 * The board
 * ------------------------------------------------------------------------ */

static fileheader_t
make_post(const char *filename)
{
    fileheader_t fh;
    char path[PATHLEN];
    FILE *fp;

    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.filename, filename, sizeof(fh.filename));
    strlcpy(fh.owner, "alice", sizeof(fh.owner));
    strlcpy(fh.title, "hello", sizeof(fh.title));
    strlcpy(fh.date, " 1/01", sizeof(fh.date));
    snprintf(path, sizeof(path), BDIR "/%s", filename);
    fp = fopen(path, "w");
    fprintf(fp, "the content of %s\n", filename);
    fclose(fp);
    fp = fopen(DIRPATH, "a");
    fwrite(&fh, sizeof(fh), 1, fp);
    fclose(fp);
    return fh;
}

static int
read_dir(fileheader_t *recs, int max)
{
    FILE *fp = fopen(DIRPATH, "r");
    int n;

    if (!fp)
        return 0;
    n = fread(recs, sizeof(fileheader_t), max, fp);
    fclose(fp);
    return n;
}

static const bof_actor_t alice = {
    .name = "alice", .from = "127.0.0.1", .bbs_local_user = 42,
};

/* ------------------------------------------------------------------------
 * Tests
 * ------------------------------------------------------------------------ */

static void
test_create_post(void)
{
    fileheader_t fh, recs[4];
    FILE *fp = fopen("draft.tmp", "w");

    fprintf(fp, "a new post\n");
    fclose(fp);
    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.filename, "M.100.A.AAA", sizeof(fh.filename));
    strlcpy(fh.owner, "alice", sizeof(fh.owner));
    strlcpy(fh.title, "new", sizeof(fh.title));

    bof_create_post_t req = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_header = &fh,
        .bbs_content_path = "draft.tmp",
    };

    // nest.svc fails: nothing in the list.
    forget();
    reply("CREATE_POST", "ERR down");
    EXPECT_INT(bof_create_post(&alice, &req, NULL),
               BOF_ERR_COULDNT_CREATE_POST);
    EXPECT_INT(read_dir(recs, 4), 0);

    forget();
    reply("CREATE_POST", "OK 1");
    EXPECT_OK(bof_create_post(&alice, &req, NULL));
    EXPECT(received("CREATE_POST " BOARD " M.100.A.AAA alice 9223372036854775850 "));
    EXPECT(received_ending("CREATE_POST " BOARD " M.100.A.AAA ", " -"));
    EXPECT_INT(read_dir(recs, 4), 1);
    EXPECT_STR(recs[0].filename, "M.100.A.AAA");

    // A crosspost names where it came from.
    strlcpy(fh.filename, "M.101.A.BBB", sizeof(fh.filename));
    req.bbs_crosspost_community = "Other";
    req.bbs_crosspost_file = "M.99.A.CCC";
    reply("CROSSPOST", "OK");
    forget();
    EXPECT_OK(bof_create_post(&alice, &req, NULL));
    EXPECT(received_ending("CROSSPOST Other M.99.A.CCC " BOARD " M.101.A.BBB alice 9223372036854775850 ", " 0"));

    // An exempt one says so.
    strlcpy(fh.filename, "M.102.A.DDD", sizeof(fh.filename));
    req.bbs_crosspost_exempt = 1;
    forget();
    EXPECT_OK(bof_create_post(&alice, &req, NULL));
    EXPECT(received_ending("CROSSPOST Other M.99.A.CCC " BOARD " M.102.A.DDD alice 9223372036854775850 ", " 1"));

    // The site signature goes apart from the content, in hex.
    strlcpy(fh.filename, "M.103.A.EEE", sizeof(fh.filename));
    req.bbs_crosspost_community = req.bbs_crosspost_file = NULL;
    req.bbs_crosspost_exempt = 0;
    req.bbs_url = "u";
    forget();
    EXPECT_OK(bof_create_post(&alice, &req, NULL));
    // STR_POST_MARK URL_DISPLAYNAME ": u\n" in UTF-8
    EXPECT(received_ending("CREATE_POST " BOARD " M.103.A.EEE ",
                           " e280bb20e69687e7aba0e7b6b2e59d803a20750a"));
    req.bbs_url = NULL;
    unlink("draft.tmp");
}

// The last request with its payloads, by keep_request().
static char last_request[8192];

static void
keep_request(const char *req, char *resp GCC_UNUSED, size_t sz GCC_UNUSED)
{
    strlcpy(last_request, req, sizeof(last_request));
}

// A dual-color character (its DBCS split by SGR), as in a signature,
// reaches nest.svc as SGR 66 (merged into the SGR before it, as
// big5uao.DecodeSGR66 does) and the whole character.
static void
test_create_post_dual_color(void)
{
    fileheader_t fh;
    FILE *fp = fopen("draft.tmp", "w");

    // Big5 "\xa7\xda" is U+6211.
    fprintf(fp, "body\n--\n\x1b[33m\xa7\x1b[1;31m\xda\x1b[m\xa7\x1b[32m\xda\n");
    fclose(fp);
    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.filename, "M.110.A.AAA", sizeof(fh.filename));
    strlcpy(fh.owner, "alice", sizeof(fh.owner));
    strlcpy(fh.title, "dual", sizeof(fh.title));

    bof_create_post_t req = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_header = &fh,
        .bbs_content_path = "draft.tmp",
    };

    forget();
    reply("CREATE_POST", "OK 1");
    effect = keep_request;
    EXPECT_OK(bof_create_post(&alice, &req, NULL));
    effect = NULL;
    EXPECT(strstr(last_request, "body\n--\n"
                  "\x1b[33;66;1;31m\xe6\x88\x91"
                  "\x1b[;66;32m\xe6\x88\x91\n") != NULL);
    EXPECT(strchr(last_request, '?') == NULL);
    unlink("draft.tmp");
}

// The names of system posters (Big5 on a Big5 BBS) go to nest.svc in
// UTF-8 and come back in Big5.
static void
test_system_owner_names(void)
{
#if MB_IS_BIG5
#define SYS_BIG5 "[\xa8\x74\xb2\xce]"
#define SYS_UTF8 "[\xe7\xb3\xbb\xe7\xb5\xb1]"
    fileheader_t fh;
    FILE *fp = fopen("draft.tmp", "w");

    fprintf(fp, "a system post\n");
    fclose(fp);
    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.filename, "M.120.A.AAA", sizeof(fh.filename));
    strlcpy(fh.owner, SYS_BIG5, sizeof(fh.owner));
    strlcpy(fh.title, "sys", sizeof(fh.title));

    bof_create_post_t req = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_header = &fh,
        .bbs_content_path = "draft.tmp",
    };

    forget();
    reply("CREATE_POST", "OK 1");
    EXPECT_OK(bof_create_post(&alice, &req, NULL));
    EXPECT(received("CREATE_POST " BOARD " M.120.A.AAA " SYS_UTF8 " 0 "));
    unlink("draft.tmp");

    fileheader_t post = make_post("M.121.A.AAA"), recs[8];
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
    reply("GET_CROSSPOSTS", "OK 1\nOther\tM.1.A.AAA\t" SYS_UTF8 "\t1700000000");
    EXPECT_OK(bof_list_crossposts(&alice, &lreq, &res));
    EXPECT_INT(res.count, 1);
    EXPECT_STR(cps[0].creator, SYS_BIG5);
#undef SYS_BIG5
#undef SYS_UTF8
#endif
}

static void
test_comments(void)
{
    fileheader_t fh = make_post("M.200.A.AAA"), updated, recs[8];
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
    reply("CREATE_COMMENT", "OK 3 1700000000 1 NEW 99");
    EXPECT_OK(bof_create_comment(&alice, &req, &res));
    EXPECT(received("CREATE_COMMENT " BOARD
                    " M.200.A.AAA alice 9223372036854775850 127.0.0.1 "));
    EXPECT_INT(res.bbs_floor, 3);
    EXPECT_INT(res.bbs_merged, 0);
    EXPECT_INT(updated.comments, 1);
    EXPECT_INT(updated.modified, 1700000000);
    read_dir(recs, 8);
    EXPECT_INT(recs[n - 1].comments, 1);

    // Merged into the previous one: no new comment.
    fh = updated;
    reply("CREATE_COMMENT", "OK 3 1700000001 1 MERGED 99");
    EXPECT_OK(bof_create_comment(&alice, &req, &res));
    EXPECT_INT(res.bbs_merged, 1);
    EXPECT_INT(updated.comments, 1);
    EXPECT_INT(updated.modified, 1700000001);

    // nest.svc fails: the record stays.
    fh = updated;
    reply("CREATE_COMMENT", "ERR down");
    EXPECT_INT(bof_create_comment(&alice, &req, &res),
               BOF_ERR_COULDNT_CREATE_COMMENT);
    read_dir(recs, 8);
    EXPECT_INT(recs[n - 1].modified, 1700000001);
}

// A write to a locked community fails with its own error, also kept as
// the last write error; other failures keep theirs.
static void
test_community_locked(void)
{
    fileheader_t fh = make_post("M.250.A.AAA"), updated, recs[8];
    int n = read_dir(recs, 8);
    bof_create_comment_t req = {
        .post = {
            .community = BOARD, .bbs_dir = DIRPATH, .bbs_index = n,
            .bbs_header = &fh,
        },
        .content = "nice", .bbs_text = "nice", .bbs_vote = 1,
    };
    bof_comment_response_t res = { .bbs_header = &updated };

    reply("CREATE_COMMENT", "ERR bbs_community_locked Test by sysop: restoring");
    EXPECT_INT(bof_create_comment(&alice, &req, &res),
               BOF_ERR_BBS_COMMUNITY_LOCKED);
    EXPECT_INT(bof_last_write_error(), BOF_ERR_BBS_COMMUNITY_LOCKED);
    EXPECT_STR(bof_error_name(BOF_ERR_BBS_COMMUNITY_LOCKED),
               "bbs_community_locked");

    reply("CREATE_COMMENT", "ERR down");
    EXPECT_INT(bof_create_comment(&alice, &req, &res),
               BOF_ERR_COULDNT_CREATE_COMMENT);
    EXPECT_INT(bof_last_write_error(), BOF_ERR_COULDNT_CREATE_COMMENT);

    reply("CREATE_COMMENT", "OK 1 1700000000 1 NEW 99");
    EXPECT_OK(bof_create_comment(&alice, &req, &res));
    EXPECT_INT(bof_last_write_error(), BOF_OK);
}

static void
test_votes(void)
{
    fileheader_t fh = make_post("M.300.A.AAA"), updated, recs[8];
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
    reply("CREATE_POST_LIKE_FILE", "OK 1 0");
    EXPECT_OK(bof_create_post_like(&alice, &req, &res));
    EXPECT(received("CREATE_POST_LIKE_FILE " BOARD
                    " M.300.A.AAA alice 9223372036854775850 1 127.0.0.1 "));
    EXPECT_INT(res.bbs_upvote_delta, 1);
    EXPECT_INT(res.bbs_downvote_delta, 0);
    EXPECT_INT(updated.upvote, 1);
    EXPECT_INT(updated.downvote, 0);

    // The same vote again changes nothing.
    fh = updated;
    reply("CREATE_POST_LIKE_FILE", "OK 0 0");
    EXPECT_OK(bof_create_post_like(&alice, &req, &res));
    EXPECT_INT(res.bbs_upvote_delta, 0);
    EXPECT_INT(res.bbs_downvote_delta, 0);
    read_dir(recs, 8);
    EXPECT_INT(FHDR_SCORE(&recs[n - 1]), 1);

    // Changed to a boo: one up less, one down more.
    reply("CREATE_POST_LIKE_FILE", "OK -1 1");
    req.score = -1;
    EXPECT_OK(bof_create_post_like(&alice, &req, &res));
    EXPECT_INT(res.bbs_upvote_delta, -1);
    EXPECT_INT(res.bbs_downvote_delta, 1);
    read_dir(recs, 8);
    EXPECT_INT(recs[n - 1].upvote, 0);
    EXPECT_INT(recs[n - 1].downvote, 1);
    EXPECT_INT(FHDR_SCORE(&recs[n - 1]), -1);
}

static void
test_list_post_likes(void)
{
    fileheader_t fh = make_post("M.310.A.AAA"), recs[8];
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
    reply("LIST_POST_LIKES_FILE", "OK 3\n"
          "alice\t42\t1\t1700000000\t10.0.0.1\n"
          "spammer\t9223372036854775907\t-1\t1700000001\t10.0.0.2\n"
          "carol\t44\t0\t1700000002\t-");
    EXPECT_OK(bof_list_post_likes(&alice, &req, &res));
    EXPECT(received("LIST_POST_LIKES_FILE " BOARD " M.310.A.AAA"));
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

    // Where they came from is for admins only. (Without a board cache, the
    // board cannot be found for a person: only the files backend is tried
    // here for that.)
    person.bbs_person = &user;
    req.page = 1;
    EXPECT_INT(bof_list_post_likes(&person, &req, &res),
               BOF_ERR_COULDNT_FIND_COMMUNITY);

    // Votes kept with comments only: not in the files.
    bof_community_set(&bof_community_files, NULL);
    EXPECT_INT(bof_list_post_likes(&alice, &req, &res),
               BOF_ERR_BBS_STORAGE_NOT_SUPPORTED);
    bof_community_set(&bof_community_nest, NULL);
}

static void
test_list_crossposts(void)
{
    fileheader_t fh = make_post("M.311.A.AAA"), recs[8];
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
    reply("GET_CROSSPOSTS", "OK 3\n"
          "Other\tM.1.A.AAA\talice\t1700000000\n"
          "Third\tM.2.A.BBB\tbob\t1700000001\n"
          "Other\tM.3.A.CCC\tcarol\t1700000002");
    EXPECT_OK(bof_list_crossposts(&alice, &req, &res));
    EXPECT(received("GET_CROSSPOSTS " BOARD " M.311.A.AAA"));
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
    fileheader_t fh = make_post("M.312.A.AAA"), recs[8];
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
        const char *resp;
        bof_error_t err;
        int limit;
    } cases[] = {
        { "OK", BOF_OK, 0 },
        { "ERR bbs_already_crossposted", BOF_ERR_BBS_ALREADY_CROSSPOSTED, 0 },
        { "ERR bbs_crosspost_back_to_origin",
          BOF_ERR_BBS_CROSSPOST_BACK_TO_ORIGIN, 0 },
        { "ERR bbs_crosspost_person_limit 5",
          BOF_ERR_BBS_CROSSPOST_PERSON_LIMIT, 5 },
        { "ERR bbs_crosspost_post_limit 20", BOF_ERR_BBS_CROSSPOST_POST_LIMIT,
          20 },
        { "ERR down", BOF_ERR_UNKNOWN, 0 },
    };

    for (size_t i = 0; i < sizeof(cases) / sizeof(cases[0]); i++) {
        forget();
        reply("CHECK_CROSSPOST", cases[i].resp);
        res.bbs_limit = -1;
        EXPECT_INT(bof_check_crosspost(&alice, &req, &res), cases[i].err);
        EXPECT_INT(res.bbs_limit, cases[i].limit);
    }
    EXPECT(received("CHECK_CROSSPOST " BOARD " M.312.A.AAA Other alice 9223372036854775850 0"));
    req.bbs_exempt = 1;
    forget();
    EXPECT_INT(bof_check_crosspost(&alice, &req, NULL), BOF_ERR_UNKNOWN);
    EXPECT(received("CHECK_CROSSPOST " BOARD " M.312.A.AAA Other alice 9223372036854775850 1"));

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
    fileheader_t fh = make_post("M.311.A.AAA"), recs[8];
    int n = read_dir(recs, 8);
    bof_get_crosspost_parent_t req = {
        .post = {
            .community = BOARD, .bbs_dir = DIRPATH, .bbs_index = n,
            .bbs_header = &fh,
        },
    };
    bof_post_key_t key;

    forget();
    reply("GET_CROSSPOST_PARENT",
          "OK Other\tM.1.A.AAA\talice\ttitle\tbob\t1700000000");
    EXPECT_OK(bof_get_crosspost_parent(&alice, &req, &key));
    EXPECT(received("GET_CROSSPOST_PARENT " BOARD " M.311.A.AAA"));
    EXPECT_STR(key.community, "Other");
    EXPECT_STR(key.bbs_post_file, "M.1.A.AAA");

    reply("GET_CROSSPOST_PARENT", "ERR not a crosspost");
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
    fileheader_t fh = make_post("M.400.A.AAA");
    bof_post_ref_t post = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_header = &fh,
    };
    bof_post_version_t ver = { 0 };

    // The version of the body is its time in nest.svc.
    forget();
    reply("FETCH_POST_FILE", "OK 1700000500");
    EXPECT_OK(bof_bbs_get_post_body(&post, "edit.tmp", &ver));
    EXPECT(received("FETCH_POST_FILE " BOARD " M.400.A.AAA edit.tmp"));
    EXPECT_INT((long long)ver.hash, 1700000500);
    EXPECT_INT(bof_bbs_post_version_matches(&post, &ver), 1);
    reply("FETCH_POST_FILE", "OK 1700000600");
    EXPECT_INT(bof_bbs_post_version_matches(&post, &ver), 0);

    // The file is there (nest.svc writes it): not rendered again.
    forget();
    reply("RENDER_FILE", "OK");
    char path[PATHLEN];
    EXPECT_OK(bof_bbs_get_post_file(&post, path, sizeof(path)));
    EXPECT_STR(path, BDIR "/M.400.A.AAA");
    EXPECT(!received("RENDER_FILE"));
    // Missing: rendered.
    unlink(BDIR "/M.400.A.AAA");
    EXPECT_OK(bof_bbs_get_post_file(&post, path, sizeof(path)));
    EXPECT(received("RENDER_FILE " BOARD " M.400.A.AAA " BDIR "/M.400.A.AAA modern"));
}

static void
test_comment_lines_and_revisions(void)
{
    fileheader_t fh = make_post("M.600.A.AAA");
    bof_comment_t cs[4];
    bof_comment_revision_t revs[4];
    bof_get_comments_t req = {
        .post = { .community = BOARD, .bbs_dir = DIRPATH, .bbs_header = &fh },
        .limit = 4,
    };
    bof_get_comments_response_t res = { .comments = cs };

    // A comment of several lines keeps them.
    reply("GET_COMMENTS_FILE",
          "OK 1\n1\tbob\t1700000000\t-\t1\t-\t9\tline one\tline two");
    EXPECT_OK(bof_get_comments(&req, &res));
    EXPECT_INT(res.count, 1);
    EXPECT_STR(cs[0].content, "line one\nline two");
    EXPECT_STR(cs[0].creator, "bob");
    EXPECT_INT(cs[0].bbs_vote, 1);

    bof_get_comment_revisions_t rreq = {
        .post = req.post, .bbs_floor = 1, .limit = 4,
    };
    bof_get_comment_revisions_response_t rres = { .revisions = revs };
    reply("GET_COMMENT_REVISIONS_FILE",
          "OK 3\n1\t1700000000\tbob\tedit\t-\told\tlines\n"
          "2\t1700000100\tboss\tremove\tspam\tbad\n"
          "3\t1700000200\tboss\trestore\tappeal\tbad");
    forget();
    EXPECT_OK(bof_get_comment_revisions(&rreq, &rres));
    EXPECT(received("GET_COMMENT_REVISIONS_FILE " BOARD " M.600.A.AAA 1"));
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
select_500(const fileheader_t *fh, int index GCC_UNUSED, void *ctx GCC_UNUSED)
{
    return strncmp(fh->filename, "M.500.", 6) == 0;
}

static void
test_purge(void)
{
    fileheader_t recs[16];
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
    reply("REMOVE_POST_FILE", "OK");
    EXPECT_OK(bof_purge_posts(&sys, &req, &count));
    EXPECT_INT(count, 1);
    EXPECT(received("REMOVE_POST_FILE " BOARD " M.500.A.AAA system 0 expire"));
    EXPECT(!received("REMOVE_POST_FILE " BOARD " M.501"));
    EXPECT_INT(read_dir(recs, 16), n - 1);
    EXPECT(access(BDIR "/M.500.A.AAA", F_OK) != 0);
}

// DeletePost and RemovePost go to nest.svc as such: deleted by the
// creator without a reason, or removed by a moderator with one.
static void
test_delete_and_remove(void)
{
    fileheader_t recs[16];
    bof_actor_t mod = { .name = "boss", .bbs_local_user = 7 };
    bof_post_result_t res;
    int n;

    make_post("M.510.A.AAA");
    make_post("M.511.A.AAA");
    n = read_dir(recs, 16);
    reply("DELETE_POST_FILE", "OK 1");
    reply("REMOVE_POST_FILE", "OK 1");

    forget();
    bof_delete_post_t del = {
        .post = {
            .community = BOARD, .bbs_dir = DIRPATH, .bbs_index = n - 1,
            .bbs_header = &recs[n - 2],
        },
        .deleted = 1,
    };
    EXPECT_OK(bof_delete_post(&alice, &del, &res));
    EXPECT(received("DELETE_POST_FILE " BOARD " M.510.A.AAA alice 9223372036854775850"));
    EXPECT(!received("DELETE_POST_FILE " BOARD " M.510.A.AAA alice 9223372036854775850 "));
    EXPECT(!received("REMOVE_POST_FILE"));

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
    EXPECT(received("REMOVE_POST_FILE " BOARD " M.511.A.AAA boss 9223372036854775815 spam"));
    EXPECT(!received("DELETE_POST_FILE"));
}

static void
test_create_named_and_from_body(void)
{
    fileheader_t fh, got;
    bof_post_response_t res = { .bbs_header = &got };
    char path[PATHLEN], buf[1024];
    FILE *fp;
    size_t n;

    // No name yet and only the body (a Lemmy client): named by bof,
    // written as a post of the BBS, sent to nest.svc by that name.
    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.owner, "alice", sizeof(fh.owner));
    strlcpy(fh.title, "from the web", sizeof(fh.title));
    bof_create_post_t req = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_header = &fh,
        .body = "line one",
    };
    forget();
    reply("CREATE_POST", "OK 2");
    EXPECT_OK(bof_create_post(&alice, &req, &res));
    EXPECT(strncmp(got.filename, "M.", 2) == 0);
    snprintf(buf, sizeof(buf), "CREATE_POST " BOARD " %s alice 9223372036854775850 ",
             got.filename);
    EXPECT(received(buf));
    snprintf(path, sizeof(path), BDIR "/%s", got.filename);
    fp = fopen(path, "r");
    n = fp ? fread(buf, 1, sizeof(buf) - 1, fp) : 0;
    if (fp)
        fclose(fp);
    buf[n] = '\0';
    EXPECT(strstr(buf, "line one\n") != NULL);
}

// keep_request() of EDIT_POST_FILE only.
static void
keep_request_edit(const char *req, char *resp, size_t sz)
{
    if (strncmp(req, "EDIT_POST_FILE ", 15) == 0)
        keep_request(req, resp, sz);
}

// What nest.svc does on RENDER_FILE: writes the file (its path is the
// fourth word).
static void
render_file(const char *req, char *resp GCC_UNUSED, size_t sz GCC_UNUSED)
{
    char cmd[32], b[64], f[64], path[PATHLEN];
    FILE *fp;

    if (strncmp(req, "CREATE_POST ", 12) == 0)
        keep_request(req, resp, sz);
    if (sscanf(req, "%31s %63s %63s %255s", cmd, b, f, path) == 4 &&
        strcmp(cmd, "RENDER_FILE") == 0 && (fp = fopen(path, "w"))) {
        fputs("rendered\n", fp);
        fclose(fp);
    }
}

// A Markdown body goes to nest.svc as it is (in UTF-8), with its format
// and the site signature of the actor; nest.svc writes the file.
static void
test_create_markdown(void)
{
    fileheader_t fh, got;
    bof_post_response_t res = { .bbs_header = &got };
    char path[PATHLEN], buf[256] = "";
    bof_actor_t from = alice;
    FILE *fp;

    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.owner, "alice", sizeof(fh.owner));
    strlcpy(fh.title, "md", sizeof(fh.title));
    from.from = "10.0.0.9";
    bof_create_post_t req = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_header = &fh,
        .body = "# Hi\n\n**bold**\n",
        .bbs_body_format = BOF_BODY_FORMAT_MARKDOWN,
    };
    forget();
    reply("CREATE_POST", "OK 3");
    reply("RENDER_FILE", "OK");
    effect = render_file;
    EXPECT_OK(bof_create_post(&from, &req, &res));
    EXPECT(received_ending("CREATE_POST " BOARD " ", " markdown"));
    // The body as it is, after the title: no header, no origin in it.
    EXPECT(strstr(last_request, "\nmd# Hi\n\n**bold**\n") != NULL);
    // The origin of the actor is in the site signature.
    EXPECT(!received_ending("CREATE_POST " BOARD " ", " - markdown"));
    EXPECT(received("RENDER_FILE " BOARD " "));
    snprintf(path, sizeof(path), BDIR "/%s", got.filename);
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
    strlcpy(fh.owner, "alice", sizeof(fh.owner));
    strlcpy(fh.title, "md2", sizeof(fh.title));
    req.body = NULL;
    req.bbs_content_path = "draft.tmp";
    forget();
    effect = render_file;
    EXPECT_OK(bof_create_post(&from, &req, &res));
    effect = NULL;
    EXPECT(received_ending("CREATE_POST " BOARD " ", " markdown"));
    EXPECT(strstr(last_request, "\nmd2# From a file\n") != NULL);
    snprintf(path, sizeof(path), BDIR "/%s", got.filename);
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
    fileheader_t fh = make_post("M.430.A.AAA"), recs[64];
    bof_post_ref_t post = {
        .community = BOARD, .bbs_dir = DIRPATH,
        .bbs_index = read_dir(recs, 64), .bbs_header = &fh,
    };
    bof_post_version_t ver = { 0 };
    char *out = NULL;

    reply("FETCH_POST_FILE", "OK 1700000500 2 markdown\nmd");
    EXPECT_OK(bof_bbs_get_post_body(&post, "edit.tmp", &ver));
    EXPECT_INT(ver.bbs_body_format, BOF_BODY_FORMAT_MARKDOWN);
    reply("FETCH_POST_FILE", "OK 1700000500 2 bbs\nmd");
    EXPECT_OK(bof_bbs_get_post_body(&post, "edit.tmp", &ver));
    EXPECT_INT(ver.bbs_body_format, BOF_BODY_FORMAT_BBS);
    reply("FETCH_POST_FILE", "OK 1700000500");
    EXPECT_OK(bof_bbs_get_post_body(&post, "edit.tmp", &ver));
    EXPECT_INT(ver.bbs_body_format, BOF_BODY_FORMAT_BBS);

    forget();
    reply("RENDER_MARKDOWN", "OK 10\n\x1b[1mhi\x1b[m");  // + "\n"
    effect = keep_request;
    EXPECT_OK(bof_bbs_render_markdown("**hi**", &out));
    effect = NULL;
    EXPECT_STR(out ? out : "", "\x1b[1mhi\x1b[m\n");
    free(out);
    EXPECT_STR(last_request, "RENDER_MARKDOWN 6\n**hi**");
    reply("RENDER_MARKDOWN", "ERR bad");
    EXPECT_INT(bof_bbs_render_markdown("x", &out), BOF_ERR_INVALID_BODY_FIELD);
    bof_nest_set_socket("/nonexistent/nest.sock");
    EXPECT_INT(bof_bbs_render_markdown("x", &out),
               BOF_ERR_BBS_STORAGE_NOT_SUPPORTED);
    bof_nest_set_socket(SOCK);

    // EditPost with the body in memory: sent as it is, without a version
    // (the last writer wins); not with a file too.
    forget();
    reply("EDIT_POST_FILE", "OK 1 1700000700");
    reply("RENDER_FILE", "OK");
    effect = keep_request_edit;
    bof_edit_post_t req = { .post = post, .body = "## new body\n" };
    bof_post_response_t res = { 0 };
    EXPECT_OK(bof_edit_post(&alice, &req, &res));
    effect = NULL;
    EXPECT_INT(res.bbs_body_saved, 1);
    EXPECT(received("EDIT_POST_FILE " BOARD " M.430.A.AAA alice "));
    EXPECT(strstr(last_request, " 0 5 12 -\n") != NULL);
    EXPECT(strstr(last_request, "## new body\n") != NULL);
    req.bbs_body_path = "tmp/x";
    EXPECT_INT(bof_edit_post(&alice, &req, &res), BOF_ERR_INVALID_BODY_FIELD);

    // A new format goes with the body (after the edit line); none without.
    bof_body_format_t md = BOF_BODY_FORMAT_MARKDOWN;
    read_dir(recs, 64);
    fh = recs[post.bbs_index - 1];      // as the edit left it
    req.bbs_body_path = NULL;
    req.bbs_body_format = &md;
    forget();
    EXPECT_OK(bof_edit_post(&alice, &req, &res));
    EXPECT(received_ending("EDIT_POST_FILE " BOARD " M.430.A.AAA alice ", " 12 - markdown"));
    req.body = NULL;
    EXPECT_INT(bof_edit_post(&alice, &req, &res), BOF_ERR_INVALID_BODY_FIELD);
}

static void
test_ids_and_revisions(void)
{
    fileheader_t fh = make_post("M.700.A.AAA");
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
    reply("GET_POST_FILE",
          "OK 42 0 " BOARD " M.700.A.AAA alice 9223372036854775850 1 0 0 0 0 5 9");
    EXPECT_OK(bof_bbs_get_post_id(&post, &id));
    EXPECT_INT(id, 42);
    reply("GET_POST", "OK 42 0 " BOARD " M.700.A.AAA alice 9223372036854775850 1 0 0 0 0 5 9");
    EXPECT_OK(bof_bbs_get_post_key(42, &key));
    EXPECT_STR(key.community, BOARD);
    EXPECT_STR(key.bbs_post_file, "M.700.A.AAA");
    reply("GET_POST", "ERR post not found");
    EXPECT_INT(bof_bbs_get_post_key(43, &key), BOF_ERR_COULDNT_FIND_POST);
    // So are those of communities.
    reply("GET_COMMUNITY", "OK 40\nEncoding: utf-8\nID: 7\nName: " BOARD);
    EXPECT_OK(bof_bbs_community_id(BOARD, &cid));
    EXPECT_INT(cid, 7);

    // The versions nest.svc keeps, oldest first; one fetched by its rev.
    reply("GET_POST_REVISIONS_FILE",
          "OK 2\n3\t1700000000\talice\told title\n5\t1700000100\tbob");
    EXPECT_OK(bof_bbs_get_post_revisions(&post, &revs));
    EXPECT_INT(revs, 2);
    forget();
    EXPECT_OK(bof_bbs_get_post_revision_file(&post, 2, path, sizeof(path)));
    EXPECT(received("GET_POST_REVISIONS_FILE " BOARD " M.700.A.AAA 5 "));
    EXPECT_INT(bof_bbs_get_post_revision_file(&post, 3, path, sizeof(path)),
               BOF_ERR_COULDNT_FIND_POST);
    // Who saved them and when.
    bof_bbs_post_revision_t info[4];
    bof_bbs_list_post_revisions_t lreq = { .post = post, .limit = 4 };
    bof_bbs_list_post_revisions_response_t lres = { .revisions = info };
    EXPECT_OK(bof_bbs_list_post_revisions(&lreq, &lres));
    EXPECT_INT(lres.bbs_total, 2);
    EXPECT_INT(lres.count, 2);
    EXPECT_INT(info[1].number, 2);
    EXPECT_INT(info[1].edited_at, 1700000100);
    EXPECT_STR(info[1].editor, "bob");
    EXPECT_STR(info[0].name, "old title");
    lreq.start = 1;
    EXPECT_OK(bof_bbs_list_post_revisions(&lreq, &lres));
    EXPECT_INT(lres.count, 1);
    EXPECT_STR(info[0].editor, "bob");
    // None there: the time capsule of the files (none either).
    reply("GET_POST_REVISIONS_FILE", "OK 0");
    EXPECT_OK(bof_bbs_get_post_revisions(&post, &revs));
    EXPECT_INT(revs, 0);
}

// The fixes of what came from pttbbs.cmd: the record of a post made while
// the cache could not be written, comments by page, and addresses only
// where the board shows them.
static void
test_cache_failure_pages_and_addresses(void)
{
    fileheader_t fh, got;
    bof_post_response_t res = { .bbs_header = &got };
    bof_comment_t cs[4];

    // The board in the board cache, as the BBS keeps it.
    SHM = calloc(1, sizeof(SHM_t));
    bcache = SHM->bcache;
    strlcpy(bcache[0].brdname, BOARD, sizeof(bcache[0].brdname));
    SHM->Bnumber = 1;
    SHM->bsorted[0][0] = 0;

    // nest.svc has the post, the list of the cache cannot take it: the
    // record is still given, as nest.svc has it.
    mkdir(BDIR "/broken.DIR", 0755);
    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.owner, "alice", sizeof(fh.owner));
    strlcpy(fh.title, "cached later", sizeof(fh.title));
    bof_create_post_t req = {
        .community = BOARD, .bbs_dir = BDIR "/broken.DIR", .bbs_header = &fh,
        .body = "text", .bbs_from = "127.0.0.1",
    };
    memset(&got, 0, sizeof(got));
    forget();
    reply("CREATE_POST", "OK 3");
    EXPECT_OK(bof_create_post(&alice, &req, &res));
    // The body has its site signature: not given again apart (in hex).
    EXPECT(!received("e280bb"));
    EXPECT(strncmp(got.filename, "M.", 2) == 0);
    EXPECT_STR(got.title, "cached later");
    EXPECT(access(BOF_STORAGE_LOG, F_OK) == 0);    // to bring in step

    // Comments by page: of all, from the floor; of one person, counted.
    fileheader_t p = make_post("M.700.A.AAA");
    bof_get_comments_t get = {
        .post = { .community = BOARD, .bbs_dir = DIRPATH, .bbs_header = &p },
        .page = 3, .limit = 2,
    };
    bof_get_comments_response_t gres = { .comments = cs };
    reply("GET_COMMENTS_FILE",
          "OK 2\n5\tbob\t1700000000\t1.2.3.4\t1\t-\t9\tfive\n"
          "6\tbob\t1700000000\t1.2.3.4\t1\t-\t10\tsix");
    forget();
    EXPECT_OK(bof_get_comments(&get, &gres));
    EXPECT(received("GET_COMMENTS_FILE " BOARD " M.700.A.AAA 5 2 -"));
    EXPECT_INT(gres.count, 2);
    EXPECT_INT(cs[0].bbs_floor, 5);
    // The address is private on a board that does not show it.
    EXPECT(strstr(cs[0].bbs_tail, "1.2.3.4") == NULL);
    get.page = 2;
    get.bbs_creator = "bob";
    forget();
    EXPECT_OK(bof_get_comments(&get, &gres));
    EXPECT(received("GET_COMMENTS_FILE " BOARD " M.700.A.AAA 1 4 bob"));
    EXPECT_INT(gres.count, 0);  // the first two of bob are skipped
    // Shown where the board shows it.
    bcache[0].brdattr |= BRD_COMMENT_SHOWIP;
    get.page = 1;
    get.bbs_creator = NULL;
    EXPECT_OK(bof_get_comments(&get, &gres));
    EXPECT(strstr(cs[0].bbs_tail, "1.2.3.4") != NULL);

    free(SHM);
    SHM = NULL;
    bcache = NULL;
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
    storage_to_mb(buf, buf, sizeof(buf));
    return buf;
}

// As nest.svc: it writes a note over the article of a post it takes down,
// the article again when it takes one back, and the body into the target
// of FETCH_POST_FILE (none for "-"). recover_fails: RECOVER_POST_FILE
// fails (recover_fails_next: that many times); fail_file: commands on that
// file fail.
static int recover_fails, recover_fails_next;
static const char *fail_file;

static void
like_nest(const char *req, char *resp, size_t sz)
{
    char cmd[64] = "", board[64] = "", file[64] = "", target[256] = "";
    char path[PATHLEN];

    sscanf(req, "%63s %63s %63s %255s", cmd, board, file, target);
    snprintf(path, sizeof(path), "boards/%c/%s/%s", board[0], board, file);
    if (fail_file && strcmp(file, fail_file) == 0) {
        snprintf(resp, sz, "ERR failed\n");
        return;
    }
    if (!strcmp(cmd, "DELETE_POST_FILE") || !strcmp(cmd, "REMOVE_POST_FILE")) {
        if (strncmp(resp, "OK", 2) == 0 && access(path, F_OK) == 0)
            spit(path, "[deleted]\n");
    } else if (!strcmp(cmd, "RECOVER_POST_FILE")) {
        if (recover_fails || (recover_fails_next > 0 && recover_fails_next--))
            snprintf(resp, sz, "ERR post not found\n");
        else
            spit(path, "rendered by nest.svc\n");
    } else if (!strcmp(cmd, "FETCH_POST_FILE") && strcmp(target, "-") != 0) {
        spit(target, "body line\nsecret here\n");
    }
}

static void
test_version_only(void)
{
    fileheader_t fh = make_post("M.410.A.AAA");
    bof_post_ref_t post = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_header = &fh,
    };
    bof_post_version_t ver = { .hash = 1700000500 };

    effect = like_nest;
    forget();
    reply("FETCH_POST_FILE", "OK 1700000500 5\nhello");
    EXPECT_INT(bof_bbs_post_version_matches(&post, &ver), 1);
    EXPECT(received("FETCH_POST_FILE " BOARD " M.410.A.AAA - "));
    EXPECT(!received("FETCH_POST_FILE " BOARD " M.410.A.AAA /dev/null"));
    effect = NULL;
}

static int
find_record(const char *filename, fileheader_t *out)
{
    fileheader_t recs[64];
    int n = read_dir(recs, 64);

    for (int i = 0; i < n; i++)
        if (strcmp(recs[i].filename, filename) == 0) {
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
    fileheader_t fh, kept, ar;
    bof_post_result_t res;
    int i, archived;

    effect = like_nest;
    reply("DELETE_POST_FILE", "OK 1");
    reply("REMOVE_POST_FILE", "OK 1");
    make_post("M.520.A.AAA");
    i = find_record("M.520.A.AAA", &fh);
    archived = timecapsule_get_max_archive_number(DIRPATH, sizeof(fh));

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
    EXPECT_INT(timecapsule_get_max_archive_number(DIRPATH, sizeof(fh)),
               archived);
    EXPECT(timecapsule_get_max_revision_number(BDIR "/M.520.A.AAA") <= 0);

    // Neither nest.svc nor the time capsule has it: the note left by an
    // older version stays.
    ar = fh;
    ar.filemode = FILE_MARKED;
    ar.multi.money = 30;
    bof_bbs_restore_post_t rs = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_archived = &ar,
    };
    bof_post_response_t pres = { .bbs_header = &kept };
    spit(BDIR "/M.520.A.AAA", "[deleted]\n");
    recover_fails = 1;
    forget();
    EXPECT_INT(bof_bbs_restore_post(&mod, &rs, &pres),
               BOF_ERR_COULDNT_FIND_POST);
    EXPECT(received("RECOVER_POST_FILE " BOARD " M.520.A.AAA"));
    EXPECT(find_record("M.520.A.AAA", NULL) == 0);
    EXPECT_STR(slurp(BDIR "/M.520.A.AAA"), "[deleted]\n");
    recover_fails = 0;
    reply("RECOVER_POST_FILE", "OK");

    // Taken back: the record as listed (its marks and money), and the
    // article as nest.svc writes it.
    EXPECT_OK(bof_bbs_restore_post(&mod, &rs, &pres));
    EXPECT_STR(kept.filename, "M.520.A.AAA");
    EXPECT(find_record("M.520.A.AAA", &kept) > 0);
    EXPECT_INT(kept.filemode, FILE_MARKED);
    EXPECT_INT(kept.multi.money, 30);
    EXPECT_STR(kept.owner, "alice");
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
    EXPECT_INT(timecapsule_get_max_archive_number(DIRPATH, sizeof(fh)),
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
    fileheader_t posts[4], fh, kept;
    bof_bbs_list_archived_posts_t req = {
        .community = TBOARD, .bbs_dir = TDIRPATH, .limit = 2,
    };
    bof_bbs_list_archived_posts_response_t res = { .posts = posts };
    char path[PATHLEN];
    FILE *fp;

    mkdir(TDIR, 0755);
    reply("GET_DELETED_POSTS_FILE",
          "OK 2 5\n"
          "M.600.A.AAA\tbob\t1700000000\t2\t10\t1700000500\tremoved\tboss\tone\n"
          "M.601.A.AAA\talice\t1700000100\t0\t0\t1700000600\tdeleted\talice\ttwo");
    forget();
    EXPECT_OK(bof_bbs_list_archived_posts(&req, &res));
    EXPECT(received("GET_DELETED_POSTS_FILE " TBOARD " 0 2"));
    EXPECT_INT(res.bbs_total, 5);
    EXPECT_INT(res.count, 2);
    EXPECT_STR(posts[0].filename, "M.600.A.AAA");
    EXPECT_STR(posts[0].owner, "bob");
    EXPECT_STR(posts[0].title, "one");
    EXPECT_INT(posts[0].filemode, 2);
    EXPECT_INT(posts[0].multi.money, 10);
    EXPECT(posts[0].date[0] != '\0');
    EXPECT_STR(posts[1].filename, "M.601.A.AAA");

    // One archived by the time capsule before.
    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.filename, "M.590.A.AAA", sizeof(fh.filename));
    strlcpy(fh.owner, "carol", sizeof(fh.owner));
    strlcpy(fh.title, "legacy", sizeof(fh.title));
    strlcpy(fh.date, " 1/01", sizeof(fh.date));
    snprintf(path, sizeof(path), TDIR "/%s", fh.filename);
    fp = fopen(path, "w");
    fputs("the legacy post\n", fp);
    fclose(fp);
    EXPECT(timecapsule_archive_new_revision(path, &fh, sizeof(fh), NULL, 0));
    unlink(path);

    res.count = 0;
    forget();
    EXPECT_OK(bof_bbs_list_archived_posts(&req, &res));
    EXPECT_INT(res.bbs_total, 6);
    EXPECT_INT(res.count, 2);
    EXPECT_STR(posts[0].filename, "M.590.A.AAA");
    EXPECT_STR(posts[1].filename, "M.600.A.AAA");
    EXPECT(received("GET_DELETED_POSTS_FILE " TBOARD " 0 1"));
    req.start = 2;
    res.count = 0;
    forget();
    EXPECT_OK(bof_bbs_list_archived_posts(&req, &res));
    EXPECT(received("GET_DELETED_POSTS_FILE " TBOARD " 1 2"));
    EXPECT_STR(posts[0].filename, "M.600.A.AAA");

    // nest.svc does not answer: the time capsule only.
    reply("GET_DELETED_POSTS_FILE", "ERR down");
    req.start = 0;
    res.count = 0;
    EXPECT_OK(bof_bbs_list_archived_posts(&req, &res));
    EXPECT_INT(res.bbs_total, 1);
    EXPECT_INT(res.count, 1);

    // Restoring it: nest.svc does not have it until the article is back.
    effect = like_nest;
    reply("RECOVER_POST_FILE", "OK");
    recover_fails_next = 1;
    bof_bbs_restore_post_t rs = {
        .community = TBOARD, .bbs_dir = TDIRPATH, .bbs_archived = &posts[0],
    };
    bof_post_response_t pres = { .bbs_header = &kept };
    EXPECT_OK(bof_bbs_restore_post(&mod, &rs, &pres));
    EXPECT_INT(recover_fails_next, 0);
    EXPECT_STR(kept.filename, "M.590.A.AAA");
    EXPECT_STR(kept.owner, "carol");
    EXPECT_STR(slurp(path), "rendered by nest.svc\n");
    effect = NULL;
}

static int
select_53x(const fileheader_t *fh, int index GCC_UNUSED, void *ctx)
{
    (*(int *)ctx)++;
    return strncmp(fh->filename, "M.53", 4) == 0;
}

static int removed_53x;

static void
count_removed(const fileheader_t *fh GCC_UNUSED, void *ctx)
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
    reply("REMOVE_POST_FILE", "OK 1");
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
    fileheader_t fh = make_post("M.540.A.AAA"), updated;
    int i = find_record("M.540.A.AAA", NULL);
    bof_post_ref_t post = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_index = i,
        .bbs_header = &fh,
    };
    bof_comment_response_t res = { .bbs_header = &updated };
    bof_create_comment_t cr = {
        .post = post, .content = "hi", .bbs_text = "hi", .bbs_vote = 1,
    };

    reply("CREATE_COMMENT", "OK 1 1700000000 0 NEW 5");
    EXPECT_OK(bof_create_comment(&alice, &cr, &res));
    EXPECT_INT(res.bbs_file_size, strlen("the content of M.540.A.AAA\n"));
    EXPECT_INT(FHDR_SCORE(&updated), 0);   // votes are apart (rating)

    reply("GET_COMMENTS_FILE",
          "OK 1 1\n1\talice\t1700000000\t-\t1\t\t5\told");
    reply("EDIT_COMMENT_FILE", "OK 1");
    reply("RENDER_FILE", "OK");
    bof_edit_comment_t ed = {
        .post = post, .bbs_floor = 1, .bbs_creator = "alice",
        .bbs_old_content = "old", .content = "new",
    };
    forget();
    EXPECT_OK(bof_edit_comment(&alice, &ed, &res));
    EXPECT(received("EDIT_COMMENT_FILE " BOARD " M.540.A.AAA 1 alice 9223372036854775850 3"));
    // It said something else meanwhile.
    ed.bbs_old_content = "older";
    forget();
    EXPECT_INT(bof_edit_comment(&alice, &ed, &res),
               BOF_ERR_COULDNT_UPDATE_COMMENT);
    EXPECT(!received("EDIT_COMMENT_FILE"));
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
    reply("GET_COMMENTS_FILE",
          "OK 1 1\n1\talice\t1700000000\t-\t1\t\t5\told\tlines");
    reply("EDIT_COMMENT_FILE", "OK 2");
    reply("RENDER_FILE", "OK");
    ed.bbs_old_content = "old\nlines";
    ed.content = "two\nlines";
    forget();
    EXPECT_OK(bof_edit_comment(&alice, &ed, &res));
    EXPECT(received("EDIT_COMMENT_FILE " BOARD " M.540.A.AAA 1 alice 9223372036854775850 9"));

    // Without its floor: a line of a comment merged of several.
    reply("GET_COMMENTS_FILE",
          "OK 2 2\n1\talice\t1700000000\t-\t1\t\t5\tfirst\n"
          "2\talice\t1700000000\t-\t1\t\t6\tsecond\tthird");
    reply("REMOVE_COMMENT_FILE", "OK 1");
    bof_actor_t mod = { .name = "boss", .bbs_local_user = 7 };
    bof_remove_comment_t rm = {
        .removed = 1,
        .post = post, .bbs_author = "alice", .bbs_content = "third",
        .reason = "spam",
    };
    forget();
    EXPECT_OK(bof_remove_comment(&mod, &rm, &res));
    EXPECT(received("GET_COMMENTS_FILE " BOARD " M.540.A.AAA 1 256 alice"));
    EXPECT(received("REMOVE_COMMENT_FILE " BOARD " M.540.A.AAA 2 boss 9223372036854775815 spam"));
    rm.bbs_content = "fourth";
    EXPECT_INT(bof_remove_comment(&mod, &rm, &res),
               BOF_ERR_COULDNT_FIND_COMMENT);

    // Restored by its floor; nest.svc refuses one its creator deleted.
    rm.removed = 0;
    rm.reason = "appeal";
    EXPECT_INT(bof_remove_comment(&mod, &rm, &res),
               BOF_ERR_INVALID_BODY_FIELD);
    rm.bbs_floor = 2;
    reply("RECOVER_COMMENT_FILE", "OK");
    forget();
    EXPECT_OK(bof_remove_comment(&mod, &rm, &res));
    EXPECT(received("RECOVER_COMMENT_FILE " BOARD " M.540.A.AAA 2 boss 9223372036854775815 appeal"));
    reply("RECOVER_COMMENT_FILE", "ERR couldnt_find_comment");
    EXPECT_INT(bof_remove_comment(&mod, &rm, &res),
               BOF_ERR_COULDNT_FIND_COMMENT);

    // Removed (-1) or deleted (-2) ones say nothing (as in the files); an
    // edited one has the mark; the room is that of the longest line.
    bof_comment_t cs[4];
    bof_get_comments_t get = { .post = post, .limit = 4 };
    bof_get_comments_response_t gres = { .comments = cs };
    reply("GET_COMMENTS_FILE",
          "OK 3 3\n1\tbob\t1700000000\t-\t-1\tspam\t5\tbad words\n"
          "2\talice\t1700000000/1700000100\t-\t3\t\t6\tab\tabcd\n"
          "3\tcarol\t1700000000\t-\t-2\t\t7\tmine\n"
          "4\tdave\t1700000000\t-\t-3\tevading\t8\tboth");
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
    EXPECT_INT(cs[1].bbs_edited, 1);
    EXPECT(cs[1].bbs_tail[0] == BOF_COMMENT_EDITED_MARK);
    EXPECT_INT(cs[1].bbs_width, 4);
}

// A hidden post (FILE_HIDE) is rendered into its own file: nest.svc
// writes the placeholder there.
static void
test_locked_file(void)
{
    fileheader_t fh;
    bof_post_ref_t post = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_header = &fh,
    };
    char path[PATHLEN];

    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.filename, "M.801.A.AAA", sizeof(fh.filename));
    fh.filemode = FILE_HIDE;
    reply("RENDER_FILE", "OK");
    forget();
    EXPECT_OK(bof_bbs_get_post_file(&post, path, sizeof(path)));
    EXPECT(received("RENDER_FILE " BOARD " M.801.A.AAA " BDIR
                    "/M.801.A.AAA modern"));
}

// Modes go to nest.svc first: if it does not take them, the cache stays.
static void
test_modes_first(void)
{
    fileheader_t fh = make_post("M.550.A.AAA"), updated, rec;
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

    reply("SET_META_FILE", "ERR down");
    EXPECT_INT(bof_feature_post(&mod, &req, &res),
               BOF_ERR_COULDNT_UPDATE_POST);
    find_record("M.550.A.AAA", &rec);
    EXPECT_INT(rec.filemode & FILE_BOTTOM, 0);
    reply("SET_META_FILE", "OK");
    forget();
    EXPECT_OK(bof_feature_post(&mod, &req, &res));
    snprintf(want, sizeof(want), "SET_META_FILE " BOARD " M.550.A.AAA %d ",
             FILE_BOTTOM | FILE_MARKED);
    EXPECT(received(want));
    find_record("M.550.A.AAA", &rec);
    EXPECT(rec.filemode & FILE_BOTTOM);
    EXPECT(updated.filemode & FILE_BOTTOM);

    // The money of an edit, too.
    int32_t money = 30;
    bof_edit_post_t ed = { .post = req.post, .bbs_money = &money };
    ed.post.bbs_header = &rec;
    reply("SET_META_FILE", "ERR down");
    EXPECT_INT(bof_edit_post(&mod, &ed, &res), BOF_ERR_COULDNT_UPDATE_POST);
    find_record("M.550.A.AAA", &rec);
    EXPECT_INT(rec.multi.money, 0);
    reply("SET_META_FILE", "OK");
    EXPECT_OK(bof_edit_post(&mod, &ed, &res));
    find_record("M.550.A.AAA", &rec);
    EXPECT_INT(rec.multi.money, 30);
}

// The versions from before nest.svc (the time capsule) come first.
static void
test_merged_revisions(void)
{
    fileheader_t fh = make_post("M.560.A.AAA");
    bof_post_ref_t post = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_index = 1,
        .bbs_header = &fh,
    };
    bof_bbs_post_revision_t info[4];
    bof_bbs_list_post_revisions_t lreq = { .post = post, .limit = 4 };
    bof_bbs_list_post_revisions_response_t lres = { .revisions = info };
    char path[PATHLEN];
    int revs = 0;

    // A version from before nest.svc.
    timecapsule_archive_new_revision(BDIR "/M.560.A.AAA", &fh, sizeof(fh),
                                     NULL, 0);
    reply("GET_POST_REVISIONS_FILE",
          "OK 2\n3\t1700000000\talice\n5\t1700000100\tbob");
    EXPECT_OK(bof_bbs_get_post_revisions(&post, &revs));
    EXPECT_INT(revs, 3);
    EXPECT_OK(bof_bbs_get_post_revision_file(&post, 1, path, sizeof(path)));
    EXPECT(strstr(slurp(path), "the content of M.560.A.AAA") != NULL);
    forget();
    EXPECT_OK(bof_bbs_get_post_revision_file(&post, 3, path, sizeof(path)));
    EXPECT(received("GET_POST_REVISIONS_FILE " BOARD " M.560.A.AAA 5 "));
    EXPECT_INT(bof_bbs_get_post_revision_file(&post, 4, path, sizeof(path)),
               BOF_ERR_COULDNT_FIND_POST);
    EXPECT_OK(bof_bbs_list_post_revisions(&lreq, &lres));
    EXPECT_INT(lres.bbs_total, 3);
    EXPECT_INT(lres.count, 3);
    EXPECT_INT(info[0].number, 1);
    EXPECT_INT(info[1].number, 2);
    EXPECT_STR(info[1].editor, "alice");
    EXPECT_INT(info[2].number, 3);
    EXPECT_STR(info[2].editor, "bob");
    lreq.start = 2;
    EXPECT_OK(bof_bbs_list_post_revisions(&lreq, &lres));
    EXPECT_INT(lres.count, 1);
    EXPECT_INT(info[0].number, 3);
}

// The note of a reset score and masking go into the body nest.svc keeps;
// masking covers the comments too.
static void
test_reset_and_mask(void)
{
    fileheader_t fh = make_post("M.570.A.AAA"), updated, rec;
    int i = find_record("M.570.A.AAA", NULL);
    bof_post_ref_t post = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_index = i,
        .bbs_header = &fh,
    };
    bof_post_response_t res = { .bbs_header = &updated };
    bof_actor_t mod = { .name = "boss", .bbs_local_user = 7 };

    effect = like_nest;
    reply("RESET_POST_SCORE_FILE", "OK");
    reply("FETCH_POST_FILE", "OK 1700000500 5\nhello");
    reply("EDIT_POST_FILE", "OK 2 1700000600");
    reply("RENDER_FILE", "OK");
    reply("EDIT_COMMENT_FILE", "OK 1");
    bof_bbs_reset_post_score_t rs = { .post = post };
    forget();
    EXPECT_OK(bof_bbs_reset_post_score(&mod, &rs, &res));
    EXPECT(received("RESET_POST_SCORE_FILE " BOARD " M.570.A.AAA"));
    EXPECT(received("EDIT_POST_FILE " BOARD " M.570.A.AAA boss 9223372036854775815 1700000500 "));
    EXPECT_INT(updated.upvote, 0);
    EXPECT_INT(updated.downvote, 0);
    // The cache does not get the note (nest.svc writes the article).
    EXPECT_STR(slurp(BDIR "/M.570.A.AAA"), "the content of M.570.A.AAA\n");

    reply("GET_COMMENTS_FILE",
          "OK 2 2\n1\tbob\t1700000000\t-\t1\t\t5\tclean\n"
          "2\tbob\t1700000000\t-\t3\t\t6\tok\ta secret");
    bof_bbs_mask_post_t mk = { .post = post, .pattern = "secret" };
    forget();
    EXPECT_OK(bof_bbs_mask_post(&mod, &mk, &res));
    EXPECT(received("EDIT_POST_FILE " BOARD " M.570.A.AAA boss 9223372036854775815 1700000500 "));
    EXPECT(received("EDIT_COMMENT_FILE " BOARD " M.570.A.AAA 2 boss 9223372036854775815 "));
    EXPECT(!received("EDIT_COMMENT_FILE " BOARD " M.570.A.AAA 1 "));
    mk.pattern = "nowhere";
    EXPECT_INT(bof_bbs_mask_post(&mod, &mk, &res), BOF_ERR_NOT_FOUND);
    find_record("M.570.A.AAA", &rec);
    effect = NULL;
}

// keep_request() with the payload after a NUL (serve() reads into 8192
// bytes, as large as last_request).
static void
keep_raw_request(const char *req, char *resp GCC_UNUSED, size_t sz GCC_UNUSED)
{
    memcpy(last_request, req, sizeof(last_request));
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
    bof_modlog_init(&m, "act");
    bof_modlog_add_audit(&m, "secret", "x");
    reply("BBS_CREATE_MODLOG", "OK 1");
    effect = keep_raw_request;
    forget();
    EXPECT_INT(bof_modlog_write(BOARD, &mod, "why", 0, &m), 0);
    effect = NULL;
    EXPECT(received("BBS_CREATE_MODLOG " BOARD " - - 0 9223372036854775815 0 "));
    // mod_name, role, other, action, reason, text, audit_text, from.
    EXPECT(memmem(last_request, sizeof(last_request), "boss\0BM\0\0act\0why\0",
                  17) != NULL);
    EXPECT(strstr(slurp(BDIR "/" FN_MODLOG), "BM act: why\n") != NULL);
    EXPECT(strstr(slurp(BDIR "/" FN_MODLOG), "secret") == NULL);
    EXPECT(strstr(slurp(BDIR "/" FN_MODLOG_AUDIT), "secret: x") != NULL);

    // The reason of an action in the police log is not a column.
    effect = keep_raw_request;
    EXPECT_INT(bof_modlog_write(BOARD, &mod, "why", 1, &m), 0);
    effect = NULL;
    EXPECT(memmem(last_request, sizeof(last_request), "\0act\0\0", 6) != NULL);

    reply("BBS_CREATE_MODLOG", "ERR down");
    EXPECT_INT(bof_modlog_write(BOARD, &mod, "later", 0, &m), -1);
    EXPECT(strstr(slurp(BDIR "/" FN_MODLOG), "BM act: later\n") != NULL);

    reply("BBS_CREATE_MODLOG", "OK 2");
    forget();
    EXPECT_INT(bof_modlog_note_edit(BOARD, &mod), 0);
    EXPECT(received("BBS_CREATE_MODLOG " BOARD " bbs_edit_modlog - 0 9223372036854775815 0 "));
    EXPECT(strstr(slurp(BDIR "/" FN_MODLOG_AUDIT), STR_MODLOG_EDITED) != NULL);

    // A ban goes to nest.svc (which writes the file in the home) with the
    // account bof found, and its record names who was banned.
    bof_ban_from_community_t ban = {
        .community = BOARD, .person = { .name = "spammer" }, .ban = 1,
        .expires = 2000000000, .reason = "ad", .bbs_modlog = &m,
    };
    reply("BAN_FROM_COMMUNITY", "OK 0");
    reply("BBS_CREATE_MODLOG", "OK 3");
    effect = keep_raw_request;
    forget();
    EXPECT_INT(bof_ban_from_community(&mod, &ban), BOF_OK);
    effect = NULL;
    EXPECT(received("BAN_FROM_COMMUNITY " BOARD " spammer 9223372036854775907 1 2000000000 boss "));
    EXPECT(received("BBS_CREATE_MODLOG " BOARD " mod_ban_from_community - 0 9223372036854775815 0 "));
    static const char fields[] = "boss\0BM\0spammer\0act\0ad\0";
    EXPECT(memmem(last_request, sizeof(last_request), fields,
                  sizeof(fields) - 1) != NULL);
    ban.ban = 0;
    forget();
    EXPECT_INT(bof_ban_from_community(&mod, &ban), BOF_OK);
    EXPECT(received("BAN_FROM_COMMUNITY " BOARD " spammer 9223372036854775907 0 0 boss "));
    EXPECT(received("BBS_CREATE_MODLOG " BOARD " mod_ban_from_community - 0 9223372036854775815 1 "));
    reply("BAN_FROM_COMMUNITY", "ERR down");
    EXPECT_INT(bof_ban_from_community(&mod, &ban),
               BOF_ERR_COULDNT_UPDATE_COMMUNITY);

    // bof tells the kind and the post of an action on a post.
    fileheader_t fh = make_post("M.580.A.AAA"), updated;
    bof_post_ref_t post = {
        .community = BOARD, .bbs_dir = DIRPATH,
        .bbs_index = find_record("M.580.A.AAA", NULL), .bbs_header = &fh,
    };
    bof_post_response_t res = { .bbs_header = &updated };
    effect = like_nest;
    reply("RESET_POST_SCORE_FILE", "OK");
    reply("FETCH_POST_FILE", "OK 1700000500 5\nhello");
    reply("EDIT_POST_FILE", "OK 2 1700000600");
    reply("RENDER_FILE", "OK");
    bof_bbs_reset_post_score_t rs = { .post = post, .bbs_modlog = &m };
    forget();
    EXPECT_OK(bof_bbs_reset_post_score(&mod, &rs, &res));
    effect = NULL;
    EXPECT(received("BBS_CREATE_MODLOG " BOARD
                    " bbs_reset_post_score M.580.A.AAA 0 9223372036854775815 0 "));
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
          "OK 2\n"
          "8\tmod_ban_from_community\t1700000100\t" BOARD
          "\t1\t7\tboss\tBM\tspammer\t0\t0\tunmute\tok\\tnow\tpub\\n\t"
          "aud\\n  by: boss (1.2.3.4)\\n\t1.2.3.4\t2000000000\n"
          "5\tmod_remove_comment\t1700000000\t" BOARD
          "\t0\t0\t\tBM\t\t12\t786435\tremove\t\t\t\t\t0\n");
    forget();
    EXPECT_OK(bof_get_modlog(&sys, &req, &res));
    EXPECT(received("GET_MODLOG " BOARD " mod_ban_from_community 0 spammer "
                    "0 0 9 3 1"));
    EXPECT_INT(res.count, 2);
    EXPECT_INT((int)list[0].id, 8);
    EXPECT_INT(list[0].bbs_undo, 1);
    EXPECT_INT((int)list[0].mod_person_id, 7);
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

    // Words that would break the command line.
    req.bbs_other_person = "a b";
    EXPECT_INT(bof_get_modlog(&sys, &req, &res), BOF_ERR_INVALID_BODY_FIELD);
    req.bbs_other_person = NULL;
    reply("GET_MODLOG", "ERR couldnt_find_community nowhere");
    EXPECT_INT(bof_get_modlog(&sys, &req, &res),
               BOF_ERR_COULDNT_FIND_COMMUNITY);
    req.limit = 0;
    EXPECT_INT(bof_get_modlog(&sys, &req, &res), BOF_ERR_INVALID_BODY_FIELD);
}

// Reports are nest.svc's (CREATE_*_REPORT, LIST_REPORTS, RESOLVE_*).
static void
test_reports_in_nest(void)
{
    fileheader_t fh = make_post("M.590.A.AAA");
    bof_post_ref_t post = {
        .community = BOARD, .bbs_dir = DIRPATH, .bbs_header = &fh,
    };
    bof_report_t r, list[4];

    reply("CREATE_POST_REPORT",
          "OK\n1\t9\t1700000000\t0\t0\t0\t1\t20\t30\talice\t\t" BOARD
          "\tM.590.A.AAA\thello\t\tspam");
    bof_create_report_t req = {
        .post = post, .reason = "spam", .violates_instance_rules = 1,
    };
    reply("FETCH_POST_FILE", "OK 1700000500 5\nhello");
    forget();
    EXPECT_OK(bof_create_report(&alice, &req, &r));
    // The version is nest.svc's (the time the content changed).
    EXPECT(received("CREATE_POST_REPORT " BOARD " M.590.A.AAA alice 9223372036854775850 1 0 "
                    "1700000500 "));
    EXPECT_INT(r.id, 9);
    EXPECT_INT(r.type, BOF_REPORT_POST);
    EXPECT_INT(r.violates_instance_rules, 1);
    EXPECT_INT((int)r.bbs_size, 20);
    EXPECT_STR(r.bbs_post_file, "M.590.A.AAA");
    EXPECT_STR(r.reason, "spam");

    req.bbs_floor = 3;
    req.bbs_comment_text = "rude";
    reply("CREATE_COMMENT_REPORT", "ERR bbs_already_reported");
    forget();
    EXPECT_INT(bof_create_report(&alice, &req, NULL),
               BOF_ERR_BBS_ALREADY_REPORTED);
    EXPECT(received("CREATE_COMMENT_REPORT " BOARD " M.590.A.AAA 3 alice 9223372036854775850 "));
    reply("CREATE_COMMENT_REPORT", "ERR rate_limit_error");
    EXPECT_INT(bof_create_report(&alice, &req, NULL), BOF_ERR_RATE_LIMITED);

    reply("LIST_REPORTS",
          "OK 2 1\n"
          "2\t4\t1700000100\t0\t0\t3\t0\t20\t30\talice\t\t" BOARD
          "\tM.590.A.AAA\thello\trude\tbad\n"
          "1\t9\t1700000000\t1\t1\t0\t1\t20\t30\talice\tboss\t" BOARD
          "\tM.590.A.AAA\thello\t\tspam\t2\t3\tl2\\nl\\\\3");
    bof_list_reports_t lr = { .community = BOARD, .limit = 4 };
    bof_list_reports_response_t lres = { .reports = list };
    forget();
    EXPECT_OK(bof_list_reports(&alice, &lr, &lres));
    EXPECT(received("LIST_REPORTS " BOARD " 0 0 4"));
    EXPECT_INT(lres.count, 2);
    EXPECT_INT(lres.bbs_unresolved, 1);
    EXPECT_INT(list[0].type, BOF_REPORT_COMMENT);
    EXPECT_INT(list[0].bbs_floor, 3);
    EXPECT_STR(list[0].original_comment_text, "rude");
    EXPECT_STR(list[1].resolver, "boss");
    // The lines marked, one field escaped.
    EXPECT_INT(list[1].bbs_line_from, 2);
    EXPECT_INT(list[1].bbs_line_to, 3);
    EXPECT_STR(list[1].original_post_body, "l2\nl\\3");
    lr.community = NULL;
    lr.limit = 1;
    forget();
    EXPECT_OK(bof_list_reports(&alice, &lr, &lres));
    EXPECT(received("LIST_REPORTS - 0 0 1"));
    EXPECT_INT(lres.count, 1);

    reply("RESOLVE_COMMENT_REPORT",
          "OK\n2\t4\t1700000100\t1700000200\t1\t3\t0\t20\t30\talice\tboss\t"
          BOARD "\tM.590.A.AAA\thello\trude\tbad");
    bof_actor_t mod = { .name = "boss" };
    bof_resolve_report_t rr = {
        .community = BOARD, .type = BOF_REPORT_COMMENT, .report_id = 4,
        .resolved = 1,
    };
    forget();
    EXPECT_OK(bof_resolve_report(&mod, &rr, &r));
    EXPECT(received("RESOLVE_COMMENT_REPORT " BOARD " 4 1 boss"));
    EXPECT_INT(r.resolved, 1);
    reply("RESOLVE_COMMENT_REPORT", "ERR couldnt_resolve_report");
    EXPECT_INT(bof_resolve_report(&mod, &rr, NULL),
               BOF_ERR_COULDNT_RESOLVE_REPORT);
    rr.type = 0;
    EXPECT_INT(bof_resolve_report(&mod, &rr, NULL),
               BOF_ERR_INVALID_BODY_FIELD);

    reply("BBS_RESOLVE_ITEM_REPORTS", "OK 3");
    bof_bbs_resolve_item_reports_t ir = {
        .community = BOARD, .bbs_post_file = "M.590.A.AAA", .resolved = 1,
    };
    int n = 0;
    forget();
    EXPECT_OK(bof_bbs_resolve_item_reports(&mod, &ir, &n));
    EXPECT(received("BBS_RESOLVE_ITEM_REPORTS " BOARD " M.590.A.AAA 0 1 boss"));
    EXPECT_INT(n, 3);

    // Hiding (locking) the post resolves its reports.
    fileheader_t updated;
    bof_post_response_t res = { .bbs_header = &updated };
    reply("HIDE_POST_FILE", "OK");
    reply("RENDER_FILE", "OK");
    bof_bbs_hide_post_t lk = {
        .post = { .community = BOARD, .bbs_dir = DIRPATH,
                  .bbs_index = find_record("M.590.A.AAA", NULL),
                  .bbs_header = &fh },
        .hidden = 1,
    };
    forget();
    EXPECT_OK(bof_bbs_hide_post(&mod, &lk, &res));
    // The moderator is the editor of the revision nest.svc keeps.
    EXPECT(received("HIDE_POST_FILE " BOARD " M.590.A.AAA 1 boss "));
    EXPECT(updated.filemode & FILE_HIDE);
    EXPECT(received("BBS_RESOLVE_ITEM_REPORTS " BOARD " M.590.A.AAA 0 1 boss"));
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
    bof_edit_community_t ed = { .bbs_board_id = 1, .bbs_header = &bh };
    bof_create_community_t cr = { .bbs_header = &bh };
    bof_create_community_response_t crres;
    strlcpy(bh.brdname, BOARD, sizeof(bh.brdname));
    // A board cache, as the BBS keeps it in shared memory.
    SHM = calloc(1, sizeof(SHM_t));
    bcache = SHM->bcache;
    forget();
    reply("EDIT_COMMUNITY", "OK 5");
    EXPECT_OK(bof_create_community(&alice, &cr, &crres));
    EXPECT_INT(crres.bbs_board_id, 1);
    EXPECT(received("EDIT_COMMUNITY 1"));
    forget();
    reply("EDIT_COMMUNITY", "ERR down");
    strlcpy(bh.desc, "edited", sizeof(bh.desc));
    EXPECT_OK(bof_edit_community(&alice, &ed));
    EXPECT(received("EDIT_COMMUNITY 1"));
    EXPECT_STR(getbcache(1)->desc, "edited");
    free(SHM);
    SHM = NULL;

    mkdir("boards/O", 0755);
    mkdir("boards/O/Old", 0755);
    mkdir("boards/N", 0755);
    mkdir("boards/G", 0755);
    mkdir("boards/G/Gone", 0755);
    mkdir("tmp", 0755);

    // nest.svc first: if it cannot, nothing is renamed.
    forget();
    reply("RENAME_COMMUNITY", "ERR community name already in use");
    EXPECT_INT(bof_bbs_rename_community(&alice, &rn),
               BOF_ERR_COULDNT_UPDATE_COMMUNITY);
    EXPECT(dir_exists("boards/O/Old"));
    reply("RENAME_COMMUNITY", "OK 7");
    EXPECT_OK(bof_bbs_rename_community(&alice, &rn));
    EXPECT(received("RENAME_COMMUNITY Old New"));
    EXPECT(dir_exists("boards/N/New") && !dir_exists("boards/O/Old"));
    // The directories cannot be renamed: the community is put back.
    forget();
    mkdir("boards/O/Old", 0755);
    EXPECT_INT(bof_bbs_rename_community(&alice, &rn),
               BOF_ERR_COULDNT_UPDATE_COMMUNITY);
    EXPECT(received("RENAME_COMMUNITY New Old"));

    // Removed by the site: nest.svc keeps the posts, the files go.
    forget();
    reply("REMOVE_COMMUNITY", "ERR down");
    EXPECT_INT(bof_remove_community(&alice, &rm, &rmres),
               BOF_ERR_COULDNT_UPDATE_COMMUNITY);
    EXPECT(dir_exists("boards/G/Gone"));
    reply("REMOVE_COMMUNITY", "OK 9");
    rm.reason = "closed";
    EXPECT_OK(bof_remove_community(&alice, &rm, &rmres));
    EXPECT(received("REMOVE_COMMUNITY Gone 9223372036854775850 closed"));
    EXPECT_INT(rmres.bbs_posts_kept, 1);
    EXPECT(!dir_exists("boards/G/Gone"));

    // Merged in nest.svc, then both boards made again from it.
    forget();
    reply("MERGE_COMMUNITY", "OK 3 1");
    reply("SYNC_DIR", "OK 0 0 0 0 0 0 0");
    EXPECT_OK(bof_bbs_merge_communities(&alice, &mg, &mgres));
    EXPECT_INT(mgres.moved, 3);
    EXPECT_INT(mgres.collisions, 1);
    EXPECT(received("SYNC_DIR " BOARD " 0 rebuild"));
    EXPECT(received("SYNC_DIR Old 0 rebuild"));

    forget();
    EXPECT_OK(bof_bbs_rebuild_community(&alice, &rb, &rbres));
    EXPECT_INT(rbres.in_background, 0);
    reply("SYNC_DIR", "ERR unknown community: Test");
    EXPECT_INT(bof_bbs_rebuild_community(&alice, &rb, &rbres),
               BOF_ERR_COULDNT_FIND_COMMUNITY);
    reply("SYNC_DIR", "ERR disk full");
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
    start_server();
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
    RUN(test_merged_revisions);
    RUN(test_reset_and_mask);
    RUN(test_system_owner_names);

    bof_community_reset();
    snprintf(cmd, sizeof(cmd), "rm -rf '%s'", dir);
    if (system(cmd) != 0)
        fprintf(stderr, "could not remove %s\n", dir);
    return bof_test_report();
}
