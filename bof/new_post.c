/*
 * new_post.c - bof (Birds Of Feather): what the site keeps of new posts
 * beside their boards: the copies in the boards that list all of them.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "bof_int.h"
#include "var.h"

// Who logged in for fewer days is new: BN_NEWIDPOST lists their posts.
#define NEWIDPOST_LIMIT_DAYS (14)

// The title of a copy: that of the post, cut or padded to the columns it has
// in the list, and the board. bof_bbs_crosspost_origin() reads it back.
static void
copy_title(const char *title, const char *board, char *buf, size_t sz)
{
    static const char more[] = "¡K";
    const int limit = 42 - (int)strlen(board);
    int type = SUBJECT_NORMAL, w = 0, total = 0;
    size_t n = 0;

    title = subject_ex(title, &type);
    for (const char *p = title; *p; p += mb_bytes(p) > 0 ? mb_bytes(p) : 1)
        total += mb_width(p) > 0 ? mb_width(p) : 1;
    snprintf(buf, sz, "%s%s", type == SUBJECT_REPLY ? str_reply :
             type == SUBJECT_FORWARD ? str_forward : "",
             type == SUBJECT_NORMAL ? "" : " ");
    n = strlen(buf);
    const int fits = total > limit ? limit - 2 : limit;
    while (*title) {
        int len = mb_bytes(title), cols = mb_width(title);
        if (len <= 0)
            len = 1;
        if (cols <= 0)
            cols = 1;
        if (w + cols > fits || n + (size_t)len >= sz)
            break;
        memcpy(buf + n, title, (size_t)len);
        n += (size_t)len;
        w += cols;
        title += len;
    }
    buf[n] = '\0';
    if (total > limit) {
        strlcat(buf, more, sz);
        w += 2;
    }
    n = strlen(buf);
    for (; w < limit && n + 1 < sz; w++)
        buf[n++] = ' ';
    snprintf(buf + n, sz - n, "(%s)", board);
}

static void
copy_to(const char *board, const char *owner, const bof_actor_t *actor,
        const bof_create_post_t *req, const fileheader_t *listed)
{
    int bid = getbnum(board);
    fileheader_t fh = *listed;
    char dir[PATHLEN], title[STRLEN * 3];
    bof_create_post_t copy = *req;
    bof_actor_t site = *actor;

    if (bid <= 0 || bid > MAX_BOARD)
        return;
    // What multi has then is not money, e.g. the author of an anonymous post.
    if (listed->filemode & INVALIDMONEY_MODES)
        fh.multi.money = 0;
    if (owner)
        strlcpy(fh.owner, owner, sizeof(fh.owner));
    fh.filemode = FILE_LOCAL;
    fh.modified = time_to_time4(time(NULL));
    copy_title(req->name && *req->name ? req->name : listed->title,
               req->community, title, sizeof(title));
    strlcpy(fh.title, title, sizeof(fh.title));
    mbs_safe_trim(fh.title);
    setbfile(dir, board, FN_DIR);
    copy.community = board;
    copy.bbs_dir = dir;
    copy.name = title;
    copy.bbs_header = &fh;
    // BN_ALLPOST shows the original.
    if (strcmp(board, BN_ALLPOST) == 0) {
        copy.bbs_content_path = copy.body = NULL;
        copy.bbs_from = copy.bbs_url = NULL;
    }
    // Aggregate boards are kept as files, not rendered by nest.svc.
    copy.bbs_body_format = BOF_BODY_FORMAT_BBS;
    // By the site: the person may not post there.
    site.bbs_person = NULL;
    if (bof_create_post(&site, &copy, NULL) == BOF_OK) {
        board_set_lastposttime(bid, time(NULL));
        touchbpostnum(bid, 1);
    }
}

void
bof_bbs_list_new_post(const bof_actor_t *actor, const bof_create_post_t *req,
                      const fileheader_t *listed)
{
    int bid = getbnum(req->community);
    bof_person_t p;

    if (bid <= 0 || bid > MAX_BOARD || bof_get_person(actor->name, &p) != BOF_OK)
        return;
    const boardheader_t *bp = getbcache(bid);
    if (IS_OPENBRD(bp)) {
        if (p.bbs_numlogindays < NEWIDPOST_LIMIT_DAYS)
            copy_to(BN_NEWIDPOST, NULL, actor, req, listed);
        copy_to(BN_ALLPOST, NULL, actor, req, listed);
    }
#if !IS_ENABLED(CONFIG_NEST)
    // Who wrote the posts there, for the admins (nest.svc already keeps
    // the real creator_id on each post).
    if (bp->brdattr & BRD_ANONYMOUS)
        copy_to(BN_UNANONYMOUS, p.name, actor, req, listed);
#endif
}
