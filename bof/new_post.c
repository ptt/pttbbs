/*
 * new_post.c - bof (Birds Of Feather): what the site keeps of new posts
 * beside their boards: the copies in the boards that list all of them.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "bof_int.h"
#include "bof_storage.h"

// Who logged in for fewer days is new: their posts are listed apart.
#define NEWIDPOST_LIMIT_DAYS (14)

// The title of a copy: that of the post, cut or padded to the columns it has
// in the list, and the board. bof_bbs_crosspost_origin() reads it back.
static void
copy_title(const char *title, const char *board, char *buf, size_t sz)
{
    const int limit = 42 - (int)strlen(board);
    int type = SUBJECT_NORMAL, w = 0, total = 0;
    size_t n = 0;

    title = subject_ex(title, &type);
    for (const char *p = title; *p; p += utf8_bytes(p) > 0 ? utf8_bytes(p) : 1)
        total += utf8_width(p) > 0 ? utf8_width(p) : 1;
    snprintf(buf, sz, "%s%s", type == SUBJECT_REPLY ? str_reply :
             type == SUBJECT_FORWARD ? str_forward : "",
             type == SUBJECT_NORMAL ? "" : " ");
    n = strlen(buf);
    const int fits = total > limit ? limit - 2 : limit;
    while (*title) {
        int len = utf8_bytes(title), cols = utf8_width(title);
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
        strlcat(buf, bof_str_ellipsis, sz);
        w += 2;
    }
    n = strlen(buf);
    for (; w < limit && n + 1 < sz; w++)
        buf[n++] = ' ';
    snprintf(buf + n, sz - n, "(%s)", board);
}

static void
copy_to(bof_role_t role, const char *owner, const bof_actor_t *actor,
        const bof_create_post_t *req, const bof_post_t *listed)
{
    const char *board = bof_site_community_of_role(role);
    int bid = board ? bof_site_find_community(board) : 0;
    bof_post_t fh = *listed;
    char dir[PATHLEN], title[BOF_TEXT_SIZE * 3];
    bof_create_post_t copy = *req;
    bof_actor_t site = *actor;

    if (bid <= 0)
        return;
    // What multi has then is not money, e.g. the author of an anonymous post.
    if (listed->bbs_modes & BOF_POST_FLAGS_BBS_NO_MONEY)
        fh.bbs_money = 0;
    if (owner)
        strlcpy(fh.creator_name, owner, sizeof(fh.creator_name));
    fh.bbs_modes = BOF_POST_FLAG_LOCAL_ONLY;
    fh.updated_at = time(NULL);
    copy_title(req->name && *req->name ? req->name : listed->name,
               req->community, title, sizeof(title));
    strlcpy(fh.name, title, sizeof(fh.name));
    utf8_safe_trim(fh.name);
    bof_site.files->list_path(dir, board);
    copy.community = board;
    copy.bbs_dir = dir;
    copy.name = title;
    copy.bbs_header = &fh;
    // It shows the original.
    if (role == BOF_ROLE_ALL_POSTS || role == BOF_ROLE_NEW_PERSONS_POSTS) {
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
                      const bof_post_t *listed)
{
    bof_community_t c;
    bof_person_t p;

    if (!bof_site_get_community(bof_site_find_community(req->community), &c,
                                1) ||
        bof_get_person(actor->name, &p) != BOF_OK)
        return;
    if (bof_bbs_is_open(&c)) {
        if (p.bbs_numlogindays < NEWIDPOST_LIMIT_DAYS)
            copy_to(BOF_ROLE_NEW_PERSONS_POSTS, NULL, actor, req, listed);
        copy_to(BOF_ROLE_ALL_POSTS, NULL, actor, req, listed);
    }
    // Who wrote the posts there, for the admins (nest.svc already keeps
    // the real creator_id on each post).
    if (!IS_ENABLED(CONFIG_NEST) && (c.bbs_attr & BRD_ANONYMOUS))
        copy_to(BOF_ROLE_UNANONYMOUS_POSTS, p.name, actor, req, listed);
}
