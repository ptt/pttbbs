/*
 * petition.c - petitions: posts of BRD_PETITION boards. See shim.h.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "shim_int.h"

// Whether user may open and sign petitions of the board; why gets the
// reason if not, when there is more to tell.
int
shim_check_petition_perm(const char *user, const char *board, char *why,
                         size_t sz)
{
    shim_board_t b;
    shim_ctx_t x;
    bof_bbs_account_t u;
    int err;

    why[0] = '\0';
    if ((err = shim_enter(&x, user, "", board)) != BOF_OK ||
        (err = bof_bbs_can_post(&x.person, &x.board, NULL)) != BOF_OK)
        return err;
    if (x.person.bbs_perms & PERM_NOCITIZEN)
        return BOF_ERR_BBS_NOT_ALLOWED;
    if ((err = shim_board(user, board, &b)) != BOF_OK)
        return err;
    if (b.can_moderate || (x.person.bbs_perms & PERM_SYSOP))
        return BOF_OK;
    if (bof_site_find_account(x.person.name, &u) <= 0)
        return BOF_ERR_COULDNT_FIND_PERSON;
    if (u.bbs_counters.numlogindays < b.petition_min_logins)
        snprintf(why, sz, "登入次數需滿 %d 次（目前 %d 次）",
                 b.petition_min_logins, (int)u.bbs_counters.numlogindays);
    else if (b.petition_max_badpost >= 0 && u.bbs_counters.badpost > b.petition_max_badpost)
        snprintf(why, sz, "退文篇數需少於或等於 %d 篇（目前 %d 篇）",
                 b.petition_max_badpost, u.bbs_counters.badpost);
    return why[0] ? BOF_ERR_BBS_NOT_ALLOWED : BOF_OK;
}

int
shim_is_moderator(const char *board, const char *user)
{
    bof_person_t p;
    bof_community_t c;

    return *user && bof_get_person(user, &p) == BOF_OK &&
           bof_get_community(board, &c) == BOF_OK &&
           bof_bbs_is_moderator(&p, &c);
}

int
shim_create_petition_post(const char *user, const char *from, const char *board,
                          const char *title, const char *body, char *file,
                          size_t sz)
{
    shim_ctx_t x;
    int err;

    if ((err = shim_enter(&x, user, from, board)) != BOF_OK)
        return err;
    return shim_system_post(&x, x.person.name, BOF_POST_FLAG_BBS_PETITION,
                            title, body, file, sz);
}

// Lemmy's DeletePost, by the rules of mbbsd's del_post() for authors.
// Copies src up to the first divider of a petition, then list, to dst.
static int
write_petition(const char *src, const char *dst, const char *list)
{
    static const char divider[] = "----------";
    char line[1024];
    int ok, start = 1;
    FILE *fi, *fo;

    if (!(fi = fopen(src, "r")))
        return -1;
    if (!(fo = fopen(dst, "w"))) {
        fclose(fi);
        return -1;
    }
    while (fgets(line, sizeof(line), fi)) {
        if (start && strncmp(line, divider, sizeof(divider) - 1) == 0)
            break;
        start = strchr(line, '\n') != NULL;
        fputs(line, fo);
    }
    ok = !ferror(fi);
    fclose(fi);
    if (!start)
        fputc('\n', fo);
    fputs(list, fo);
    ok = ok && !ferror(fo);
    return fclose(fo) == 0 && ok ? 0 : -1;
}

// Puts the signatures in place of those in a petition. It is the BBS that
// writes them, whoever signed: no rules on editing, no revision, and the
// post is not unread again. The line of origin at the end is the backend's.
int
shim_save_petition_list(const char *user, const char *from, int32_t post,
                        const char *list)
{
    shim_ctx_t x;
    bof_post_t fh;
    bof_post_version_t ver;
    bof_post_response_t res = { 0 };
    char src[PATHLEN], dst[PATHLEN], *stored;
    const size_t sz = strlen(list) + 1;
    int err;

    scratch_path(src, sizeof(src), "petition.src");
    scratch_path(dst, sizeof(dst), "petition");
    bof_edit_post_t req = { .bbs_body_path = dst, .bbs_body_version = &ver,
                            .bbs_no_revision = 1 };
    if ((err = shim_enter_post(&x, user, from, post, &req.post, &fh)) != BOF_OK)
        return err;
    if (!(fh.bbs_modes & BOF_POST_FLAG_BBS_PETITION))
        return BOF_ERR_BBS_NOT_ALLOWED;
    req.bbs_modified = fh.updated_at;
    x.actor.bbs_person = NULL;
    if (!(stored = malloc(sz)))
        return BOF_ERR_COULDNT_UPDATE_POST;
    UTF8_TO_STORAGE(list, stored, sz);

    if ((err = bof_bbs_get_post_body(&req.post, src, &ver)) == BOF_OK) {
        if (write_petition(src, dst, stored) != 0)
            err = BOF_ERR_UNKNOWN;
        else if ((err = bof_edit_post(&x.actor, &req, &res)) != BOF_OK &&
                 res.bbs_body_saved)
            err = BOF_OK;
    }
    free(stored);
    unlink(src);
    unlink(dst);
    return err;
}

// Not a user deleting a post: the rules on that (petitions stay) are for
// posts that were made.
int
shim_undo_post(const char *user, const char *from, int32_t post)
{
    shim_ctx_t x;
    bof_post_t fh;
    bof_delete_post_t req = { .deleted = 1 };
    bof_post_result_t res = { 0 };
    int err;

    if ((err = shim_enter_post(&x, user, from, post, &req.post, &fh)) != BOF_OK ||
        (err = bof_delete_post(&x.actor, &req, &res)) != BOF_OK)
        return err;
    setbtotal(x.board.bbs_board_id);
    board_touch_sr(x.board.bbs_board_id, time(NULL));
    return BOF_OK;
}
