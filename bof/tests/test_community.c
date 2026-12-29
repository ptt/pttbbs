/*
 * Tests of changing communities (boards) through bof, kept in the files
 * of a BBS: removing, renaming, merging and rebuilding boards.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "bbs.h"
#include "bof_test.h"
#include "records.h"
#include "bof_site.h"

void rdmk_set_socket(const char *path);  // bof_int.h

int bof_test_failures;

static void
make_board(const char *name)
{
    char path[PATHLEN];

    setbpath(path, name);
    mkdir(path, 0755);
    setapath(path, name);
    mkdir(path, 0755);
}

static void
make_post(const char *board, const char *filename, const char *content)
{
    fileheader_t fh;
    char path[PATHLEN];
    FILE *fp;

    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.filename, filename, sizeof(fh.filename));
    strlcpy(fh.owner, "alice", sizeof(fh.owner));
    strlcpy(fh.title, "hello", sizeof(fh.title));
    setbfile(path, board, filename);
    fp = fopen(path, "w");
    fprintf(fp, "%s\n", content);
    fclose(fp);
    setbfile(path, board, FN_DIR);
    append_record(path, &fh, sizeof(fh));
}

static int
board_exists(const char *name)
{
    char path[PATHLEN];

    setbpath(path, name);
    return dashd(path);
}

static const bof_actor_t sysop = { .name = "SYSOP" };

// The header of slot bid in .BRD.
static boardheader_t in_brd;

static const boardheader_t *
slot(int bid)
{
    memset(&in_brd, 0, sizeof(in_brd));
    get_record(FN_BOARD, &in_brd, sizeof(in_brd), bid);
    return &in_brd;
}

static void
test_board_headers(void)
{
    boardheader_t bh = { 0 };
    int made = 0;
    int at = 1;

    // A new board, after the last slot: in .BRD and the board cache.
    strlcpy(bh.brdname, "Alpha", sizeof(bh.brdname));
    strlcpy(bh.desc, "first", sizeof(bh.desc));
    bh.moderators[0].unum = (int)(PERSON_TAG | 7);
    EXPECT_OK(bof_create_board_header(&sysop, 0, &bh, &made));
    EXPECT_INT(made, 1);
    EXPECT_STR(slot(1)->desc, "first");
    EXPECT_STR(getbcache(1)->brdname, "Alpha");
    EXPECT_INT(SHM->Bnumber, 1);

    // Edited: both, and its moderators.
    strlcpy(bh.desc, "changed", sizeof(bh.desc));
    bh.moderators[0].unum = (int)(PERSON_TAG | 8);
    EXPECT_OK(bof_edit_board_header(&sysop, at, &bh));
    EXPECT_STR(slot(1)->desc, "changed");
    EXPECT_STR(getbcache(1)->desc, "changed");
    EXPECT_INT(getbcache(1)->moderators[0].unum, (int)(PERSON_TAG | 8));

    // Emptied, as when it is deleted (a note may stay).
    memset(&bh, 0, sizeof(bh));
    strlcpy(bh.desc, "Alpha deleted", sizeof(bh.desc));
    EXPECT_OK(bof_edit_board_header(&sysop, at, &bh));
    EXPECT_STR(slot(1)->brdname, "");

    // Not a slot, nor a board name.
    at = 0;
    EXPECT_INT(bof_edit_board_header(&sysop, at, &bh), BOF_ERR_INVALID_BODY_FIELD);
    at = 1;
    strlcpy(bh.brdname, "../x", sizeof(bh.brdname));
    EXPECT_INT(bof_edit_board_header(&sysop, at, &bh), BOF_ERR_INVALID_BODY_FIELD);
    EXPECT_INT(bof_create_board_header(&sysop, 0, &bh, &made),
               BOF_ERR_INVALID_BODY_FIELD);

    // An older board whose name the rules no longer allow (2 letters)
    // keeps it when edited, but may not be renamed to another such name.
    memset(&bh, 0, sizeof(bh));
    strlcpy(bh.brdname, "Beta", sizeof(bh.brdname));
    EXPECT_OK(bof_create_board_header(&sysop, 0, &bh, &made));
    strlcpy(bh.brdname, "Z9", sizeof(bh.brdname));
    substitute_record(FN_BOARD, &bh, sizeof(bh), made);
    reset_board(made);
    at = made;
    bh.brdattr |= BRD_COMMENT_READONLY;
    EXPECT_OK(bof_edit_board_header(&sysop, at, &bh));
    EXPECT_INT(slot(made)->brdattr & BRD_COMMENT_READONLY,
               BRD_COMMENT_READONLY);
    strlcpy(bh.brdname, "Z8", sizeof(bh.brdname));
    EXPECT_INT(bof_edit_board_header(&sysop, at, &bh), BOF_ERR_INVALID_BODY_FIELD);

    // No two boards share a community name: the case, '-' and '_' aside.
    memset(&bh, 0, sizeof(bh));
    strlcpy(bh.brdname, "C-Chat", sizeof(bh.brdname));
    EXPECT_OK(bof_create_board_header(&sysop, 0, &bh, &made));
    strlcpy(bh.brdname, "c_chat", sizeof(bh.brdname));
    EXPECT_INT(bof_create_board_header(&sysop, 0, &bh, &made),
               BOF_ERR_COMMUNITY_ALREADY_EXISTS);
    // Nor by a new name in an edit; the board itself may change its case.
    EXPECT_INT(bof_edit_board_header(&sysop, at, &bh),
               BOF_ERR_COMMUNITY_ALREADY_EXISTS);
    at = made;
    strlcpy(bh.brdname, "C_CHAT", sizeof(bh.brdname));
    EXPECT_OK(bof_edit_board_header(&sysop, at, &bh));
    // Older boards that clash still keep their names when edited.
    memset(&bh, 0, sizeof(bh));
    strlcpy(bh.brdname, "c.chat", sizeof(bh.brdname));
    append_record(FN_BOARD, &bh, sizeof(bh));
    addbrd_touchcache();
    at = num_boards();
    bh.brdattr |= BRD_COMMENT_READONLY;
    EXPECT_OK(bof_edit_board_header(&sysop, at, &bh));
}

// Texts in Chinese: longer than their fields in UTF-8, where the fields are
// sized for Big5. They are never cut nor converted twice.
static void
test_texts_kept(void)
{
    // "\u5b57" x 20, stored in Big5; class "\u5b57\u5b57".
    char desc[BTLEN + 1] = "", desc2[BTLEN + 1] = "", title[128] = "";
    char mb[128];
    const boardheader_t *raw;
    boardheader_t bh = { 0 };
    bof_community_t c = { .bbs_attr = 0 };
    bof_create_community_t cr = { .community = &c };
    bof_create_community_response_t res;

    for (int i = 0; i < 20; i++) {
        strlcat(desc, "\xa6\x72", sizeof(desc));
        strlcat(desc2, "\xa4\xe5", sizeof(desc2));
    }
    STORAGE_TO_UTF8(desc, title, sizeof(title));
    strlcpy(c.name, "Texts", sizeof(c.name));
    strlcpy(c.title, title, sizeof(c.title));
    EXPECT_OK(bof_create_community(&sysop, &cr, &res));
    int bid = res.bbs_board_id;
    EXPECT_STR(slot(bid)->desc, desc);
    // The class, as mbbsd stores it.
    boardheader_t st = *slot(bid);
    strlcpy(st.bclass, "\xa6\x72\xa6\x72", sizeof(st.bclass));
    st.moderators[0].unum = (int)(PERSON_TAG | 42);
    substitute_record(FN_BOARD, &st, sizeof(st), bid);
    reset_board(bid);

    // A setting changed, by a header as read into memory.
    int at = bid;
    EXPECT_INT(get_boardheader(&bh, bid), 1);
    bh.brdattr |= BRD_OVER18;
    EXPECT_OK(bof_edit_board_header(&sysop, at, &bh));
    raw = slot(bid);
    EXPECT_STR(raw->desc, desc);
    EXPECT_STR(raw->bclass, "\xa6\x72\xa6\x72");
    EXPECT_STR(getbcache(bid)->desc, desc);
    EXPECT(raw->brdattr & BRD_OVER18);

    // A new title keeps the class.
    EXPECT_OK(bof_bbs_get_community_at(bid, &c));
    EXPECT_STR(c.title, title);
    EXPECT_STR(c.bbs_class, STORAGE_TO_UTF8("\xa6\x72\xa6\x72", mb, sizeof(mb)));
    STORAGE_TO_UTF8(desc2, c.title, sizeof(c.title));
    c.bbs_class[0] = '\0';      // not asked
    bof_edit_community_t ed = { .bbs_board_id = bid, .community = &c,
                                .set = BOF_COMMUNITY_TITLE };
    EXPECT_OK(bof_edit_community(&sysop, &ed));
    EXPECT_STR(slot(bid)->desc, desc2);
    EXPECT_STR(slot(bid)->bclass, "\xa6\x72\xa6\x72");

    // A moderator removed.
    int count = 0;
    bof_bbs_remove_moderator_t rm = { .bbs_person = 42, .name = "gone" };
    mkdir("log", 0755);
    EXPECT_OK(bof_bbs_remove_moderator(&sysop, &rm, &count));
    EXPECT_INT(count, 1);
    EXPECT_STR(slot(bid)->desc, desc2);
    EXPECT_STR(slot(bid)->bclass, "\xa6\x72\xa6\x72");

    // Posts pinned and unpinned; the title of the post is as long.
    char dir[PATHLEN];
    fileheader_t fh = { 0 };
    mkdir("boards", 0755);
    mkdir("boards/T", 0755);
    make_board("Texts");
    setbfile(dir, "Texts", FN_DIR);
    strlcpy(fh.owner, "alice", sizeof(fh.owner));
    char name[256] = "", stored[TTLEN + 1] = "";
    for (int i = 0; i < 30; i++)
        strlcat(stored, "\xa6\x72", sizeof(stored));
    STORAGE_TO_UTF8(stored, name, sizeof(name));
    if (MB_IS_BIG5)
        strlcpy(fh.title, stored, sizeof(fh.title));
    bof_create_post_t cp = {
        .community = "Texts", .bbs_dir = dir, .name = name, .bbs_header = BOF_POST(&fh),
        .body = "body\n",
    };
    bof_post_t listed;
    bof_post_response_t pr = { .bbs_header = &listed };
    EXPECT_OK(bof_create_post(&sysop, &cp, &pr));
    fileheader_t rec;
    EXPECT_INT(get_record(dir, &rec, sizeof(rec), 1), 1);
    EXPECT_STR(rec.title, stored);

    fileheader_t seen;
    EXPECT_INT(get_fileheader(dir, &seen, 1), 1);
    bof_feature_post_t fp = {
        .post = { .community = "Texts", .bbs_dir = dir, .bbs_index = 1,
                  .bbs_header = BOF_POST(&seen) },
        .featured = 1,
    };
    EXPECT_OK(bof_feature_post(&sysop, &fp, NULL));
    EXPECT(aidu_raw(slot(bid)->bottom[0]) != 0);
    EXPECT_STR(slot(bid)->desc, desc2);
    EXPECT_STR(slot(bid)->bclass, "\xa6\x72\xa6\x72");
    fp.featured = 0;
    EXPECT_OK(bof_feature_post(&sysop, &fp, NULL));
    EXPECT(aidu_raw(slot(bid)->bottom[0]) == 0);
    EXPECT_STR(getbcache(bid)->desc, desc2);

    // The whole record written back, as read into memory.
    EXPECT_INT(get_fileheader(dir, &seen, 1), 1);
    seen.filemode |= FILE_MARKED;
    EXPECT_INT(substitute_fileheader(dir, &seen, &seen, 1), 0);
    get_record(dir, &rec, sizeof(rec), 1);
    EXPECT_STR(rec.title, stored);
    EXPECT(rec.filemode & FILE_MARKED);
    EXPECT_INT(modify_fileheader(dir, &seen, 1), 0);
    get_record(dir, &rec, sizeof(rec), 1);
    EXPECT_STR(rec.title, stored);
}

// The public modlog of a board, to free().
static char *
modlog_of(const char *board)
{
    char path[PATHLEN], *all = calloc(1, 8192);
    FILE *fp;

    bof_get_modlog_path(board, 0, path, sizeof(path));
    if ((fp = fopen(path, "r"))) {
        if (fread(all, 1, 8191, fp) == 0)
            all[0] = '\0';
        fclose(fp);
    }
    unlink(path);
    return all;
}

static int
lines_of(const char *board)
{
    char *all = modlog_of(board);
    int n = 0;

    for (char *p = all; (p = strstr(p, "=>")); p++)
        n++;
    free(all);
    return n;
}

static void
test_edit_settings(void)
{
    boardheader_t bh = { 0 };
    int made = 0;
    bof_person_t mod = { .name = "mod", .id = 9, .bbs_local_user = 9,
                         .bbs_perms = PERM_BASIC | PERM_ACCEPTED };
    bof_person_t other = mod;
    bof_actor_t a = { .name = "mod", .bbs_person = &mod, .bbs_role = "R" };
    bof_actor_t b = { .name = "other", .bbs_person = &other };
    bof_bbs_edit_settings_t req = { 0 };
    int logins = 25, badpost = 3;
    char buf[80];

    other.id = 10;
    strlcpy(other.name, "other", sizeof(other.name));
    strlcpy(bh.brdname, "Settings", sizeof(bh.brdname));
    strlcpy(bh.desc, "before", sizeof(bh.desc));
    bh.moderators[0].unum = (int)(PERSON_TAG | 9);
    mkdir("boards", 0755);
    mkdir("boards/S", 0755);
    make_board("Settings");
    EXPECT_OK(bof_create_board_header(&sysop, 0, &bh, &made));
    int bid = req.bbs_board_id = made;

    // Only its moderators for moderator settings, and only known flags.
    req.bbs_attr_on = BRD_BMCOUNT;
    EXPECT_INT(bof_bbs_edit_settings(&b, &req), BOF_ERR_NOT_A_MODERATOR);
    req.bbs_attr_on = BRD_NOREPLY;
    EXPECT_INT(bof_bbs_edit_settings(&a, &req), BOF_ERR_NOT_AN_ADMIN);
    req.bbs_attr_on = BRD_ANONYMOUS;
    EXPECT_INT(bof_bbs_edit_settings(&a, &req), BOF_ERR_INVALID_BODY_FIELD);
    req.bbs_attr_on = req.bbs_attr_off = BRD_BMCOUNT;
    EXPECT_INT(bof_bbs_edit_settings(&a, &req), BOF_ERR_INVALID_BODY_FIELD);
    EXPECT_INT(slot(bid)->brdattr, 0);
    EXPECT_INT(lines_of("Settings"), 0);

    // What others changed meanwhile stays; the same again is not noted.
    req.bbs_attr_off = 0;
    getbcache(bid)->npolls = 2;
    EXPECT_OK(bof_bbs_edit_settings(&a, &req));
    EXPECT_INT(slot(bid)->brdattr, BRD_BMCOUNT);
    EXPECT_INT(slot(bid)->npolls, 2);
    EXPECT_INT(lines_of("Settings"), 1);
    EXPECT_OK(bof_bbs_edit_settings(&a, &req));
    EXPECT_INT(lines_of("Settings"), 0);

    // Hidden boards hide their posts.
    req.bbs_attr_on = BRD_HIDE;
    EXPECT_OK(bof_bbs_edit_settings(&a, &req));
    EXPECT_INT(slot(bid)->brdattr, BRD_BMCOUNT | BRD_HIDE | BRD_POSTMASK);
    EXPECT_INT(lines_of("Settings"), 1);
    req.bbs_attr_on = 0;
    req.bbs_attr_off = BRD_HIDE | BRD_BMCOUNT;
    EXPECT_OK(bof_bbs_edit_settings(&a, &req));
    EXPECT_INT(slot(bid)->brdattr, 0);
    EXPECT_INT(lines_of("Settings"), 2);

    // Admin settings and cooldown (needs a reason).
    bof_person_t adm = { .id = 1, .name = "SYSOP", .admin = 1,
                         .bbs_perms = PERM_BASIC | PERM_ACCEPTED | PERM_SYSOP };
    bof_actor_t admin = { .name = "SYSOP", .bbs_person = &adm };
    req.bbs_attr_off = 0;
    req.bbs_attr_on = BRD_COOLDOWN;
    EXPECT_INT(bof_bbs_edit_settings(&a, &req), BOF_ERR_NOT_AN_ADMIN);
    EXPECT_INT(bof_bbs_edit_settings(&admin, &req), BOF_ERR_INVALID_BODY_FIELD);
    req.cooldown_reason = "flame war";
    EXPECT_OK(bof_bbs_edit_settings(&admin, &req));
    EXPECT_INT(slot(bid)->brdattr, BRD_COOLDOWN);
    req.bbs_attr_on = 0;
    req.bbs_attr_off = BRD_COOLDOWN;
    EXPECT_OK(bof_bbs_edit_settings(&admin, &req));
    EXPECT_INT(slot(bid)->brdattr, 0);
    req.cooldown_reason = NULL;
    EXPECT_INT(lines_of("Settings"), 2);

    // Downvotes need rating (or comments).
    uint32_t votes = IS_ENABLED(CONFIG_RATING) ? BRD_SCORE : 0;
    req.bbs_attr_off = 0;
    req.bbs_attr_on = BRD_NO_DOWNVOTE;
    if (votes) {
        EXPECT_INT(bof_bbs_edit_settings(&a, &req), BOF_ERR_BBS_NOT_ALLOWED);
        EXPECT_INT(slot(bid)->brdattr, 0);
    }
    req.bbs_attr_on |= votes;
    EXPECT_OK(bof_bbs_edit_settings(&a, &req));
    EXPECT_INT(slot(bid)->brdattr, votes | BRD_NO_DOWNVOTE);
    EXPECT_INT(lines_of("Settings"), votes ? 2 : 1);

    // The title and the limits.
    memset(&req, 0, sizeof(req));
    req.bbs_board_id = bid;
    req.title = "";
    EXPECT_INT(bof_bbs_edit_settings(&a, &req), BOF_ERR_INVALID_BODY_FIELD);
    req.title = "12345678901234567890123456789012345678901x";
    EXPECT_INT(bof_bbs_edit_settings(&a, &req), BOF_ERR_INVALID_BODY_FIELD);
    req.title = "\x1b[31mnew\ntitle";
    req.petition_limit_logins = &logins;
    req.petition_limit_badpost = &badpost;
    EXPECT_OK(bof_bbs_edit_settings(&a, &req));
    EXPECT_STR(slot(bid)->desc, "new title");
    EXPECT_INT(slot(bid)->petition_limit_logins, 2);
    EXPECT_INT(slot(bid)->petition_limit_badpost, 252);
    bof_community_t now;
    EXPECT_OK(bof_bbs_get_community_at(bid, &now));
    char *log = modlog_of("Settings");
    EXPECT(strstr(log, "before => new title") != NULL);
    bof_bbs_petition_limits(&now, buf, sizeof(buf));
    EXPECT(strstr(log, UTF8_TO_STORAGE(buf, buf, sizeof(buf))) != NULL);
    EXPECT(strstr(log, " R ") != NULL);
    free(log);
    // By their role, if the caller gives none: never the account.
    a.bbs_role = NULL;
    req.title = "again";
    EXPECT_OK(bof_bbs_edit_settings(&a, &req));
    log = modlog_of("Settings");
    snprintf(buf, sizeof(buf), " %s ", bof_bbs_mod_role(&mod, &(bof_community_t){
        .moderators = { 9 }, .nmoderators = 1 }));
    EXPECT(strlen(buf) > 2 &&
           strstr(log, UTF8_TO_STORAGE(buf, buf, sizeof(buf))) != NULL);
    EXPECT(strstr(log, "mod") == NULL);
    free(log);
    logins = 2551;
    EXPECT_INT(bof_bbs_edit_settings(&a, &req), BOF_ERR_INVALID_BODY_FIELD);
    // More moderators than a board has room for.
    bof_community_t many = { .nmoderators = MAX_BMs + 1 };
    EXPECT_INT(bof_edit_community(&(bof_actor_t){ .name = "SYSOP" },
        &(bof_edit_community_t){ .bbs_board_id = bid, .community = &many,
                                 .set = BOF_COMMUNITY_MODERATORS }),
        BOF_ERR_INVALID_BODY_FIELD);
}

static void
test_remove_moderator(void)
{
    boardheader_t bh = { 0 };
    bof_bbs_remove_moderator_t req = { .bbs_person = 7, .name = "gone" };
    int count = -1;

    strlcpy(bh.brdname, "Mods", sizeof(bh.brdname));
    bh.moderators[0].unum = (int)(PERSON_TAG | 7);
    bh.moderators[1].unum = (int)(PERSON_TAG | 8);
    bh.moderators[2].unum = (int)(PERSON_TAG | 7);
    EXPECT_OK(bof_create_board_header(&sysop, 0, &bh, NULL));
    EXPECT_OK(bof_bbs_remove_moderator(&sysop, &req, &count));
    EXPECT_INT(count, 1);
    // The others move up, in .BRD and the board cache.
    EXPECT_INT(getbcache(num_boards())->moderators[0].unum, (int)(PERSON_TAG | 8));
    EXPECT_INT(getbcache(num_boards())->moderators[1].unum, 0);
    EXPECT_INT(slot(num_boards())->moderators[0].unum, (int)(PERSON_TAG | 8));
    EXPECT_OK(bof_bbs_remove_moderator(&sysop, &req, &count));
    EXPECT_INT(count, 0);
}

// What the services keep of an account: none of them runs here, so each
// part fails and is noted in usies; the moderators are still taken off.
static void
test_person(void)
{
    boardheader_t bh = { 0 };
    bof_purge_person_t req = { .name = "gone", .bbs_person = 9 };
    bof_bbs_rename_person_t rn = { .name = "old", .new_name = "new" };
    bof_person_t user = { .name = "bob" };
    bof_actor_t bob = { .name = "bob", .bbs_person = &user };
    char log[1024] = "";
    FILE *fp;

    gem_set_socket("/nonexistent/gem.svc.sock");
    mailbox_set_socket("/nonexistent/mailbox.svc.sock");
    rdmk_set_socket("/nonexistent/readmark.svc.sock");
    unlink(FN_USIES);

    strlcpy(bh.brdname, "Purged", sizeof(bh.brdname));
    bh.moderators[0].unum = (int)(PERSON_TAG | 9);
    EXPECT_OK(bof_create_board_header(&sysop, 0, &bh, NULL));
    EXPECT_INT(bof_purge_person(&sysop, &req), BOF_ERR_COULDNT_UPDATE_USER);
    EXPECT_INT(getbcache(num_boards())->moderators[0].unum, 0);
    EXPECT_INT(bof_bbs_rename_person(&sysop, &rn), BOF_ERR_COULDNT_UPDATE_USER);
    if ((fp = fopen(FN_USIES, "r"))) {
        log[fread(log, 1, sizeof(log) - 1, fp)] = 0;
        fclose(fp);
    }
    EXPECT(strstr(log, "GEM_ARCHIVE_FAIL gone") != NULL);
    EXPECT(strstr(log, "GEM_RENAME_FAIL old") != NULL);
    EXPECT(strstr(log, "READMARK_DROP_FAIL gone") != NULL);
    EXPECT(strstr(log, "READMARK_RENAME_FAIL old") != NULL);
    // The mails not written out to the purged home: the mailbox is kept.
    EXPECT_INT(!!strstr(log, "MAILBOX_ARCHIVE_FAIL gone"),
               IS_ENABLED(CONFIG_MAILBOX));
    EXPECT(strstr(log, "MAILBOX_DROP_FAIL") == NULL);
    // Nothing to restore in a home without man/ (and no mailbox.svc).
    if (!IS_ENABLED(CONFIG_MAILBOX))
        EXPECT_OK(bof_bbs_restore_person(&sysop, "gone"));

    // Only admins; and valid userids.
    EXPECT_INT(bof_purge_person(&bob, &req), BOF_ERR_NOT_AN_ADMIN);
    EXPECT_INT(bof_bbs_rename_person(&bob, &rn), BOF_ERR_NOT_AN_ADMIN);
    EXPECT_INT(bof_bbs_restore_person(&bob, "gone"), BOF_ERR_NOT_AN_ADMIN);
    req.name = "../x";
    EXPECT_INT(bof_purge_person(&sysop, &req), BOF_ERR_INVALID_BODY_FIELD);
    rn.new_name = NULL;
    EXPECT_INT(bof_bbs_rename_person(&sysop, &rn), BOF_ERR_INVALID_BODY_FIELD);
    EXPECT_INT(bof_bbs_restore_person(&sysop, ""), BOF_ERR_INVALID_BODY_FIELD);

    gem_set_socket(NULL);
    mailbox_set_socket(NULL);
    rdmk_set_socket(NULL);
}

static void
test_remove(void)
{
    bof_remove_community_t req = { .community = "Gone", .removed = 1 };
    bof_remove_community_response_t res = { .bbs_posts_kept = 1 };

    make_board("Gone");
    make_post("Gone", "M.1.A.001", "bye");

    // Lemmy's removed: false cannot be done.
    req.removed = 0;
    EXPECT_INT(bof_remove_community(&sysop, &req, &res),
               BOF_ERR_INVALID_BODY_FIELD);
    EXPECT(board_exists("Gone"));

    req.removed = 1;
    EXPECT_OK(bof_remove_community(&sysop, &req, &res));
    EXPECT(!board_exists("Gone"));
    // The files were the posts.
    EXPECT_INT(res.bbs_posts_kept, 0);
}

static void
test_rename(void)
{
    bof_bbs_rename_community_t req = { .community = "Old", .new_name = "New" };
    char path[PATHLEN];

    make_board("Old");
    make_post("Old", "M.1.A.001", "kept");
    EXPECT_OK(bof_bbs_rename_community(&sysop, &req));
    EXPECT(!board_exists("Old"));
    setbfile(path, "New", "M.1.A.001");
    EXPECT(dashf(path));

    // Gone, or taken.
    EXPECT_INT(bof_bbs_rename_community(&sysop, &req),
               BOF_ERR_COULDNT_FIND_COMMUNITY);
    make_board("Other");
    req.community = "New";
    req.new_name = "Other";
    EXPECT_INT(bof_bbs_rename_community(&sysop, &req),
               BOF_ERR_COULDNT_UPDATE_COMMUNITY);
    EXPECT(board_exists("New"));
    // Not the community name of another board (C_CHAT, of
    // test_board_headers()).
    req.new_name = "c-chat";
    EXPECT_INT(bof_bbs_rename_community(&sysop, &req),
               BOF_ERR_COMMUNITY_ALREADY_EXISTS);
    // Not a board name.
    req.new_name = "../x";
    EXPECT_INT(bof_bbs_rename_community(&sysop, &req),
               BOF_ERR_INVALID_BODY_FIELD);
}

static void
test_merge(void)
{
    bof_bbs_merge_communities_t req = { .from = "From", .to = "Into" };
    bof_bbs_merge_communities_response_t res;
    fileheader_t recs[8];
    char path[PATHLEN];
    int n;

    make_board("From");
    make_board("Into");
    make_post("Into", "M.100.A.001", "into 1");
    make_post("Into", "M.300.A.003", "into 3");
    make_post("From", "M.200.A.002", "from 2");
    make_post("From", "M.300.A.003", "from 3");

    req.to = "From";
    EXPECT_INT(bof_bbs_merge_communities(&sysop, &req, &res),
               BOF_ERR_INVALID_BODY_FIELD);
    req.to = "Into";
    EXPECT_OK(bof_bbs_merge_communities(&sysop, &req, &res));
    EXPECT_INT(res.moved, 1);
    EXPECT_INT(res.collisions, 1);

    // In the order of time, once each; the file the board had is kept.
    setbfile(path, "Into", FN_DIR);
    n = get_records(path, recs, sizeof(fileheader_t), 1, 8);
    EXPECT_INT(n, 3);
    EXPECT_STR(recs[0].filename, "M.100.A.001");
    EXPECT_STR(recs[1].filename, "M.200.A.002");
    EXPECT_STR(recs[2].filename, "M.300.A.003");
    setbfile(path, "Into", "M.200.A.002");
    EXPECT(dashf(path));
}

static void
test_rebuild_and_checks(void)
{
    bof_bbs_rebuild_community_t req = { .community = "NoSuch" };
    bof_bbs_rebuild_community_response_t res;
    bof_person_t user = { .name = "bob" };
    bof_actor_t bob = { .name = "bob", .bbs_person = &user };

    EXPECT_INT(bof_bbs_rebuild_community(&sysop, &req, &res),
               BOF_ERR_COULDNT_FIND_COMMUNITY);
    // Only admins.
    make_board("Rebuilt");
    req.community = "Rebuilt";
    EXPECT_INT(bof_bbs_rebuild_community(&bob, &req, &res),
               BOF_ERR_NOT_AN_ADMIN);
    user.admin = 1;
    EXPECT_OK(bof_bbs_rebuild_community(&bob, &req, &res));
    EXPECT_INT(res.in_background, 1);
}

static void
test_board_links(void)
{
    memset(SHM->bcache, 0, sizeof(SHM->bcache));
    SHM->Bnumber = 6;
    // 1: root, 2: RootGroupA (lead=person 10), 3: SubGroupA (gid=2, op=person 11),
    // 4: RootGroupB (gid=1), 5: BoardInA (gid=3), 6: BoardInB (gid=4).
    strlcpy(bcache[0].brdname, "ClassRoot", sizeof(bcache[0].brdname));
    bcache[0].brdattr = BRD_GROUPBOARD;

    strlcpy(bcache[1].brdname, "GroupA", sizeof(bcache[1].brdname));
    bcache[1].brdattr = BRD_GROUPBOARD;
    bcache[1].gid = 1;
    bcache[1].moderators[0].unum = (int)(PERSON_TAG | 10);

    strlcpy(bcache[2].brdname, "SubA", sizeof(bcache[2].brdname));
    bcache[2].brdattr = BRD_GROUPBOARD;
    bcache[2].gid = 2;
    bcache[2].moderators[0].unum = (int)(PERSON_TAG | 11);

    strlcpy(bcache[3].brdname, "GroupB", sizeof(bcache[3].brdname));
    bcache[3].brdattr = BRD_GROUPBOARD;
    bcache[3].gid = 1;

    strlcpy(bcache[4].brdname, "AlphaBrd", sizeof(bcache[4].brdname));
    strlcpy(bcache[4].bclass, "AAA", sizeof(bcache[4].bclass));
    bcache[4].gid = 3;

    strlcpy(bcache[5].brdname, "BetaBrd", sizeof(bcache[5].brdname));
    strlcpy(bcache[5].bclass, "BBB", sizeof(bcache[5].bclass));
    bcache[5].gid = 4;

    bof_person_t lead_p = {
        .name = "lead",
        .id = 10,
        .bbs_local_user = 10,
        .admin = 1,
    };
    bof_person_t op_p = {
        .name = "op",
        .id = 11,
        .bbs_local_user = 11,
    };
    bof_actor_t lead = { .name = "lead", .bbs_person = &lead_p };
    bof_actor_t op = { .name = "op", .bbs_person = &op_p };

    // For those who may link in the group: here, admins.
    bof_bbs_community_link_t req = {
        .bbs_group_id = 3, .bbs_target_id = 6, .published = 2500000000LL,
    };
    EXPECT_INT(bof_bbs_create_community_link(&op, &req), BOF_ERR_NOT_AN_ADMIN);
    EXPECT_OK(bof_bbs_create_community_link(&lead, &req));
    // Duplicate rejected.
    EXPECT_INT(bof_bbs_create_community_link(&lead, &req),
               BOF_ERR_BBS_LINK_ALREADY_EXISTS);
    bof_bbs_community_link_t other = { .bbs_group_id = 4, .bbs_target_id = 5 };
    // Target cannot be a group board, nor already in the same group.
    bof_bbs_community_link_t grp_tgt = { .bbs_group_id = 2, .bbs_target_id = 4 };
    EXPECT_INT(bof_bbs_create_community_link(&lead, &grp_tgt),
               BOF_ERR_INVALID_BODY_FIELD);
    bof_bbs_community_link_t same = { .bbs_group_id = 3, .bbs_target_id = 5 };
    EXPECT_INT(bof_bbs_create_community_link(&lead, &same),
               BOF_ERR_INVALID_BODY_FIELD);

    // SHM->bchildren integrates links sorted alongside real children.
    sort_bcache();
    int raw[8], plain[8];
    int nraw = board_children_raw(3, BRD_GROUP_LL_TYPE_NAME, raw, 8);
    EXPECT_INT(nraw, 2);
    EXPECT_INT(BCHILD_BID(raw[0]), 5);
    EXPECT_INT(BCHILD_IS_LINK(raw[0]), 0);
    EXPECT_INT(BCHILD_BID(raw[1]), 6);
    EXPECT_INT(BCHILD_IS_LINK(raw[1]), 1);
    int nplain = board_children(3, BRD_GROUP_LL_TYPE_NAME, plain, 8);
    EXPECT_INT(nplain, 2);
    EXPECT_INT(plain[0], 5);
    EXPECT_INT(plain[1], 6);

    // Deleting again gives NOT_FOUND.
    EXPECT_OK(bof_bbs_delete_community_link(&lead, &req));
    EXPECT_INT(bof_bbs_delete_community_link(&lead, &req), BOF_ERR_NOT_FOUND);

    // Remove all links for a deleted board (both as target and as group).
    EXPECT_OK(bof_bbs_create_community_link(&sysop, &req));
    EXPECT_OK(bof_bbs_create_community_link(&sysop, &other));
    int removed = 0;
    EXPECT_OK(bof_bbs_remove_community_links(&sysop, 6, &removed));
    EXPECT_INT(removed, 1);
    EXPECT_OK(bof_bbs_remove_community_links(&sysop, 4, &removed));
    EXPECT_INT(removed, 1);
}

// Moderators name what they write by its field, and only that.
static void
test_fields(void)
{
    enum { OTHER = -1, COMMUNITY, POST_TAG, SITE };
    static const struct {
        const char *name;
        int scope, type;
    } fields[] = {
#define X(id, name, scope, type) { #name, scope, BOF_FIELD_##type },
        BOF_FIELDS(X)
#undef X
        { "notes", OTHER, 0 }, { "post_note", OTHER, 0 },
        { "modlog", OTHER, 0 }, { "visible", OTHER, 0 },
        { "poll_voters", OTHER, 0 }, { "post_types", OTHER, 0 },
        { "", OTHER, 0 }, { NULL, OTHER, 0 },
    };
    boardheader_t bh = { .brdname = "Fields", .desc = "fields" };
    int made;

    EXPECT_OK(bof_create_board_header(&sysop, 0, &bh, &made));
    for (size_t i = 0; i < ARRAY_SIZE(fields); i++) {
        const char *name = fields[i].name;
        int type = fields[i].scope == COMMUNITY ? fields[i].type : -1;

        EXPECT_INT(bof_bbs_set_community_field(&sysop, "Fields", name, "x\n"),
                   type == BOF_FIELD_TEXT ? BOF_OK :
                   BOF_ERR_INVALID_BODY_FIELD);
        EXPECT_INT(bof_bbs_set_community_users(&sysop, "Fields", name, NULL, 0),
                   type == BOF_FIELD_USERS ? BOF_OK :
                   BOF_ERR_INVALID_BODY_FIELD);
    }
}

int
main(void)
{
    char dir[] = "/tmp/bof_test_XXXXXX", cmd[PATHLEN];
    const char *letters = "FGINOR";

    if (!mkdtemp(dir) || chdir(dir) != 0) {
        perror("setup");
        return 1;
    }
    mkdir("boards", 0755);
    mkdir("man", 0755);
    mkdir("man/boards", 0755);
    mkdir("tmp", 0755);
    for (const char *c = letters; *c; c++) {
        snprintf(cmd, sizeof(cmd), "boards/%c", *c);
        mkdir(cmd, 0755);
        snprintf(cmd, sizeof(cmd), "man/boards/%c", *c);
        mkdir(cmd, 0755);
    }

    // A board cache, as the BBS keeps it in shared memory.
    SHM = calloc(1, sizeof(SHM_t));
    bcache = SHM->bcache;

    RUN(test_board_headers);
    RUN(test_remove_moderator);
    RUN(test_person);
    RUN(test_remove);
    RUN(test_rename);
    RUN(test_merge);
    RUN(test_rebuild_and_checks);
    RUN(test_board_links);
    RUN(test_texts_kept);
    RUN(test_edit_settings);
    RUN(test_fields);

    free(SHM);
    snprintf(cmd, sizeof(cmd), "rm -rf '%s'", dir);
    if (system(cmd) != 0)
        fprintf(stderr, "could not remove %s\n", dir);
    return bof_test_report();
}
