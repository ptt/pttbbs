/*
 * test_convert.c - the records of the BBS from and to those of bof
 * (site/include/site_convert.h): nothing is lost on the way.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "bbs.h"
#include "bof_test.h"
#include "bof_storage.h"
#include "records.h"

// n double-byte characters of Big5 into buf.
static void
wide(char *buf, int n)
{
    for (int i = 0; i < n; i++) {
        *buf++ = '\xa6';
        *buf++ = '\x72';
    }
    *buf = '\0';
}

static fileheader_t
full_header(void)
{
    fileheader_t fh;

    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.filename, "M.1700000001.A.0123456", sizeof(fh.filename));
    fh.downvote = -7;
    fh.modified = (time4_t)0xF0000001u;   // past 2038
    fh.upvote = INT16_MAX;
    wide(fh.owner, 6);
    strlcpy(fh.date, "12/31", sizeof(fh.date));
    wide(fh.title, 32);
    fh.money = INT32_MIN;
    fh.filemode = 0xFFFF;
    fh.comments = UINT16_MAX;
    return fh;
}

static void
test_post_round_trip(void)
{
    fileheader_t fh = full_header(), back;
    bof_post_t p;

    memset(&p, 'x', sizeof(p));
    EXPECT(bof_post_import_stored(&p, &fh) == &p);
    EXPECT_STR(p.bbs_post_file, "M.1700000001.A.012345");
    EXPECT_INT(p.updated_at, INT64_C(0xF0000001));
    EXPECT_INT(p.upvotes, INT16_MAX);
    EXPECT_INT(p.downvotes, -7);
    EXPECT_INT(p.comments, UINT16_MAX);
    EXPECT_INT(p.bbs_money, INT32_MIN);
    EXPECT_INT(p.bbs_modes, 0xFFFF);
    EXPECT_STR(p.bbs_date, "12/31");
    // The whole title, in UTF-8.
    EXPECT_INT(strlen(p.name), 32 * 3);

    // Into a new record: the same bytes.
    memset(&back, 0, sizeof(back));
    EXPECT_INT(bof_post_export_stored(&back, &p), 0);
    EXPECT(memcmp(&back, &fh, sizeof(fh)) == 0);

    // The same in memory, and no record.
    fileheader_storage_to_mem(&fh, 1);
    memset(&back, 0, sizeof(back));
    EXPECT_INT(bof_post_export(&back, bof_post_import(&p, &fh)), 0);
    EXPECT_STR(back.title, fh.title);
    EXPECT_STR(back.owner, fh.owner);
    EXPECT(BOF_POST((const fileheader_t *)NULL) == NULL);
}

// What bof does not know, and text that did not change, stays as it was.
static void
test_post_keeps_unknown(void)
{
    fileheader_t fh = full_header(), was;
    bof_post_t p;

    fh.reserved[0] = '\0';
    fh.reserved[1] = 'r';
    fh.reserved[3] = 's';
    fh.pad2 = 'p';
    strlcpy(fh.title, "short", sizeof(fh.title));
    strlcpy(fh.title + 6, "after the end", sizeof(fh.title) - 6);
    was = fh;
    bof_post_import_stored(&p, &fh);
    p.bbs_modes = FILE_MARKED;
    p.updated_at = 1700000002;
    EXPECT_INT(bof_post_export_stored(&fh, &p), 0);
    EXPECT_INT(fh.filemode, FILE_MARKED);
    EXPECT_INT(fh.modified, 1700000002);
    fh.filemode = was.filemode;
    fh.modified = was.modified;
    EXPECT(memcmp(&fh, &was, sizeof(fh)) == 0);

    // A new title clears all of the old one.
    strlcpy(p.name, "new", sizeof(p.name));
    EXPECT_INT(bof_post_export_stored(&fh, &p), 0);
    EXPECT_STR(fh.title, "new");
    for (size_t i = 3; i < sizeof(fh.title); i++)
        EXPECT_INT(fh.title[i], 0);

    // A record of old, with a file name that goes on into reserved.
    memset(&fh, 0, sizeof(fh));
    memcpy(&fh, "M.1120582370.A.1EA.12345", 24);
    was = fh;
    bof_post_import_stored(&p, &fh);
    EXPECT_STR(p.bbs_post_file, "M.1120582370.A.1EA.12345");
    EXPECT_INT(bof_post_export_stored(&fh, &p), 0);
    EXPECT(memcmp(&fh, &was, sizeof(fh)) == 0);
}

// What does not fit is told.
static void
test_post_cut(void)
{
    fileheader_t fh = full_header();
    bof_post_t p;
    char big5[256], one[8];

    bof_post_import_stored(&p, &fh);
    memset(p.name, 'a', 63);
    wide(big5, 1);
    STORAGE_TO_UTF8(big5, one, sizeof(one));
    strlcpy(p.name + 63, one, sizeof(p.name) - 63);
    EXPECT_INT(bof_post_export_stored(&fh, &p), BOF_CUT_NAME);
    // Not in the middle of a character.
    EXPECT_INT(strlen(fh.title), 63);
    strlcpy(p.name, "a", sizeof(p.name));

    strlcpy(p.creator_name, "abcdefghijklmn", sizeof(p.creator_name));
    EXPECT_INT(bof_post_export(&fh, &p), BOF_CUT_CREATOR_NAME);
    EXPECT_STR(fh.owner, "abcdefghijklm");
    strlcpy(p.creator_name, "a", sizeof(p.creator_name));

    // Never another file.
    strlcpy(fh.filename, "M.1.A.001", sizeof(fh.filename));
    strlcpy(p.bbs_post_file, "M.1700000001.A.0123456", sizeof(p.bbs_post_file));
    EXPECT_INT(bof_post_export(&fh, &p), BOF_CUT_POST_FILE);
    EXPECT_STR(fh.filename, "M.1.A.001");
    strlcpy(p.bbs_post_file, "M.2.A.002", sizeof(p.bbs_post_file));

    p.upvotes = 40000;
    p.comments = -1;
    EXPECT_INT(bof_post_export(&fh, &p), BOF_CUT_COUNTS);
    EXPECT_INT(fh.upvote, INT16_MAX);
    EXPECT_INT(fh.comments, 0);
    EXPECT_STR(fh.filename, "M.2.A.002");
}

static void
set_marked(bof_post_t *post, const void *ctx GCC_UNUSED)
{
    post->bbs_modes |= FILE_MARKED;
}

// The records of a list, through the files backend.
static void
test_list(void)
{
    fileheader_t fh = full_header(), got;
    bof_post_t p[3];

    fh.filemode = 0;
    strlcpy(fh.filename, "M.1700000001.A.001", sizeof(fh.filename));
    fh.pad2 = 'p';
    for (int i = 0; i < 100; i++) {
        fh.modified = 1000 + i;
        EXPECT(append_record("list", &fh, sizeof(fh)) > 0);
    }
    EXPECT_INT(bof_site_count_posts("list"), 100);
    EXPECT_INT(bof_site_count_posts("none"), 0);
    EXPECT_INT(bof_site_read_posts("list", p, 99, 3, NULL), 2);
    EXPECT_INT(p[1].updated_at, 1099);
    EXPECT_INT(bof_site_read_posts("list", p, 101, 1, NULL), 0);
    EXPECT_INT(bof_site_read_posts("none", p, 1, 1, NULL), -1);

    bof_post_t *all = calloc(100, sizeof(*all));
    EXPECT_INT(bof_site_read_posts("list", all, 1, 100, NULL), 100);
    EXPECT_INT(all[70].updated_at, 1070);
    free(all);

    EXPECT_INT(bof_site.files->update_record("list", 5, "M.1700000001.A.001",
                                             set_marked, NULL, &p[0]), 0);
    EXPECT_INT(p[0].bbs_modes, FILE_MARKED);
    EXPECT_INT(get_record("list", &got, sizeof(got), 5), 1);
    fh.modified = 1004;
    fh.filemode = FILE_MARKED;
    EXPECT(memcmp(&got, &fh, sizeof(fh)) == 0);
}

/* ------------------------------------------------------------------------
 * Boards
 * ------------------------------------------------------------------------ */

// A header with every byte set, those bof does not know too.
static boardheader_t
full_board(void)
{
    boardheader_t bh;

    memset(&bh, 0x5a, sizeof(bh));
    strlcpy(bh.brdname, "FullBoard", sizeof(bh.brdname));
    memset(bh.bclass, 0, sizeof(bh.bclass));
    wide(bh.bclass, 2);
    wide(bh.desc, BTLEN / 2);
    wide(bh.moderator_notes, IDLEN / 2);
    bh.brdattr = 0xfffffff0u;
    bh.moderators[0] = (user_t){ .unum = (int)(PERSON_TAG | 7),
                                 .firstlogin = 70 };
    bh.moderators[1] = (user_t){ .unum = 5, .firstlogin = 50 };  // of old
    bh.moderators[2] = (user_t){ .unum = (int)(PERSON_TAG | 8),
                                 .firstlogin = 80 };
    bh.moderators[3] = (user_t){ .unum = 0 };
    for (int i = 0; i < MAX_BOTTOM_POSTS; i++)
        bh.bottom[i] = 0xfffffffffffffff0ULL + i;
    return bh;
}

static void
test_community_round_trip(void)
{
    boardheader_t bh = full_board(), back = bh;
    bof_community_t c;

    bof_community_import_stored(&c, &bh, 3);
    EXPECT_INT(c.bbs_board_id, 3);
    EXPECT_STR(c.name, "FullBoard");
    EXPECT_INT(strlen(c.title), BTLEN / 2 * 3);
    EXPECT_INT(c.nmoderators, 3);
    EXPECT_INT(c.moderators[0], 7);
    EXPECT_INT(c.moderators[1], 0);
    EXPECT_INT(c.moderators[2], 8);
    EXPECT_INT(c.bbs_group_id, 0x5a5a5a5a);
    // Written again as it is: not a byte changes.
    EXPECT_INT(bof_community_export_stored(&back, &c, BOF_COMMUNITY_ALL, 0), 0);
    EXPECT(memcmp(&back, &bh, sizeof(bh)) == 0);
    // Into a new one: all that bof knows.
    memset(&back, 0, sizeof(back));
    EXPECT_INT(bof_community_export_stored(&back, &c, BOF_COMMUNITY_ALL, 0), 0);
    EXPECT_STR(back.desc, bh.desc);
    EXPECT_STR(back.bclass, bh.bclass);
    EXPECT_STR(back.moderator_notes, bh.moderator_notes);
    EXPECT(memcmp(back.bottom, bh.bottom, sizeof(bh.bottom)) == 0);
    EXPECT_INT(back.npolls, bh.npolls);
    EXPECT_INT(back.moderators[1].unum, (int)(PERSON_TAG | 8));
}

// Only what is asked changes, bit by bit of the attributes.
static void
test_community_changes(void)
{
    boardheader_t bh = full_board(), want = bh;
    bof_community_t c = { .name = "not asked", .bbs_attr = 0xff,
                          .bbs_polls = 300, .moderators = { 8, 9 },
                          .nmoderators = 2 };

    EXPECT_INT(bof_community_export_stored(&bh, &c, BOF_COMMUNITY_ATTR, 0x0f),
               0);
    want.brdattr = 0xffffffffu;
    EXPECT(memcmp(&bh, &want, sizeof(bh)) == 0);
    EXPECT_INT(bof_community_export_stored(&bh, &c, BOF_COMMUNITY_POLLS, 0),
               BOF_COMMUNITY_POLLS);
    want.npolls = 255;
    EXPECT(memcmp(&bh, &want, sizeof(bh)) == 0);
    // Who stays keeps the whole entry.
    EXPECT_INT(bof_community_export_stored(&bh, &c, BOF_COMMUNITY_MODERATORS,
                                           0), 0);
    EXPECT_INT(bh.moderators[0].unum, (int)(PERSON_TAG | 8));
    EXPECT_INT(bh.moderators[0].firstlogin, 80);
    EXPECT_INT(bh.moderators[1].unum, (int)(PERSON_TAG | 9));
    EXPECT_INT(bh.moderators[2].unum, 0);
    // Emptied: nothing of it is left for the next board.
    c.name[0] = '\0';
    bof_community_export_stored(&bh, &c, BOF_COMMUNITY_NAME, 0);
    memset(&want, 0, sizeof(want));
    EXPECT(memcmp(&bh, &want, sizeof(bh)) == 0);
}

// Through the API, into the disk and the board cache.
static void
test_edit_board_header(void)
{
    boardheader_t disk = full_board(), bh, got;

    disk.gid = 1;
    disk.bnote = 0;
    append_record(FN_BOARD, &disk, sizeof(disk));
    SHM = calloc(1, sizeof(SHM_t));
    bcache = SHM->bcache;
    SHM->Bnumber = 1;
    bcache[0] = disk;

    // As mbbsd does: the header in the cache changed, or a copy of it.
    bcache[0].bnote = 1;
    EXPECT_INT(get_boardheader(&bh, 1), 1);
    EXPECT_OK(bof_edit_board_header(NULL, 1,
                                    NEED_STORAGE_CONV ? &bh : &bcache[0]));
    EXPECT_INT(get_boardheader(&bh, 1), 1);
    bh.level = 4;
    EXPECT_OK(bof_edit_board_header(NULL, 1, &bh));
    EXPECT_INT(get_record(FN_BOARD, &got, sizeof(got), 1), 1);
    disk.bnote = 1;
    disk.level = 4;
    EXPECT(memcmp(&got, &disk, sizeof(got)) == 0);
    EXPECT(memcmp(&bcache[0], &disk, sizeof(got)) == 0);
    free(SHM);
    SHM = NULL;
    bcache = NULL;
}

int bof_test_failures;

// The fields of userec_t that an account does not have.
static void
clear_unknown(userec_t *u)
{
    u->version = 0;
    u->pad_1 = u->pad_3 = 0;
    u->pad_2 = u->_unused8 = u->_unused10 = 0;
    memset(u->_unused, 0, sizeof(u->_unused));
    memset(u->_unused5, 0, sizeof(u->_unused5));
    memset(u->_unused_birth, 0, sizeof(u->_unused_birth));
    memset(u->_unused_mind, 0, sizeof(u->_unused_mind));
    memset(u->chkpad1, 0, sizeof(u->chkpad1));
    memset(u->pad_tail, 0, sizeof(u->pad_tail));
    u->deprecated_wmsg_ui_type = 0;
    u->deprecated_lastsong = u->deprecated_last_mail_time = 0;
    u->deprecated_withme = u->deprecated_daily_mail_count = 0;
    u->_unused_conn6_win = u->_unused_conn6_lose = u->_unused_conn6_tie = 0;
    u->_unused_go_win = u->_unused_go_lose = u->_unused_go_tie = 0;
    u->_unused_dark_win = u->_unused_dark_lose = u->_unused_dark_tie = 0;
}

// A record with something in every byte.
static userec_t
full_account(void)
{
    userec_t u;

    memset(&u, 0xA5, sizeof(u));
#define TEXT(f, n) do { memset(u.f, 0, sizeof(u.f)); wide(u.f, n); } while (0)
#define NAME(f, s) do { memset(u.f, 0, sizeof(u.f)); STRLCPY(u.f, s); } while (0)
    NAME(userid, "abcdefghijkl");
    TEXT(realname, 9);
    TEXT(nickname, 11);
    TEXT(address, 24);
    TEXT(justify, 19);
    TEXT(career, 19);
    NAME(pw_fhash, "0123456789abc");
    NAME(pw_bhash, "$2b$10$0123456789012345678901234567890123456789012345678901234");
    NAME(lasthost, "255.255.255.255");
    NAME(email, "a@b.c");
    NAME(myangel, "angel");
#undef TEXT
#undef NAME
    return u;
}

static void
test_account_round_trip(void)
{
    userec_t u = full_account(), back, was, one, two;
    bof_bbs_account_t a;

    u.person_id = INT32_MAX;
    EXPECT(bof_account_import_stored(&a, &u) == &a);
    EXPECT_INT(a.published_at, INT64_C(0xA5A5A5A5));
    EXPECT_INT(a.bbs_counters.lastlogin, INT64_C(0xA5A5A5A5));
    EXPECT_INT(a.bbs_exmailbox, INT64_C(0xA5A5A5A5));
    EXPECT_INT(a.bbs_counters.money, (int32_t)0xA5A5A5A5);
    EXPECT_INT(strlen(a.display_name), 11 * 3);
    memset(&back, 0, sizeof(back));
    EXPECT_INT(bof_account_export_stored(&back, &a), 0);
    was = u;
    clear_unknown(&was);
    EXPECT(memcmp(&back, &was, sizeof(back)) == 0);

    // What an account does not have stays in the record it is written to.
    memset(&a, 0, sizeof(a));
    one = u;
    EXPECT_INT(bof_account_export_stored(&one, &a), 0);
    memset(&two, 0, sizeof(two));
    bof_account_export_stored(&two, &a);
    clear_unknown(&u);
    was = full_account();
    clear_unknown(&one);
    EXPECT(memcmp(&one, &two, sizeof(one)) == 0);
    memset(&one, 0xA5, sizeof(one));
    EXPECT_INT(bof_account_export_stored(&one, &a), 0);
    EXPECT_INT(one._unused[3], (char)0xA5);
    EXPECT_INT(one.pad_tail[19], (char)0xA5);
    EXPECT_INT(one._unused_dark_tie, 0xA5A5);
    EXPECT_INT(one.deprecated_lastsong, (time4_t)0xA5A5A5A5);
}

static void
test_account_limits(void)
{
    userec_t u;
    bof_bbs_account_t a;

    memset(&u, 0, sizeof(u));
    bof_account_import(&a, &u);
    char big5[64];
    strlcpy(big5, "a", sizeof(big5));
    wide(big5 + 1, 15);
    STORAGE_TO_UTF8(big5, a.display_name, sizeof(a.display_name));
    a.bbs_counters.money = INT64_MAX;
    a.bbs_counters.badpost = 256;
    a.bbs_counters.numposts = -1;
    a.published_at = INT64_C(0xF0000000);
    if (MB_IS_BIG5) {
        // Cut between characters, and told.
        EXPECT_INT(bof_account_export(&u, &a), 1);
        EXPECT_INT(strlen(u.nickname), 23);
    }
    bof_account_export(&u, &a);
    EXPECT_INT(u.money, INT32_MAX);
    EXPECT_INT(u.badpost, UINT8_MAX);
    EXPECT_INT(u.numposts, 0);
    EXPECT_INT((uint32_t)u.firstlogin, 0xF0000000u);
}

int
main(void)
{
    char dir[] = "/tmp/bof_test_XXXXXX", cmd[PATHLEN];

    if (!mkdtemp(dir) || chdir(dir) != 0) {
        perror("setup");
        return 1;
    }
    RUN(test_post_round_trip);
    RUN(test_post_keeps_unknown);
    RUN(test_post_cut);
    RUN(test_list);
    RUN(test_community_round_trip);
    RUN(test_community_changes);
    RUN(test_edit_board_header);
    RUN(test_account_round_trip);
    RUN(test_account_limits);
    snprintf(cmd, sizeof(cmd), "rm -rf '%s'", dir);
    if (system(cmd) != 0)
        fprintf(stderr, "could not remove %s\n", dir);
    return bof_test_report();
}
