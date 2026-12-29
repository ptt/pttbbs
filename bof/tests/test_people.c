/*
 * Tests of the communities and persons of bof.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "bbs.h"
#include "bof_test.h"
#include "records.h"
#include "bof_storage.h"

// Accounts for bof (bof_accounts_set()), instead of the person SHM: at
// slots 1 to 8, found by person ID.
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

// A backend that only counts what it is asked to write.
static int writes;

static bof_error_t
count_edit_post(void *ctx GCC_UNUSED, const bof_actor_t *actor GCC_UNUSED,
                const bof_edit_post_t *req GCC_UNUSED,
                bof_post_response_t *out GCC_UNUSED)
{
    writes++;
    return BOF_OK;
}

static bof_error_t
count_hide_post(void *ctx GCC_UNUSED, const bof_actor_t *actor GCC_UNUSED,
                const bof_bbs_hide_post_t *req GCC_UNUSED,
                bof_post_response_t *out GCC_UNUSED)
{
    writes++;
    return BOF_OK;
}

// The record of the post as the backend keeps it: by "someone".
static bof_error_t
kept_find_post(void *ctx GCC_UNUSED, const bof_post_key_t *key,
               bof_found_post_t *out)
{
    memset(out->bbs_header, 0, sizeof(*out->bbs_header));
    strlcpy(out->bbs_header->bbs_post_file, key->bbs_post_file,
            sizeof(out->bbs_header->bbs_post_file));
    strlcpy(out->bbs_header->creator_name, "someone",
            sizeof(out->bbs_header->creator_name));
    setbfile(out->bbs_dir, key->community, FN_DIR);
    out->bbs_index = 1;
    return BOF_OK;
}

static const bof_community_ops_t counting_ops = {
    .name = "counting",
    .edit_post = count_edit_post,
    .hide_post = count_hide_post,
    .find_post = kept_find_post,
};

// A backend that keeps one vote, and takes any change of a board.
static bof_error_t
one_post_like(void *ctx GCC_UNUSED, const bof_list_post_likes_t *req GCC_UNUSED,
              bof_list_post_likes_response_t *out)
{
    memset(out->post_likes, 0, sizeof(*out->post_likes));
    strlcpy(out->post_likes[0].creator, "voter",
            sizeof(out->post_likes[0].creator));
    strlcpy(out->post_likes[0].bbs_from, "10.0.0.9",
            sizeof(out->post_likes[0].bbs_from));
    out->count = out->bbs_total = 1;
    return BOF_OK;
}

static bof_error_t
count_remove_community(void *ctx GCC_UNUSED, const bof_actor_t *actor GCC_UNUSED,
                       const bof_remove_community_t *req GCC_UNUSED,
                       bof_remove_community_response_t *out GCC_UNUSED)
{
    writes++;
    return BOF_OK;
}

static bof_error_t
count_rename_community(void *ctx GCC_UNUSED, const bof_actor_t *actor GCC_UNUSED,
                       const bof_bbs_rename_community_t *req GCC_UNUSED)
{
    writes++;
    return BOF_OK;
}

static const bof_community_ops_t board_ops = {
    .name = "boards",
    .find_post = kept_find_post,
    .list_post_likes = one_post_like,
    .remove_community = count_remove_community,
    .rename_community = count_rename_community,
};

int bof_test_failures;

// A board cache of two boards, as the BBS keeps it in shared memory.
static void
setup_boards(void)
{
    SHM = calloc(1, sizeof(SHM_t));
    if (!SHM) {
        perror("calloc");
        exit(1);
    }
    bcache = SHM->bcache;

    strlcpy(bcache[0].brdname, "Alpha", sizeof(bcache[0].brdname));
    strlcpy(bcache[0].desc, "the first", sizeof(bcache[0].desc));
    bcache[0].brdattr = BRD_OVER18;
    bcache[0].post_limit_logins = 3;
    bcache[0].moderators[1].unum = (int)(PERSON_TAG | 17);

    strlcpy(bcache[1].brdname, "Hidden", sizeof(bcache[1].brdname));
    bcache[1].brdattr = BRD_HIDE;

    SHM->Bnumber = 2;
    SHM->bsorted[0][0] = 0;
    SHM->bsorted[0][1] = 1;
}

static void
test_communities(void)
{
    bof_community_t c, list[4];

    EXPECT_OK(bof_get_community("alpha", &c));
    EXPECT_STR(c.name, "Alpha");
    EXPECT_STR(c.title, "the first");
    EXPECT_INT(c.nsfw, 1);
    EXPECT_INT(c.hidden, 0);
    EXPECT_INT(c.bbs_board_id, 1);
    EXPECT_INT(c.bbs_post_limit_logins, 3);
    EXPECT_INT(c.nmoderators, 1);
    EXPECT_INT(c.moderators[0], 17);
    // An old entry (a slot; converted at the upgrade) is nobody.
    bcache[0].moderators[1] = (user_t){ .unum = 5, .firstlogin = 1700000000 };
    EXPECT_OK(bof_get_community("alpha", &c));
    EXPECT_INT(c.nmoderators, 1);
    EXPECT_INT(c.moderators[0], 0);
    bcache[0].moderators[1] = (user_t){ .unum = (int)(PERSON_TAG | 17) };
    EXPECT_INT(c.id, 0);        // no IDs in the files
    EXPECT_INT(bof_get_community("Nothing", &c),
               BOF_ERR_COULDNT_FIND_COMMUNITY);

    // Public ones only, unless all are asked for; by pages.
    bof_list_communities_t req = { .limit = 4 };
    bof_list_communities_response_t res = { .communities = list };
    EXPECT_OK(bof_list_communities(&req, &res));
    EXPECT_INT(res.count, 1);
    EXPECT_STR(list[0].name, "Alpha");
    req.bbs_all = 1;
    EXPECT_OK(bof_list_communities(&req, &res));
    EXPECT_INT(res.count, 2);
    EXPECT_INT(list[1].hidden, 1);
    req.limit = 1;
    req.page = 2;
    EXPECT_OK(bof_list_communities(&req, &res));
    EXPECT_INT(res.count, 1);
    EXPECT_STR(list[0].name, "Hidden");
}

static void
test_persons(void)
{
    bof_person_t p;

    EXPECT_INT(bof_get_person("no such!", &p), BOF_ERR_INVALID_BODY_FIELD);
    EXPECT_INT(bof_get_person("nobody", &p), BOF_ERR_COULDNT_FIND_PERSON);
}

// Persons are named by ID, userid or account; deleted ones too.
static void
test_resolve_person(void)
{
    bof_person_t p;
    bof_person_ref_t ref = { .name = "Alice" };

    add_test_account(3, "alice", 1600000000, 42);
    EXPECT_OK(bof_bbs_resolve_person(&ref, &p));
    EXPECT_INT(p.id, 42);
    EXPECT(!strcmp(p.name, "alice") && !p.deleted);
    EXPECT(p.bbs_local_user == ((uint64_t)1600000000 << 32 | 42));
    ref = (bof_person_ref_t){ .bbs_local_user = p.bbs_local_user };
    EXPECT_OK(bof_bbs_resolve_person(&ref, &p));
    EXPECT(!strcmp(p.name, "alice"));
    EXPECT_INT(bof_bbs_person_id(p.bbs_local_user), 42);

    // All that is given must be the same person.
    ref = (bof_person_ref_t){ .name = "alice", .id = 7 };
    EXPECT_INT(bof_bbs_resolve_person(&ref, &p), BOF_ERR_INVALID_BODY_FIELD);
    ref = (bof_person_ref_t){ .name = "alice",
                              .bbs_local_user = (uint64_t)1600000000 << 32 | 4 };
    EXPECT_INT(bof_bbs_resolve_person(&ref, &p), BOF_ERR_INVALID_BODY_FIELD);
    ref = (bof_person_ref_t){ 0 };
    EXPECT_INT(bof_bbs_resolve_person(&ref, &p), BOF_ERR_INVALID_BODY_FIELD);
    ref = (bof_person_ref_t){ .name = "nobody" };
    EXPECT_INT(bof_bbs_resolve_person(&ref, &p), BOF_ERR_COULDNT_FIND_PERSON);

    // An account gone: deleted, known by the name given (person.svc would
    // tell it).
    ref = (bof_person_ref_t){ .name = "gone",
                              .bbs_local_user = (uint64_t)1500000000 << 32 | 3 };
    EXPECT_OK(bof_bbs_resolve_person(&ref, &p));
    EXPECT(p.deleted && !strcmp(p.name, "gone") && p.id == 3);
    EXPECT_INT(bof_bbs_person_id(ref.bbs_local_user), 3);
    // A person ID of an account; one gone needs person.svc, not there.
    ref = (bof_person_ref_t){ .id = 42 };
    EXPECT_OK(bof_bbs_resolve_person(&ref, &p));
    EXPECT(!strcmp(p.name, "alice") && !p.deleted);
    ref = (bof_person_ref_t){ .id = 43 };
    EXPECT(bof_bbs_resolve_person(&ref, &p) != BOF_OK);

}

// A person with the permissions given; its ID goes by firstlogin (17 for
// 1700000000).
static bof_person_t
person(const char *name, uint32_t perms, uint32_t firstlogin)
{
    bof_person_t p = { 0 };
    p.id = (bof_person_id_t)(firstlogin / 100000000);
    strlcpy(p.name, name, sizeof(p.name));
    p.bbs_perms = perms;
    p.bbs_local_user = bof_bbs_local_user(p.id, firstlogin);
    p.bbs_numlogindays = 100;
    return p;
}

static void
test_rules(void)
{
    bof_community_t alpha, hidden;
    bof_bbs_rule_t rule;
    bof_post_t post;
    bof_person_t mod = person("mod", PERM_BASIC | PERM_ACCEPTED | PERM_POST,
                              1700000000);
    bof_person_t other = person("other", PERM_BASIC | PERM_ACCEPTED |
                                PERM_POST, 1600000000);
    bof_person_t guest = person("guest", PERM_BASIC, 1600000000);

    bof_get_community("Alpha", &alpha);
    bof_get_community("Hidden", &hidden);

    // Moderators: the same account.
    EXPECT_INT(bof_bbs_is_moderator(&mod, &alpha), 1);
    EXPECT_INT(bof_bbs_is_moderator(&other, &alpha), 0);
    EXPECT_INT(bof_bbs_is_moderator(NULL, &alpha), 0);
    // The same by the place in the board cache.
    EXPECT_INT(bof_bbs_is_moderator_at(&mod, 1), 1);
    EXPECT_INT(bof_bbs_is_moderator_at(&other, 1), 0);
    EXPECT_INT(bof_bbs_is_moderator_at(&mod, 2), 0);
    EXPECT_INT(bof_bbs_is_moderator_at(&mod, 0), 0);
    EXPECT_INT(bof_bbs_is_moderator_at(&mod, MAX_BOARD + 1), 0);
    EXPECT_INT(bof_bbs_is_moderator_at(NULL, 1), 0);
    EXPECT_INT(bof_bbs_is_moderator_at(&guest, 1), 0);
    // Known by its account alone (no person ID filled in), as mbbsd's was.
    bof_person_t mod_by_account = mod;
    mod_by_account.id = 0;
    EXPECT_INT(bof_bbs_is_moderator(&mod_by_account, &alpha), 1);
    EXPECT_INT(bof_bbs_is_moderator_at(&mod_by_account, 1), 1);

    // Reading: adults only; a hidden board that hides posting too.
    EXPECT_INT(bof_bbs_can_read(&other, &alpha, &rule),
               BOF_ERR_BBS_NOT_ALLOWED);
    EXPECT_INT(rule, BOF_BBS_RULE_ADULTS_ONLY);
    other.show_nsfw = 1;
    EXPECT_OK(bof_bbs_can_read(&other, &alpha, &rule));
    EXPECT_OK(bof_bbs_can_read(&mod, &alpha, NULL));
    EXPECT_INT(rule, BOF_BBS_RULE_NONE);
    // A hidden board that does not hide its posts: read, but told.
    EXPECT_OK(bof_bbs_can_read(&other, &hidden, &rule));
    EXPECT_INT(rule, BOF_BBS_RULE_HIDDEN);
    // The same by its place in the board cache, without the ID.
    bof_community_t at;
    EXPECT_OK(bof_bbs_get_community_at(2, &at));
    EXPECT_STR(at.name, "Hidden");
    EXPECT_INT(at.bbs_board_id, 2);
    EXPECT(at.id == 0);
    EXPECT_INT(bof_bbs_get_community_at(0, &at),
               BOF_ERR_COULDNT_FIND_COMMUNITY);
    EXPECT_INT(bof_bbs_get_community_at(MAX_BOARD + 1, &at),
               BOF_ERR_COULDNT_FIND_COMMUNITY);
    // The rules by the place, as the lists check every board.
    EXPECT_OK(bof_bbs_can_read_at(&other, 2, &rule));
    EXPECT_INT(rule, BOF_BBS_RULE_HIDDEN);
    EXPECT_OK(bof_bbs_can_read_at(&other, 1, &rule));
    EXPECT_INT(rule, BOF_BBS_RULE_NONE);
    EXPECT_INT(bof_bbs_can_read_at(&other, 0, &rule),
               BOF_ERR_COULDNT_FIND_COMMUNITY);
    EXPECT_INT(rule, BOF_BBS_RULE_NO_COMMUNITY);
    bcache[1].brdattr |= BRD_POSTMASK;
    bof_get_community("Hidden", &hidden);
    EXPECT_INT(bof_bbs_can_read(&other, &hidden, &rule),
               BOF_ERR_COULDNT_FIND_COMMUNITY);
    EXPECT_INT(rule, BOF_BBS_RULE_HIDDEN);
    EXPECT_INT(bof_bbs_can_read_at(&other, 2, &rule),
               BOF_ERR_COULDNT_FIND_COMMUNITY);

    // Posting: verified accounts; the limits of the board, which its
    // moderators pass.
    EXPECT_INT(bof_bbs_can_post(&guest, &alpha, &rule),
               BOF_ERR_BBS_NOT_ALLOWED);
    EXPECT_INT(rule, BOF_BBS_RULE_NOT_VERIFIED);
    EXPECT_OK(bof_bbs_can_post(&other, &alpha, &rule));
    other.bbs_numlogindays = 20;
    EXPECT_INT(bof_bbs_can_post(&other, &alpha, &rule),
               BOF_ERR_BBS_NOT_ALLOWED);
    EXPECT_INT(rule, BOF_BBS_RULE_TOO_FEW_LOGINS);
    mod.bbs_numlogindays = 20;
    EXPECT_OK(bof_bbs_can_post(&mod, &alpha, &rule));
    other.bbs_numlogindays = 100;

    // Commenting: not on locked, closed or deleted posts.
    memset(&post, 0, sizeof(post));
    strlcpy(post.bbs_post_file, "M.1700000000.A.000", sizeof(post.bbs_post_file));
    strlcpy(post.creator_name, "someone", sizeof(post.creator_name));
    EXPECT_OK(bof_bbs_can_comment(&other, &alpha, &post, &rule));
    post.bbs_modes = FILE_HIDE;
    EXPECT_INT(bof_bbs_can_comment(&other, &alpha, &post, &rule),
               BOF_ERR_LOCKED);
    post.bbs_modes = FILE_MARKED | FILE_SOLVED;
    EXPECT_INT(bof_bbs_can_comment(&other, &alpha, &post, &rule),
               BOF_ERR_BBS_NOT_ALLOWED);
    EXPECT_INT(rule, BOF_BBS_RULE_NO_COMMENTS);
    post.bbs_modes = 0;
    // A board closed to comments: still open to its moderators.
    alpha.bbs_attr |= BRD_NO_COMMENTS;
    EXPECT_INT(bof_bbs_can_comment(&other, &alpha, &post, &rule),
               BOF_ERR_BBS_NOT_ALLOWED);
    EXPECT_INT(rule, BOF_BBS_RULE_NO_COMMENTS);
    EXPECT_OK(bof_bbs_can_comment(&mod, &alpha, &post, &rule));
    alpha.bbs_attr &= ~BRD_NO_COMMENTS;
    strlcpy(post.creator_name, "-", sizeof(post.creator_name));
    EXPECT_INT(bof_bbs_can_comment(&other, &alpha, &post, &rule),
               BOF_ERR_COULDNT_FIND_POST);
    strlcpy(post.creator_name, "someone", sizeof(post.creator_name));

    // The API checks an actor with a person, before any backend.
    bof_community_reset();
    bof_community_set(&counting_ops, NULL);
    writes = 0;
    bof_actor_t me = { .name = "other", .bbs_person = &other };
    bof_bbs_hide_post_t hide = {
        .post = { .community = "Alpha", .bbs_header = &post }, .hidden = 1,
    };
    EXPECT_INT(bof_bbs_hide_post(&me, &hide, NULL), BOF_ERR_NOT_A_MODERATOR);
    bof_edit_post_t edit = { .post = hide.post, .name = "new title" };
    EXPECT_INT(bof_edit_post(&me, &edit, NULL),
               BOF_ERR_NO_POST_EDIT_ALLOWED);
    // A record made up by the caller does not count: the backend's does.
    bof_post_t forged = post;
    strlcpy(forged.creator_name, "other", sizeof(forged.creator_name));
    edit.post.bbs_header = &forged;
    EXPECT_INT(bof_edit_post(&me, &edit, NULL),
               BOF_ERR_NO_POST_EDIT_ALLOWED);
    // Nor a list other than the board's, nor names out of it.
    edit.post.bbs_dir = "home/s/someone/.DIR";
    EXPECT_INT(bof_edit_post(&me, &edit, NULL), BOF_ERR_NO_POST_EDIT_ALLOWED);
    me.bbs_person = NULL;
    EXPECT_INT(bof_edit_post(&me, &edit, NULL), BOF_ERR_INVALID_BODY_FIELD);
    edit.post.bbs_dir = "boards/A/Alpha/.DIR";
    strlcpy(forged.bbs_post_file, ".DIR", sizeof(forged.bbs_post_file));
    EXPECT_INT(bof_edit_post(&me, &edit, NULL), BOF_ERR_INVALID_BODY_FIELD);
    me.bbs_person = &other;
    EXPECT_INT(bof_edit_post(&me, &edit, NULL), BOF_ERR_INVALID_BODY_FIELD);
    EXPECT(!bof_bbs_valid_post_file("../x"));
    EXPECT(!bof_bbs_valid_post_file(".DIR"));
    EXPECT(bof_bbs_valid_post_file("M.1700000000.A.000"));
    bof_create_post_t create = { .community = "Alpha", .bbs_header = &post };
    me.bbs_person = &guest;
    EXPECT_INT(bof_create_post(&me, &create, NULL), BOF_ERR_BBS_NOT_ALLOWED);
    create.community = "Nothing";
    EXPECT_INT(bof_create_post(&me, &create, NULL),
               BOF_ERR_COULDNT_FIND_COMMUNITY);
    // Reports: of the board for its moderators, of the site for admins
    // and the police.
    bof_report_t reps[2];
    bof_list_reports_t lr = { .community = "Alpha", .limit = 2 };
    bof_list_reports_response_t lres = { .reports = reps };
    me.bbs_person = &other;
    EXPECT_INT(bof_list_reports(&me, &lr, &lres), BOF_ERR_NOT_A_MODERATOR);
    lr.community = NULL;
    EXPECT_INT(bof_list_reports(&me, &lr, &lres), BOF_ERR_NOT_AN_ADMIN);
    bof_person_t police = other;
    police.bbs_perms |= PERM_POLICE;
    me.bbs_person = &police;
    EXPECT(bof_list_reports(&me, &lr, &lres) != BOF_ERR_NOT_AN_ADMIN);
    me.bbs_person = &guest;

    // None of them got to the backend; only admins and the police hide,
    // while the moderator shows.
    EXPECT_INT(writes, 0);
    me.bbs_person = &mod;
    EXPECT_INT(bof_bbs_hide_post(&me, &hide, NULL), BOF_ERR_NOT_AN_ADMIN);
    hide.hidden = 0;
    EXPECT_OK(bof_bbs_hide_post(&me, &hide, NULL));
    EXPECT_INT(writes, 1);
    bof_community_reset();
}

// Groups: Top (bid 3, right under the root), Sub in it (bid 4), and the
// board Leaf in Sub (bid 5), without moderators of its own.
static void
test_group_roles(void)
{
    bof_community_t leaf;
    bof_person_t lead = person("lead", PERM_BASIC | PERM_ACCEPTED, 1700000000);
    bof_person_t op = person("op", PERM_BASIC | PERM_ACCEPTED, 1600000000);
    bof_person_t admin = person("admin", PERM_BASIC | PERM_ACCEPTED |
                                PERM_BOARDS, 1500000000);

    op.bbs_local_user = (uint64_t)1600000000 << 32 | 6;
    admin.bbs_local_user = (uint64_t)1500000000 << 32 | 7;
    strlcpy(bcache[2].brdname, "Top", sizeof(bcache[2].brdname));
    bcache[2].brdattr = BRD_GROUPBOARD;
    bcache[2].gid = 1;
    bcache[2].moderators[0].unum = (int)(PERSON_TAG | 17);
    strlcpy(bcache[3].brdname, "Sub", sizeof(bcache[3].brdname));
    bcache[3].brdattr = BRD_GROUPBOARD;
    bcache[3].gid = 3;
    bcache[3].moderators[0].unum = (int)(PERSON_TAG | 16);
    strlcpy(bcache[4].brdname, "Leaf", sizeof(bcache[4].brdname));
    bcache[4].gid = 4;
    EXPECT_OK(bof_bbs_get_community_at(5, &leaf));

    // The lead of Top leads and operates; the operator of Sub operates.
    EXPECT_INT(bof_bbs_group_roles(&lead, &leaf),
               BOF_BBS_GROUP_OP | BOF_BBS_GROUP_LEAD);
    EXPECT_INT(bof_bbs_group_roles(&op, &leaf), BOF_BBS_GROUP_OP);
    EXPECT_INT(bof_bbs_group_roles(&admin, &leaf), 0);
    EXPECT_INT(bof_bbs_is_moderator(&op, &leaf), 0);
    // So they moderate Leaf while it has no moderators; board admins always.
    EXPECT_INT(bof_bbs_may_moderate(&op, &leaf), 1);
    EXPECT_INT(bof_bbs_may_moderate(&lead, &leaf), 1);
    EXPECT_INT(bof_bbs_may_moderate(&admin, &leaf), 1);
    bcache[4].moderators[0].unum = (int)(PERSON_TAG | 8);
    EXPECT_OK(bof_bbs_get_community_at(5, &leaf));
    EXPECT_INT(bof_bbs_may_moderate(&op, &leaf), 0);
    EXPECT_INT(bof_bbs_may_moderate(&admin, &leaf), 1);
    // Not for those who may not be moderators.
    bcache[4].moderators[0].unum = 0;
    EXPECT_OK(bof_bbs_get_community_at(5, &leaf));
    op.bbs_perms |= PERM_NOCITIZEN;
    EXPECT_INT(bof_bbs_group_roles(&op, &leaf), 0);
    EXPECT_INT(bof_bbs_may_moderate(&op, &leaf), 0);
    // A group that does not list its boards ends the chain.
    bcache[3].brdattr |= BRD_TOP;
    EXPECT_INT(bof_bbs_group_roles(&lead, &leaf), 0);
}

// Muting (muted/b_<board> in the home of the person): an expired one is no
// longer in effect, and is removed.
static void
test_muted(void)
{
    char dir[] = "/tmp/bof_test_XXXXXX", cwd[PATHLEN], path[PATHLEN];
    char cmd[PATHLEN * 2];
    bof_community_t alpha;
    bof_person_t p = person("muter", PERM_BASIC | PERM_ACCEPTED | PERM_POST,
                            1600000000);
    FILE *fp;

    if (!getcwd(cwd, sizeof(cwd)) || !mkdtemp(dir) || chdir(dir) != 0) {
        EXPECT(!"setup");
        return;
    }
    bof_get_community("Alpha", &alpha);
    mkdir("home", 0755);
    mkdir("home/m", 0755);
    mkdir("home/m/muter", 0755);
    mkdir("home/m/muter/" FN_MUTED, 0755);
    snprintf(path, sizeof(path), "home/m/muter/" FN_MUTED "/b_Alpha");
    EXPECT_INT(bof_bbs_muted_until(&p, &alpha), 0);

    // Until a time to come: muted, and kept.
    if ((fp = fopen(path, "w"))) {
        fprintf(fp, "%u\nspam\n", (unsigned)time4(NULL) + 3600);
        fclose(fp);
    }
    EXPECT(bof_bbs_muted_until(&p, &alpha) > 0);
    EXPECT(access(path, F_OK) == 0);

    // Expired: not muted, and the file goes.
    if ((fp = fopen(path, "w"))) {
        fprintf(fp, "%u\nspam\n", (unsigned)time4(NULL) - 3600);
        fclose(fp);
    }
    EXPECT_INT(bof_bbs_muted_until(&p, &alpha), 0);
    EXPECT(access(path, F_OK) != 0);

    // Banned and lifted through bof: the files backend writes the file,
    // and its folder.
    add_test_account(5, "muter", 1600000000, 77);
    rmdir("home/m/muter/" FN_MUTED);
    bof_community_reset();
    bof_community_set(&bof_community_files, NULL);
    bof_actor_t mod = { .name = "boss" };
    bof_ban_from_community_t ban = {
        .community = "Alpha", .person = { .name = "muter" }, .ban = 1,
        .expires = time4(NULL) + 600, .reason = "ad\nmore",
    };
    EXPECT_INT(bof_ban_from_community(&mod, &ban), BOF_OK);
    EXPECT(bof_bbs_muted_until(&p, &alpha) > 0);
    ban.ban = 0;
    EXPECT_INT(bof_ban_from_community(&mod, &ban), BOF_OK);
    EXPECT_INT(bof_bbs_muted_until(&p, &alpha), 0);
    // After 2038 and past 2106 (64-bit timestamps).
    ban.ban = 1;
    ban.expires = 4000000000LL;
    EXPECT_INT(bof_ban_from_community(&mod, &ban), BOF_OK);
    EXPECT(bof_bbs_muted_until(&p, &alpha) == 4000000000LL);
    ban.expires = 5000000000LL;
    EXPECT_INT(bof_ban_from_community(&mod, &ban), BOF_OK);
    EXPECT(bof_bbs_muted_until(&p, &alpha) == 5000000000LL);
    ban.expires = 0;
    EXPECT_INT(bof_ban_from_community(&mod, &ban), BOF_ERR_INVALID_BODY_FIELD);
    ban.ban = 0;
    EXPECT_INT(bof_ban_from_community(&mod, &ban), BOF_OK);
    ban.person = (bof_person_ref_t){ .name = "../x" };
    EXPECT_INT(bof_ban_from_community(&mod, &ban), BOF_ERR_INVALID_BODY_FIELD);
    ban.person = (bof_person_ref_t){ .name = "muter" };
    ban.ban = 1;
    ban.expires = 0;
    EXPECT_INT(bof_ban_from_community(&mod, &ban), BOF_ERR_INVALID_BODY_FIELD);
    bof_community_reset();

    if (chdir(cwd) != 0)
        EXPECT(!"chdir back");
    snprintf(cmd, sizeof(cmd), "rm -rf '%s'", dir);
    if (system(cmd) != 0)
        fprintf(stderr, "could not remove %s\n", dir);
}

// Changing boards is for admins, group leads (removing) and group
// operators (renaming); where votes came from, for admins. Uses the groups
// of test_group_roles().
static void
test_admins_and_privacy(void)
{
    bof_person_t user = person("user", PERM_BASIC | PERM_ACCEPTED, 1600000000);
    bof_person_t lead = person("lead", PERM_BASIC | PERM_ACCEPTED, 1700000000);
    bof_person_t op = person("op", PERM_BASIC | PERM_ACCEPTED, 1600000000);
    bof_person_t sysop = person("sysop", PERM_BASIC | PERM_SYSOP, 1500000000);
    bof_actor_t me = { .name = "user", .bbs_person = &user };
    bof_remove_community_t rm = { .community = "Leaf", .removed = 1 };
    bof_bbs_rename_community_t rn = { .community = "Leaf", .new_name = "Leaf2" };
    bof_post_t post;
    bof_post_like_t like;
    bof_list_post_likes_t lr = { .limit = 1 };
    bof_list_post_likes_response_t lres = { .post_likes = &like };

    op.bbs_local_user = (uint64_t)1600000000 << 32 | 6;
    user.id = 99;       // not op, made at the same time
    sysop.admin = 1;
    bcache[3].brdattr = BRD_GROUPBOARD;
    bcache[4].moderators[0].unum = 0;
    // Found by name too: in the order of names.
    SHM->Bnumber = 5;
    SHM->bsorted[0][2] = 4;     // Leaf
    SHM->bsorted[0][3] = 3;     // Sub
    SHM->bsorted[0][4] = 2;     // Top
    bof_community_reset();
    bof_community_set(&board_ops, NULL);
    writes = 0;

    EXPECT_INT(bof_remove_community(&me, &rm, NULL), BOF_ERR_NOT_AN_ADMIN);
    EXPECT_INT(bof_bbs_rename_community(&me, &rn), BOF_ERR_NOT_AN_ADMIN);
    me.bbs_person = &op;
    EXPECT_INT(bof_remove_community(&me, &rm, NULL), BOF_ERR_NOT_AN_ADMIN);
    EXPECT_OK(bof_bbs_rename_community(&me, &rn));
    me.bbs_person = &lead;
    EXPECT_OK(bof_remove_community(&me, &rm, NULL));
    EXPECT_INT(writes, 2);

    memset(&post, 0, sizeof(post));
    strlcpy(post.bbs_post_file, "M.1700000000.A.000", sizeof(post.bbs_post_file));
    lr.post.community = "Leaf";
    lr.post.bbs_header = &post;
    me.bbs_person = &user;
    EXPECT_OK(bof_list_post_likes(&me, &lr, &lres));
    EXPECT_STR(like.creator, "voter");
    EXPECT_STR(like.bbs_from, "");
    me.bbs_person = &sysop;
    EXPECT_OK(bof_list_post_likes(&me, &lr, &lres));
    EXPECT_STR(like.bbs_from, "10.0.0.9");
    bof_community_reset();
}

// A backend of the accounts that keeps what it was asked.
static int acct_unum;
static uint32_t acct_set, acct_clear;
static char acct_name[32];

static bof_error_t
acct_set_perms(void *ctx, const bof_person_t *p, uint32_t set, uint32_t clear,
               const char *reason, uint32_t *after)
{
    (void)ctx; (void)reason;
    acct_unum = (int)(uint32_t)p->bbs_local_user, acct_set = set, acct_clear = clear;
    if (after)
        *after = (PERM_BASIC | set) & ~clear;
    return BOF_OK;
}

static bof_error_t
acct_save_settings(void *ctx, const bof_person_t *p,
                   const bof_bbs_save_settings_t *req)
{
    (void)ctx;
    acct_unum = (int)(uint32_t)p->bbs_local_user;
    strlcpy(acct_name, req->display_name ? req->display_name : "", sizeof(acct_name));
    return BOF_OK;
}

static const bof_person_ops_t acct_ops = {
    .name = "test", .set_perms = acct_set_perms,
    .save_settings = acct_save_settings,
};

static void
test_account_changes(void)
{
    uint32_t after = 0;
    add_test_account(3, "changer", 1600000000, 33);
    bof_person_set(&acct_ops, NULL);

    bof_bbs_set_perms_t req = { .person.name = "changer", .set = PERM_POST };
    EXPECT_OK(bof_bbs_set_perms(NULL, &req, &after));
    EXPECT_INT(acct_unum, 33);
    EXPECT_INT(after, PERM_BASIC | PERM_POST);

    // By the account; not with another firstlogin.
    req.person = (bof_person_ref_t){
        .bbs_local_user = bof_bbs_local_user(33, 1600000000) };
    EXPECT_OK(bof_bbs_set_perms(NULL, &req, NULL));
    req.person.bbs_local_user = bof_bbs_local_user(33, 1500000000);
    EXPECT(bof_bbs_set_perms(NULL, &req, NULL) == BOF_ERR_COULDNT_FIND_PERSON);
    req.person = (bof_person_ref_t){ .name = "nobody" };
    EXPECT(bof_bbs_set_perms(NULL, &req, NULL) == BOF_ERR_COULDNT_FIND_PERSON);

    bof_bbs_save_settings_t st = { .person.name = "changer",
        .set = BOF_BBS_ST_DISPLAY_NAME, .display_name = "nick" };
    EXPECT_OK(bof_bbs_save_settings(NULL, &st));
    EXPECT_STR(acct_name, "nick");
    // With a person, bof checks the actor.
    bof_person_t self = { .bbs_local_user = bof_bbs_local_user(33, 1600000000),
                          .bbs_perms = PERM_BASIC };
    bof_person_t staff = { .bbs_perms = PERM_BASIC | PERM_ACCOUNTS };
    bof_person_t sysop = { .admin = 1, .bbs_perms = PERM_SYSOP };
    bof_actor_t me = { .bbs_person = &self, .bbs_local_user = self.bbs_local_user };
    bof_actor_t acct = { .bbs_person = &staff }, root = { .bbs_person = &sysop };
    EXPECT(bof_bbs_save_settings(&me, &st) == BOF_OK);
    req.person = (bof_person_ref_t){ .name = "changer" };
    EXPECT(bof_bbs_set_perms(&me, &req, NULL) == BOF_ERR_NOT_AN_ADMIN);
    EXPECT_OK(bof_bbs_set_perms(&acct, &req, NULL));
    req.set = PERM_SYSOP;
    EXPECT(bof_bbs_set_perms(&acct, &req, NULL) == BOF_ERR_NOT_AN_ADMIN);
    EXPECT_OK(bof_bbs_set_perms(&root, &req, NULL));
    st.exmailbox = 5;
    EXPECT(bof_bbs_save_settings(&me, &st) == BOF_ERR_NOT_AN_ADMIN);
    st.exmailbox = 0;
    add_test_account(4, "other", 1600000001, 44);
    bof_bbs_save_settings_t other = { .person.name = "other",
        .set = BOF_BBS_ST_DISPLAY_NAME, .display_name = "x" };
    EXPECT(bof_bbs_save_settings(&me, &other) == BOF_ERR_NOT_AN_ADMIN);
    bof_save_user_settings_t sus = { .display_name = "mine" };
    EXPECT_OK(bof_save_user_settings(&me, &sus));
    EXPECT_STR(acct_name, "mine");
    EXPECT_INT(acct_unum, 33);
    bof_add_admin_t aa = { .person.name = "changer", .added = 1 };
    EXPECT(bof_add_admin(&acct, &aa) == BOF_ERR_NOT_AN_ADMIN);
    EXPECT_OK(bof_add_admin(&root, &aa));
    bof_change_password_t cp = { .new_password = "a", .new_password_verify = "b",
                                 .old_password = "c" };
    EXPECT(bof_change_password(&me, &cp) == BOF_ERR_PASSWORDS_DONT_MATCH);

    // What the backend does not have.
    bof_person_ref_t ref = { .name = "changer" };
    EXPECT(bof_bbs_set_2fa(NULL, &ref, 1) == BOF_ERR_BBS_STORAGE_NOT_SUPPORTED);
    bof_person_set(NULL, NULL);
}

int
main(void)
{
    setup_boards();
    RUN(test_communities);
    RUN(test_persons);
    RUN(test_resolve_person);
    RUN(test_rules);
    RUN(test_muted);
    RUN(test_group_roles);
    RUN(test_admins_and_privacy);
    RUN(test_account_changes);
    free(SHM);
    return bof_test_report();
}
