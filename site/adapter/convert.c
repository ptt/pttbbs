/*
 * convert.c - the records of the BBS from and to the structs of bof (Birds
 * Of Feather).
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "files_int.h"

_Static_assert(BOF_POST_NAME_SIZE > (sizeof(((fileheader_t *)0)->title) - 1) *
               3 / 2, "titles are cut");
_Static_assert(BOF_POST_CREATOR_SIZE >
               (sizeof(((fileheader_t *)0)->owner) - 1) *
               3 / 2, "authors are cut");
_Static_assert(BOF_POST_FILE_MAX >= LEGACY_FNSIZE, "file names are cut");

// What bof_site_limits lets in, the buffers of bof hold.
_Static_assert(IDLEN < BOF_PERSON_NAME_SIZE && IDLEN < BOF_COMMUNITY_NAME_MAX &&
               IDLEN <= PERSON_NAME_MAX, "IDLEN");
_Static_assert(FNLEN < BOF_POST_FILE_MAX, "FNLEN");
_Static_assert(EMAILSZ <= sizeof(((bof_bbs_account_t *)0)->email), "EMAILSZ");
_Static_assert(STRLEN == BOF_TEXT_SIZE, "lines of lists of users");

// filemode goes to bof and back as it is.
#define SAME_BIT(file, bof) _Static_assert(FILE_##file == BOF_##bof, #file)
SAME_BIT(LOCAL, POST_FLAG_LOCAL_ONLY);
SAME_BIT(MARKED, POST_FLAG_BBS_MARKED);
SAME_BIT(DIGEST, POST_FLAG_BBS_DIGEST);
SAME_BIT(BOTTOM, POST_FLAG_FEATURED);
SAME_BIT(SOLVED, POST_FLAG_SOLVED);
SAME_BIT(HIDE, POST_FLAG_HIDDEN);
SAME_BIT(PETITION, POST_FLAG_BBS_PETITION);
SAME_BIT(LEGACY_ANONYMOUS, POST_FLAG_BBS_LEGACY_ANONYMOUS);
SAME_BIT(SUSPICIOUS, POST_FLAG_BBS_SUSPICIOUS);
SAME_BIT(READ, PRIVATE_MESSAGE_FLAG_READ);
SAME_BIT(MARKED, PRIVATE_MESSAGE_FLAG_BBS_MARKED);
SAME_BIT(REPLIED, PRIVATE_MESSAGE_FLAG_BBS_REPLIED);
SAME_BIT(MULTI, PRIVATE_MESSAGE_FLAG_BBS_MULTI);
#undef SAME_BIT

static bof_post_t *
import_post(bof_post_t *p, const fileheader_t *fh, int stored)
{
    if (!fh)
        return NULL;
    memset(p, 0, sizeof(*p));
    // Names of old records go on into reserved.
    bof_text_import(p->bbs_post_file, sizeof(p->bbs_post_file), (const char *)fh,
                offsetof(fileheader_t, downvote), 0);
    bof_text_import(p->name, sizeof(p->name), fh->title, sizeof(fh->title), stored);
    bof_text_import(p->creator_name, sizeof(p->creator_name), fh->owner,
                sizeof(fh->owner), stored);
    bof_text_import(p->bbs_date, sizeof(p->bbs_date), fh->date, sizeof(fh->date),
                stored);
    p->updated_at = time4_to_time(fh->modified);
    p->upvotes = fh->upvote;
    p->downvotes = fh->downvote;
    p->comments = fh->comments;
    p->bbs_money = fh->money;
    p->bbs_modes = fh->filemode;
    return p;
}

static int
clamp(int v, int lo, int hi, unsigned *cut)
{
    if (v >= lo && v <= hi)
        return v;
    *cut |= BOF_CUT_COUNTS;
    return v < lo ? lo : hi;
}

static unsigned
export_post(fileheader_t *fh, const bof_post_t *p, int stored)
{
    char was[BOF_POST_FILE_MAX];
    unsigned cut = 0;

    bof_text_import(was, sizeof(was), (const char *)fh,
                offsetof(fileheader_t, downvote), 0);
    if (strcmp(was, p->bbs_post_file) != 0) {
        if (strlen(p->bbs_post_file) >= sizeof(fh->filename)) {
            cut |= BOF_CUT_POST_FILE;
        } else {
            memset(fh->filename, 0, sizeof(fh->filename));
            strlcpy(fh->filename, p->bbs_post_file, sizeof(fh->filename));
        }
    }
    if (bof_text_export(fh->title, sizeof(fh->title), p->name, stored))
        cut |= BOF_CUT_NAME;
    if (bof_text_export(fh->owner, sizeof(fh->owner), p->creator_name, stored))
        cut |= BOF_CUT_CREATOR_NAME;
    if (bof_text_export(fh->date, sizeof(fh->date), p->bbs_date, stored))
        cut |= BOF_CUT_DATE;
    fh->modified = time_to_time4((time_t)p->updated_at);
    fh->upvote = clamp(p->upvotes, INT16_MIN, INT16_MAX, &cut);
    fh->downvote = clamp(p->downvotes, INT16_MIN, INT16_MAX, &cut);
    fh->comments = clamp(p->comments, 0, UINT16_MAX, &cut);
    fh->money = p->bbs_money;
    fh->filemode = p->bbs_modes;
    return cut;
}

bof_post_t *
bof_post_import(bof_post_t *p, const fileheader_t *fh)
{
    return import_post(p, fh, 0);
}

bof_post_t *
bof_post_import_stored(bof_post_t *p, const fileheader_t *fh)
{
    return import_post(p, fh, 1);
}

unsigned
bof_post_export(fileheader_t *fh, const bof_post_t *p)
{
    return export_post(fh, p, 0);
}

unsigned
bof_post_export_stored(fileheader_t *fh, const bof_post_t *p)
{
    return export_post(fh, p, 1);
}

/* ------------------------------------------------------------------------
 * Boards
 * ------------------------------------------------------------------------ */

_Static_assert(BOF_COMMUNITY_NAME_MAX >= BRDNAME_SIZE, "names are cut");
_Static_assert(sizeof(((bof_community_t *)0)->title) > BTLEN * 3 / 2,
               "titles are cut");
_Static_assert(sizeof(((bof_community_t *)0)->bbs_moderator_notes) >
               IDLEN * 3 / 2, "notes are cut");
_Static_assert(MAX_BMs <= BOF_MODERATORS_MAX, "BOF_MODERATORS_MAX");
_Static_assert(MAX_BOTTOM_POSTS == BOF_BBS_PINNED_MAX, "BOF_BBS_PINNED_MAX");

// Boards the system keeps read only, whatever their attributes.
static int
read_only_board(const char *name)
{
    return strcasecmp(name, BN_SECURITY) == 0 ||
           strcasecmp(name, BN_ALLPOST) == 0;
}

void
bof_community_import_access(bof_community_t *c, const boardheader_t *bh,
                            int bid)
{
    c->nsfw = (bh->brdattr & BRD_OVER18) != 0;
    c->hidden = (bh->brdattr & BRD_HIDE) != 0;
    c->bbs_board_id = bid;
    c->bbs_attr = bh->brdattr;
    c->bbs_level = bh->level;
    c->bbs_group_id = bh->gid;
    c->nmoderators = 0;
    // One whose account is gone still counts, as 0 (nobody).
    for (int i = 0; i < MAX_BMs; i++)
        if (bh->moderators[i].unum)
            c->moderators[c->nmoderators++] = user_person(&bh->moderators[i]);
}

static bof_community_t *
import_community(bof_community_t *c, const boardheader_t *bh, int bid,
                 int stored)
{
    size_t nclass = sizeof(bh->bclass);

    memset(c, 0, sizeof(*c));
    bof_community_import_access(c, bh, bid);
    bof_text_import(c->name, sizeof(c->name), bh->brdname, sizeof(bh->brdname), 0);
    bof_text_import(c->title, sizeof(c->title), bh->desc, sizeof(bh->desc),
                stored);
    // Old ones are followed by a space in place of the NUL.
    if (STORAGE_IS_BIG5 && stored && bh->bclass[BCLEN] == ' ')
        nclass = BCLEN;
    bof_text_import(c->bbs_class, sizeof(c->bbs_class), bh->bclass, nclass,
                stored);
    bof_text_import(c->bbs_moderator_notes, sizeof(c->bbs_moderator_notes),
                bh->moderator_notes, sizeof(bh->moderator_notes), stored);
    c->bbs_read_only = read_only_board(c->name);
    c->bbs_post_limit_logins = bh->post_limit_logins;
    c->bbs_post_limit_badpost = bh->post_limit_badpost;
    c->bbs_petition_limit_logins = bh->petition_limit_logins;
    c->bbs_petition_limit_badpost = bh->petition_limit_badpost;
    c->bbs_show_notes = bh->bnote;
    c->bbs_lottery = bh->lottery;
    c->bbs_polls = bh->npolls;
    c->bbs_comment_pause = bh->fastcomment_pause;
    for (int i = 0; i < MAX_BOTTOM_POSTS; i++)
        c->bbs_pinned[i] = bh->bottom[i];
    return c;
}

static bof_community_t *
bof_community_import(bof_community_t *c, const boardheader_t *bh, int bid)
{
    return import_community(c, bh, bid, 0);
}

bof_community_t *
bof_community_import_stored(bof_community_t *c, const boardheader_t *bh,
                            int bid)
{
    return import_community(c, bh, bid, 1);
}

// Those of c, each as its entry was if it had one: an entry has more than
// the person ID, and that of an account that is gone (0) only itself.
static void
export_moderators(boardheader_t *bh, const bof_community_t *c)
{
    user_t was[MAX_BMs];
    int n = 0;

    memcpy(was, bh->moderators, sizeof(was));
    memset(bh->moderators, 0, sizeof(bh->moderators));
    for (int i = 0; i < c->nmoderators && n < MAX_BMs; i++) {
        int k = 0;
        while (k < MAX_BMs &&
               (!was[k].unum || user_person(&was[k]) != c->moderators[i]))
            k++;
        if (k < MAX_BMs) {
            bh->moderators[n++] = was[k];
            was[k].unum = 0;
        } else if (c->moderators[i]) {
            user_set_person(&bh->moderators[n++], c->moderators[i]);
        }
    }
}

unsigned
bof_community_export_stored(boardheader_t *bh, const bof_community_t *c,
                            uint32_t set, uint32_t attr_mask)
{
    unsigned cut = 0, big = 0;

    // The slot of a board deleted is as a new one.
    if ((set & BOF_COMMUNITY_NAME) && !c->name[0])
        memset(bh, 0, sizeof(*bh));
    if ((set & BOF_COMMUNITY_NAME) &&
        bof_text_export(bh->brdname, sizeof(bh->brdname), c->name, 0))
        cut |= BOF_COMMUNITY_NAME;
    if ((set & BOF_COMMUNITY_TITLE) &&
        bof_text_export(bh->desc, sizeof(bh->desc), c->title, 1))
        cut |= BOF_COMMUNITY_TITLE;
    if ((set & BOF_COMMUNITY_CLASS) &&
        bof_text_export(bh->bclass, sizeof(bh->bclass), c->bbs_class, 1))
        cut |= BOF_COMMUNITY_CLASS;
    if ((set & BOF_COMMUNITY_MODERATOR_NOTES) &&
        bof_text_export(bh->moderator_notes, sizeof(bh->moderator_notes),
                    c->bbs_moderator_notes, 1))
        cut |= BOF_COMMUNITY_MODERATOR_NOTES;
    if (set & BOF_COMMUNITY_ATTR) {
        uint32_t mask = attr_mask ? attr_mask : ~0u;
        bh->brdattr = (bh->brdattr & ~mask) | (c->bbs_attr & mask);
    }
    if (set & BOF_COMMUNITY_LEVEL)
        bh->level = c->bbs_level;
    if (set & BOF_COMMUNITY_GROUP)
        bh->gid = c->bbs_group_id;
    if (set & BOF_COMMUNITY_MODERATORS)
        export_moderators(bh, c);
#define BYTE(field, value, flag) do {                                       \
        bh->field = clamp((value), 0, UINT8_MAX, &big);                     \
        if (big)                                                            \
            cut |= (flag);                                                  \
        big = 0;                                                            \
    } while (0)
    if (set & BOF_COMMUNITY_SHOW_NOTES)
        BYTE(bnote, c->bbs_show_notes, BOF_COMMUNITY_SHOW_NOTES);
    if (set & BOF_COMMUNITY_LOTTERY)
        BYTE(lottery, c->bbs_lottery, BOF_COMMUNITY_LOTTERY);
    if (set & BOF_COMMUNITY_POLLS)
        BYTE(npolls, c->bbs_polls, BOF_COMMUNITY_POLLS);
    if (set & BOF_COMMUNITY_COMMENT_PAUSE)
        BYTE(fastcomment_pause, c->bbs_comment_pause,
             BOF_COMMUNITY_COMMENT_PAUSE);
    if (set & BOF_COMMUNITY_POST_LIMITS) {
        BYTE(post_limit_logins, c->bbs_post_limit_logins,
             BOF_COMMUNITY_POST_LIMITS);
        BYTE(post_limit_badpost, c->bbs_post_limit_badpost,
             BOF_COMMUNITY_POST_LIMITS);
    }
    if (set & BOF_COMMUNITY_PETITION_LIMITS) {
        BYTE(petition_limit_logins, c->bbs_petition_limit_logins,
             BOF_COMMUNITY_PETITION_LIMITS);
        BYTE(petition_limit_badpost, c->bbs_petition_limit_badpost,
             BOF_COMMUNITY_PETITION_LIMITS);
    }
#undef BYTE
    if (set & BOF_COMMUNITY_PINNED)
        for (int i = 0; i < MAX_BOTTOM_POSTS; i++)
            bh->bottom[i] = c->bbs_pinned[i];
    return cut;
}

static uint32_t
changes(const bof_community_t *a, const bof_community_t *b)
{
    uint32_t set = 0;

#define DIFF(cond, flag) set |= (cond) ? (flag) : 0
    DIFF(strcmp(a->name, b->name), BOF_COMMUNITY_NAME);
    DIFF(strcmp(a->title, b->title), BOF_COMMUNITY_TITLE);
    DIFF(strcmp(a->bbs_class, b->bbs_class), BOF_COMMUNITY_CLASS);
    DIFF(strcmp(a->bbs_moderator_notes, b->bbs_moderator_notes),
         BOF_COMMUNITY_MODERATOR_NOTES);
    DIFF(a->bbs_attr != b->bbs_attr, BOF_COMMUNITY_ATTR);
    DIFF(a->bbs_level != b->bbs_level, BOF_COMMUNITY_LEVEL);
    DIFF(a->bbs_group_id != b->bbs_group_id, BOF_COMMUNITY_GROUP);
    DIFF(a->nmoderators != b->nmoderators ||
         memcmp(a->moderators, b->moderators, sizeof(a->moderators)),
         BOF_COMMUNITY_MODERATORS);
    DIFF(a->bbs_show_notes != b->bbs_show_notes, BOF_COMMUNITY_SHOW_NOTES);
    DIFF(a->bbs_lottery != b->bbs_lottery, BOF_COMMUNITY_LOTTERY);
    DIFF(a->bbs_polls != b->bbs_polls, BOF_COMMUNITY_POLLS);
    DIFF(a->bbs_comment_pause != b->bbs_comment_pause,
         BOF_COMMUNITY_COMMENT_PAUSE);
    DIFF(a->bbs_post_limit_logins != b->bbs_post_limit_logins ||
         a->bbs_post_limit_badpost != b->bbs_post_limit_badpost,
         BOF_COMMUNITY_POST_LIMITS);
    DIFF(a->bbs_petition_limit_logins != b->bbs_petition_limit_logins ||
         a->bbs_petition_limit_badpost != b->bbs_petition_limit_badpost,
         BOF_COMMUNITY_PETITION_LIMITS);
    DIFF(memcmp(a->bbs_pinned, b->bbs_pinned, sizeof(a->bbs_pinned)),
         BOF_COMMUNITY_PINNED);
#undef DIFF
    return set;
}

bof_error_t
bof_edit_board_header(const bof_actor_t *actor, int bid,
                      const boardheader_t *bh)
{
    boardheader_t was;
    bof_community_t old, c;
    bof_edit_community_t req = { .bbs_board_id = bid, .community = &c };

    bof_community_import(&c, bh, bid);
    // From the disk too: bh may be the one in the board cache, changed there.
    if (get_boardheader(&was, bid) > 0) {
        bof_community_import(&old, &was, bid);
        req.set = changes(&old, &c);
        req.bbs_attr_mask = old.bbs_attr ^ c.bbs_attr;
    }
    if (bid < 1 || get_record(FN_BOARD, &was, sizeof(was), bid) != 1)
        memset(&was, 0, sizeof(was));
    bof_community_import_stored(&old, &was, bid);
    req.set |= changes(&old, &c);
    req.bbs_attr_mask |= old.bbs_attr ^ c.bbs_attr;
    return bof_edit_community(actor, &req);
}

bof_error_t
bof_create_board_header(const bof_actor_t *actor, int bid,
                        const boardheader_t *bh, int *new_bid)
{
    bof_community_t c;
    bof_create_community_t req = {
        .bbs_board_id = bid, .community = bof_community_import(&c, bh, bid),
    };
    bof_create_community_response_t res = { 0 };
    bof_error_t err = bof_create_community(actor, &req, &res);

    if (err == BOF_OK && new_bid)
        *new_bid = res.bbs_board_id;
    return err;
}
